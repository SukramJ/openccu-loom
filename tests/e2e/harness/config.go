// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package harness

import (
	"fmt"
	"strings"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"
)

// configInputs collects every value the config template needs.
// Keeping the inputs in one struct makes the YAML template easy to
// read and to extend without churn through buildConfigYAML's
// signature.
type configInputs struct {
	DataDir    string
	RESTListen string // ":<port>"
	UIListen   string // ":<port>"
	// CallbackPortRange bounds the XML-RPC callback listener to
	// "<lo>-<hi>". A range rather than a port because `callback.port: 0`
	// is not the dynamic mode it looks like — applyDefaults rewrites it
	// to 8120, so every parallel daemon would fight over one port. The
	// range is the configuration that actually reaches the binder, and
	// it retries within the window instead of failing on a collision.
	CallbackPortRange string
	// BinPort is the BIN-RPC listener. It must be an explicit, per-daemon
	// port: 0 is NOT a dynamic mode there — applyDefaults rewrites it to 8129
	// — and BIN-RPC has no port_range equivalent, so every parallel harness
	// would collide on that one port. Before this was set, the second and
	// every later daemon in a parallel run came up with no BIN-RPC listener
	// at all, reporting itself healthy while no CUxD event could arrive.
	BinPort  int
	AuthMode AuthMode
	// NoLocalUser is [Options.NoLocalUser].
	NoLocalUser bool
	MQTTBroker  string // "tcp://127.0.0.1:<port>" or ""
	OIDCIssuer  string // "http://127.0.0.1:<port>" or ""
	CCUHost     string // "127.0.0.1"
	CCUXMLRPC   int    // godevccu XML-RPC port
	CCUJSONRPC  int    // godevccu JSON-RPC port (CentralConfig.JSONRPCPort)
	// CheckConnectionInterval shortens the central's keep-alive cadence
	// (15 s by default). Zero or a negative value keeps the default. Use a
	// short value (e.g. 5 s) in tests that need fast outage detection.
	CheckConnectionInterval time.Duration
	// PublicURL sets north.rest.public_url. Empty omits the key, which is
	// the default deployment.
	PublicURL string
	// TrustedProxies sets north.rest.auth.trusted_proxies.
	TrustedProxies []string
	// BrokenTLSBehindIngress is [Options.BrokenTLSBehindIngress].
	BrokenTLSBehindIngress bool
	// Lite points the central at an openccu-lite box: CCUHost and
	// CCUJSONRPC address its web port, the token authenticates, and no
	// XML-RPC port or credentials are written — the lite validator
	// rejects them.
	Lite bool
	// NoCentral writes an empty central list: the first-boot state the
	// add-on auto-onboarding acts on.
	NoCentral bool
	// Matter writes an enabled north.matter block; false writes none,
	// leaving the bridge off, which is the daemon default.
	Matter bool
	// DelayNewDeviceCreation writes behavior.delay_new_device_creation
	// on the central. Nil omits the key, leaving the daemon default.
	DelayNewDeviceCreation *bool
	// SysvarValueChange writes behavior.sysvar_value_change; nil omits it.
	SysvarValueChange *bool
	// KeySerial writes the central's key_serial; empty omits it.
	KeySerial string
	// SysvarScanInterval writes behavior.sysvar_scan_interval; zero omits it.
	SysvarScanInterval time.Duration
	// Measurements writes north.measurements. Nil omits the block,
	// leaving measurement forwarding off, which is the daemon default.
	Measurements *Measurements
}

// Measurements is the north.measurements block of a test daemon: the
// measurement forwarder and its InfluxDB target. Every field maps to the
// config key of the same name; a zero field is not written.
type Measurements struct {
	Enabled          bool
	Endpoint         string
	Org              string
	Bucket           string
	TokenEnv         string
	FlushInterval    time.Duration
	Include          []string
	Exclude          []string
	DisabledCentrals []string
}

// yaml renders the block, indented as a child of `north:`.
func (m *Measurements) yaml() string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  measurements:\n    enabled: %s\n", boolYAML(m.Enabled))
	for _, kv := range []struct{ key, value string }{
		{"endpoint", m.Endpoint},
		{"org", m.Org},
		{"bucket", m.Bucket},
		{"token_env", m.TokenEnv},
	} {
		if kv.value != "" {
			fmt.Fprintf(&b, "    %s: %q\n", kv.key, kv.value)
		}
	}
	if m.FlushInterval > 0 {
		fmt.Fprintf(&b, "    flush_interval: %s\n", m.FlushInterval.String())
	}
	for _, list := range []struct {
		key    string
		values []string
	}{
		{"include", m.Include},
		{"exclude", m.Exclude},
		{"disabled_centrals", m.DisabledCentrals},
	} {
		if len(list.values) == 0 {
			continue
		}
		fmt.Fprintf(&b, "    %s:\n", list.key)
		for _, v := range list.values {
			fmt.Fprintf(&b, "      - %q\n", v)
		}
	}
	return b.String()
}

// buildConfigYAML returns a complete openccu-loom config that wires
// the daemon for an E2E test run: every listener pinned to a free
// port, persistence inside DataDir, the single central pointed at
// godevccu, all north-bound surfaces enabled by default.
//
// The returned YAML is intentionally written by hand rather than
// marshalled from internal/config types — the harness lives
// separately from production config types so a refactor on the
// production side cannot silently change harness behaviour.
func buildConfigYAML(in configInputs) string {
	basicEnabled := boolYAML(in.AuthMode == AuthBasic || in.AuthMode == AuthSession)
	bearerEnabled := boolYAML(in.AuthMode == AuthToken)
	sessionEnabled := boolYAML(in.AuthMode == AuthSession)
	oidcEnabled := boolYAML(in.AuthMode == AuthOIDC)

	tokensBlock := "        {}\n"
	if in.AuthMode == AuthToken {
		tokensBlock = fmt.Sprintf("        %s: admin\n", AdminToken)
	}

	mqttBlock := "  mqtt:\n    enabled: false\n"
	if in.MQTTBroker != "" {
		// raw_enabled / discovery_enabled MUST be set explicitly: the
		// Go zero-value is false, and `internal/config.applyDefaults`
		// does not flip them — see notes/testplans/e2e-testplan.md §11.5 for the
		// doc/code drift this works around.
		mqttBlock = fmt.Sprintf(""+
			"  mqtt:\n"+
			"    enabled: true\n"+
			"    broker_url: %q\n"+
			"    topic_base: openccu-loom\n"+
			"    raw_enabled: true\n"+
			"    discovery_enabled: true\n",
			in.MQTTBroker)
	}

	oidcBlock := "      oidc:\n        enabled: false\n"
	if in.AuthMode == AuthOIDC {
		// The redirect_url MUST match the route mounted on the REST
		// listener (not the UI listener) — the OIDC callback handler
		// lives in internal/north/rest/handlers/oidc.go — and it must
		// name the port the daemon actually binds. RESTListen therefore
		// carries a concrete port on this path (see the OIDC branch in
		// StartDaemon); templating ":0" in here would advertise
		// 127.0.0.1:0, a dead address, to the provider.
		oidcBlock = fmt.Sprintf(""+
			"      oidc:\n"+
			"        enabled: true\n"+
			"        issuer: %q\n"+
			"        client_id: openccu-loom-e2e\n"+
			"        redirect_url: \"http://127.0.0.1%s/api/v1/auth/oidc/callback\"\n",
			in.OIDCIssuer, in.RESTListen)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# generated by tests/e2e/harness — DO NOT COMMIT\n")
	fmt.Fprintf(&b, "locale: en\n")
	fmt.Fprintf(&b, "data_dir: %q\n", in.DataDir)
	fmt.Fprintf(&b, "logging:\n  level: info\n  format: json\n")
	fmt.Fprintf(&b, "callback:\n")
	fmt.Fprintf(&b, "  host: 127.0.0.1\n")
	fmt.Fprintf(&b, "  port_range: %q\n", in.CallbackPortRange)
	fmt.Fprintf(&b, "  bin_port: %d\n", in.BinPort)
	fmt.Fprintf(&b, "north:\n")
	fmt.Fprintf(&b, "  rest:\n")
	fmt.Fprintf(&b, "    enabled: true\n")
	fmt.Fprintf(&b, "    listen: %q\n%s", in.RESTListen, in.brokenTLSYAML())
	if in.PublicURL != "" {
		fmt.Fprintf(&b, "    public_url: %q\n", in.PublicURL)
	}
	// CSRF protection is on by default in production; the smoke clients
	// here exchange JSON over loopback without a browser session, so we
	// pin it off explicitly. CSRF behaviour is covered by unit tests
	// in internal/auth.
	fmt.Fprintf(&b, "    csrf_enabled: false\n")
	fmt.Fprintf(&b, "    auth:\n")
	fmt.Fprintf(&b, "      basic_enabled: %s\n", basicEnabled)
	fmt.Fprintf(&b, "      bearer_enabled: %s\n", bearerEnabled)
	fmt.Fprintf(&b, "      session_enabled: %s\n", sessionEnabled)
	b.WriteString(in.trustedProxiesYAML() + in.ingressYAML() + usersYAML(in))
	fmt.Fprintf(&b, "      tokens:\n%s", tokensBlock)
	fmt.Fprintf(&b, "%s", oidcBlock)
	_ = oidcEnabled // currently encoded inside oidcBlock
	fmt.Fprintf(&b, "  ui:\n    enabled: true\n    listen: %q\n", in.UIListen)
	// LAN discovery (mDNS advertise + SSDP scan) is off for E2E: the tests
	// run on loopback, so advertising/scanning the network adds nothing but
	// multicast traffic and competes for ephemeral ports during the
	// port-pinned parallel daemon startups.
	fmt.Fprintf(&b, "  discovery:\n    mdns:\n      enabled: false\n    ssdp:\n      enabled: false\n")
	fmt.Fprintf(&b, "%s", mqttBlock)
	fmt.Fprintf(&b, "%s", in.Measurements.yaml())
	if in.Matter {
		// ":0" lets the OS choose the UDP port, the value the field's
		// documentation names for tests; "noop" keeps DNS-SD in memory,
		// so parallel daemons send no multicast and need no commissioner.
		fmt.Fprintf(&b, "  matter:\n    enabled: true\n    listen: \":0\"\n    mdns_advertise: noop\n")
	}
	if in.NoCentral {
		fmt.Fprintf(&b, "centrals: []\n")
		return b.String()
	}
	fmt.Fprintf(&b, "centrals:\n")
	fmt.Fprintf(&b, "  - name: %s\n", CentralName)
	fmt.Fprintf(&b, "    host: %s\n", in.CCUHost)
	if in.Lite {
		fmt.Fprintf(&b, "    system_type: openccu-lite\n")
		fmt.Fprintf(&b, "    api_token: %q\n", litefake.DefaultToken)
		fmt.Fprintf(&b, "    json_rpc_port: %d\n", in.CCUJSONRPC)
	} else {
		writeCCUCentral(&b, in)
	}
	fmt.Fprintf(&b, "    interfaces:\n      - HmIP-RF\n")
	if in.KeySerial != "" {
		fmt.Fprintf(&b, "    key_serial: %q\n", in.KeySerial)
	}
	if in.CheckConnectionInterval != 0 {
		// Express as a Go duration string (e.g. "5s") so the yaml unmarshaller
		// can decode it into time.Duration via the standard YAML duration codec.
		fmt.Fprintf(&b, "    check_connection_interval: %s\n", in.CheckConnectionInterval.String())
	}
	writeBehavior(&b, in)
	return b.String()
}

// writeBehavior writes the central's behavior block, or nothing when no
// behaviour key is set.
func writeBehavior(b *strings.Builder, in configInputs) {
	var behavior strings.Builder
	if in.DelayNewDeviceCreation != nil {
		fmt.Fprintf(&behavior, "      delay_new_device_creation: %s\n", boolYAML(*in.DelayNewDeviceCreation))
	}
	if in.SysvarValueChange != nil {
		fmt.Fprintf(&behavior, "      sysvar_value_change: %s\n", boolYAML(*in.SysvarValueChange))
	}
	if in.SysvarScanInterval != 0 {
		fmt.Fprintf(&behavior, "      sysvar_scan_interval: %s\n", in.SysvarScanInterval.String())
	}
	if behavior.Len() > 0 {
		fmt.Fprintf(b, "    behavior:\n%s", behavior.String())
	}
}

// writeCCUCentral writes the godevccu-specific keys of the central.
func writeCCUCentral(b *strings.Builder, in configInputs) {
	fmt.Fprintf(b, "    port: %d\n", in.CCUXMLRPC)
	if in.CCUJSONRPC > 0 {
		// godevccu's JSON-RPC binds to an ephemeral port; pin it so
		// the daemon's seed pipeline (ReGa.runScript, Program.getAll,
		// Device.listAllDetail) reaches the simulator instead of
		// dialling the default port 80 on the host.
		fmt.Fprintf(b, "    json_rpc_port: %d\n", in.CCUJSONRPC)
	}
	// godevccu's CCU personality enables JSON-RPC auth with the
	// canonical "Admin" / "" credentials (see
	// tests/integration/godevccu.go startMockCCUOpenCCU). Without
	// this the seed calls 401 with json-rpc -32002.
	fmt.Fprintf(b, "    username: Admin\n")
	fmt.Fprintf(b, "    password: \"\"\n")
}

func boolYAML(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// usersYAML is the local admin of the auth block, or nothing.
func usersYAML(in configInputs) string {
	if in.NoLocalUser {
		return ""
	}
	return fmt.Sprintf("      users:\n        %s: %q\n", AdminUser, AdminPass)
}

// brokenTLSYAML is the north.rest part of [Options.BrokenTLSBehindIngress].
func (in configInputs) brokenTLSYAML() string {
	if !in.BrokenTLSBehindIngress {
		return ""
	}
	return "    tls_cert_file: /nonexistent/cert.pem\n    tls_key_file: /nonexistent/key.pem\n"
}

// ingressYAML is the north.rest.auth part of it.
func (in configInputs) ingressYAML() string {
	if !in.BrokenTLSBehindIngress {
		return ""
	}
	return "      ha_ingress:\n        enabled: true\n        trusted_proxy_cidr: 127.0.0.1/32\n"
}

// trustedProxiesYAML renders north.rest.auth.trusted_proxies, or nothing.
func (in configInputs) trustedProxiesYAML() string {
	if len(in.TrustedProxies) == 0 {
		return ""
	}
	return fmt.Sprintf("      trusted_proxies: [%s]\n", strings.Join(in.TrustedProxies, ", "))
}
