// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	gomqtt "sukramj.dev/go-mqtt"

	"thingfabric.dev/go-fabric/secure/spake2"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// orDefault returns *p, or def when p is nil. Shared by the many
// `cfg:"..."` tri-state `*T` fields in this file whose accessor mirrors
// "not set → default, explicitly set → honour it" (e.g.
// [NorthREST.IsEnabled], [CentralBehavior.LightLastBrightnessEnabled]).
func orDefault[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

// InterfaceSpec describes one Homematic interface attached to a central.
// It supports two YAML forms and a mixed form:
//
//	# short form (backwards-compatible)
//	interfaces: [HmIP-RF, BidCos-RF]
//
//	# long form
//	interfaces:
//	  - name: HmIP-RF
//	    port: 12345
//	  - name: BidCos-RF
//	    rpc_type: xmlrpc
//
//	# mixed form
//	interfaces: [HmIP-RF, {name: BidCos-RF, port: 22000}]
//
// Zero values for Port, RemotePath, and RPCType mean "use the backend
// default". The Name field is required and must not be empty.
type InterfaceSpec struct {
	// Name is the Homematic interface identifier, e.g. "HmIP-RF",
	// "BidCos-RF", "VirtualDevices", "CUxD".
	Name string `yaml:"name" json:"name" cfg:"basic"`

	// Port overrides the default XML-RPC/BIN-RPC port for this interface.
	// 0 means "use the backend default derived from the interface type".
	// Valid range: 1-65535 when non-zero.
	Port int `yaml:"port,omitempty" json:"port,omitempty" cfg:"expert"`

	// RemotePath overrides the URL path for XML-RPC requests.
	// "" means "use the backend default" ("/RPC2" for HmIP-RF /
	// BidCos-RF / BidCos-Wired, "/groups" for VirtualDevices).
	// Operators with non-standard CCU routing — a reverse proxy in
	// front of the CCU, say — can pin the value here. Must be an
	// absolute path that stays on the configured host; the bare "/" is
	// rejected: it names no interface process, and a putParamset POSTed
	// to it is reported to crash the CCU's handler (unverified). See
	// [InterfaceSpec.Validate].
	RemotePath string `yaml:"remote_path,omitempty" json:"remote_path,omitempty" cfg:"expert"`

	// RPCType states the transport explicitly. Accepted values: "",
	// "xmlrpc", "binrpc". "" means "derive from the interface name",
	// which is also what the daemon always does: CUxD speaks BIN-RPC,
	// every other interface XML-RPC. The field therefore only ever
	// confirms the derived transport — a value that contradicts it is
	// rejected by [InterfaceSpec.Validate] rather than silently
	// ignored, because no wiring path can honour it.
	RPCType string `yaml:"rpc_type,omitempty" json:"rpc_type,omitempty" cfg:"expert"`
}

// UnmarshalYAML implements yaml.Unmarshaler so that InterfaceSpec
// accepts both the short string form ("HmIP-RF") and the long map
// form ({name: HmIP-RF, port: 12345}).
func (s *InterfaceSpec) UnmarshalYAML(value *yaml.Node) error {
	// Short form: scalar string node.
	if value.Kind == yaml.ScalarNode {
		s.Name = value.Value
		return nil
	}
	// Long form: mapping node — decode via a type alias to avoid
	// infinite recursion.
	type plain InterfaceSpec
	var p plain
	if err := value.Decode(&p); err != nil {
		return err
	}
	*s = InterfaceSpec(p)
	return nil
}

// Validate returns an error when the spec is not usable.
func (s InterfaceSpec) Validate(idx int) error {
	if s.Name == "" {
		return fmt.Errorf("config: interfaces[%d].name: required", idx)
	}
	if s.Name == "HmIP-Wired" {
		return fmt.Errorf(
			"config: interfaces[%d].name: %q is not a separate CCU interface — "+
				"HmIP-Wired devices are reached through the HmIP-RF interface; "+
				"remove this entry, the device is auto-classified as ProductGroup "+
				"HMIPW via its model name (prefix \"hmipw-\")",
			idx, s.Name,
		)
	}
	if s.Port != 0 && (s.Port < 1 || s.Port > 65535) {
		return fmt.Errorf("config: interfaces[%d].port: out of range 1-65535: %d", idx, s.Port)
	}
	if err := s.validateRemotePath(idx); err != nil {
		return err
	}
	return s.validateRPCType(idx)
}

// remotePathForbidden lists the substrings that would let the override leave
// the configured host or stop being a plain path. The value is interpolated
// into the composed endpoint, so a scheme or an authority silently addresses a
// different server, and a query, a fragment or a dot segment either builds a
// malformed URL or resolves somewhere the operator did not name.
var remotePathForbidden = []string{"://", "?", "#", ".."}

// validateRemotePath rejects a path the XML-RPC endpoint composer cannot
// use, or that would re-point the request off the configured host. Failing
// here means a typo surfaces at config load with the offending value in hand,
// instead of as a 404 on every call once the interface tries to come up.
func (s InterfaceSpec) validateRemotePath(idx int) error {
	if s.RemotePath == "" {
		return nil
	}
	if !strings.HasPrefix(s.RemotePath, "/") {
		return fmt.Errorf(
			"config: interfaces[%d].remote_path: %q must be an absolute path (start with \"/\")",
			idx, s.RemotePath,
		)
	}
	if s.RemotePath == "/" {
		return fmt.Errorf(
			"config: interfaces[%d].remote_path: the bare \"/\" is not usable — "+
				"the CCU's putParamset handler crashes on it; name the real endpoint path",
			idx,
		)
	}
	if strings.HasPrefix(s.RemotePath, "//") {
		return fmt.Errorf(
			"config: interfaces[%d].remote_path: %q starts with \"//\", which a URL parser reads as an "+
				"authority and not as a path on the configured host",
			idx, s.RemotePath,
		)
	}
	for _, bad := range remotePathForbidden {
		if strings.Contains(s.RemotePath, bad) {
			return fmt.Errorf(
				"config: interfaces[%d].remote_path: %q must not contain %q — the value is a plain path on the "+
					"configured host",
				idx, s.RemotePath, bad,
			)
		}
	}
	return nil
}

// validateRPCType rejects a transport the daemon cannot select. The
// transport follows from the interface (CUxD → BIN-RPC, everything else →
// XML-RPC) and there is no wiring path that deviates, so a contradicting
// value must fail loudly: silently ignoring it left operators reading a
// persisted setting the daemon never applied.
func (s InterfaceSpec) validateRPCType(idx int) error {
	switch s.RPCType {
	case "":
		return nil
	case "xmlrpc", "binrpc":
		derived := "xmlrpc"
		if hmenum.Interface(s.Name).IsBINRPC() {
			derived = "binrpc"
		}
		if s.RPCType != derived {
			return fmt.Errorf(
				"config: interfaces[%d].rpc_type: %q contradicts the transport derived for interface %q (%s) — "+
					"the transport is not selectable per interface; remove the key",
				idx, s.RPCType, s.Name, derived,
			)
		}
		return nil
	case "jsonrpc":
		// The value has always been in the north-bound schema, so it stays
		// there and is refused here instead: no interface is served over
		// JSON-RPC alone, and accepting it would restore the silent-ignore
		// this validation exists to remove.
		return fmt.Errorf(
			"config: interfaces[%d].rpc_type: %q names no transport the daemon can drive "+
				"(every interface is served over XML-RPC or BIN-RPC); remove the key",
			idx, s.RPCType,
		)
	default:
		return fmt.Errorf("config: interfaces[%d].rpc_type: invalid value %q (use xmlrpc or binrpc)", idx, s.RPCType)
	}
}

// Config is the root daemon configuration.
type Config struct {
	Locale  string `yaml:"locale" json:"locale" cfg:"basic"`
	DataDir string `yaml:"data_dir" json:"data_dir" cfg:"basic"`
	// Bootstrap mirrors the bootstrap tier's safety toggles (see
	// [BootstrapSafety]). It is parsed here as well because the consumers
	// of those toggles — above all the first-run onboarding probe — run
	// off the full config; a value only [BootstrapConfig] can see would
	// never reach them. Like data_dir and logging it stays owned by the
	// YAML/env tier: the SPA cannot edit it and no config section carries
	// it.
	Bootstrap   BootstrapSafety   `yaml:"bootstrap,omitempty" json:"bootstrap,omitzero" cfg:"basic"`
	CCUData     CCUDataConfig     `yaml:"ccu_data" json:"ccu_data" cfg:"expert"`
	Logging     LoggingConfig     `yaml:"logging" json:"logging" cfg:"basic"`
	Callback    CallbackConfig    `yaml:"callback" json:"callback" cfg:"expert"`
	North       NorthConfig       `yaml:"north" json:"north" cfg:"basic"`
	Centrals    []CentralConfig   `yaml:"centrals" json:"centrals" cfg:"basic"`
	Reliability ReliabilityConfig `yaml:"reliability,omitempty" json:"reliability,omitzero" cfg:"expert"`
	Persistence PersistenceConfig `yaml:"persistence,omitempty" json:"persistence,omitzero" cfg:"expert"`
	Backup      BackupConfig      `yaml:"backup,omitempty" json:"backup,omitzero" cfg:"expert"`
	Alarm       AlarmConfig       `yaml:"alarm,omitempty" json:"alarm,omitzero" cfg:"expert"`
	AddonUpdate AddonUpdateConfig `yaml:"addon_update,omitempty" json:"addon_update,omitzero" cfg:"expert"`
	// DeviceFirmware configures the search for newer device firmware.
	DeviceFirmware DeviceFirmwareConfig `yaml:"device_firmware,omitempty" json:"device_firmware,omitzero" cfg:"expert"`
}

// DeviceFirmwareConfig configures the search for newer device firmware at
// eQ-3.
type DeviceFirmwareConfig struct {
	// DailyCheck has the daemon ask eQ-3's server once a day, per CCU, for
	// firmware newer than what its devices run, and warn about it. Off by
	// default: the request names the CCU's firmware version. Nothing is
	// downloaded. Read fresh, so a change needs no restart.
	DailyCheck bool `yaml:"daily_check,omitempty" json:"daily_check,omitempty" cfg:"expert"`
}

// AddonUpdateConfig configures the CCU add-on self-update checker
// (ADR 0057). Meaningful only on platforms where the capability probe
// passes (add-on build + firmware installer present); elsewhere the
// section has no effect.
type AddonUpdateConfig struct {
	// Enabled gates the background release checking — the boot-delayed
	// check and the recurring one alike (default true). The manual
	// check/install verbs stay available regardless. Tri-state so
	// "unset" and an explicit false are distinguishable, mirroring the
	// other Enabled toggles.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"expert"`
	// CheckInterval is the recurring release-check cadence, layered on
	// top of the delayed boot check and the manual check/install
	// verbs (ADR 0057 decision 4). Zero means "use the compiled-in default"
	// (24h, applied in [Config.applyDefaults]); disabling the periodic
	// check is Enabled=false, not a zero interval.
	CheckInterval time.Duration `yaml:"check_interval,omitempty" json:"check_interval,omitzero" cfg:"expert"`
	// IncludePrereleases widens the release check from final releases
	// to pre-releases as well (a `vX.Y.Z-beta.N` tag, which the release
	// workflow publishes as a GitHub pre-release). Default false: only
	// final releases are offered. Read fresh on every check, so a change
	// takes effect without a restart. A final release is offered either
	// way once it is newer than the running pre-release.
	IncludePrereleases bool `yaml:"include_prereleases,omitempty" json:"include_prereleases,omitempty" cfg:"expert"`
}

// PeriodicCheckEnabled reports the resolved background-check toggle
// (default true).
func (c AddonUpdateConfig) PeriodicCheckEnabled() bool {
	return orDefault(c.Enabled, true)
}

// BackupConfig configures automatic, scheduled CCU backups. Off by default
// (a backup touches the CCU and produces files, so it is opt-in). A change to
// any backup field (dir, schedule, keep_last) is restart-required.
type BackupConfig struct {
	// Dir is where the downloaded `.sbk` archives are kept. Empty means
	// `<data_dir>/backups`.
	//
	// It exists because the daemon's data directory is the wrong place for
	// them on a CCU add-on install: the data directory then lives under
	// /usr/local, which is exactly the tree the CCU's own backup archives,
	// so every CCU backup would carry all previously downloaded archives
	// and grow without bound. The add-on's service script points this at
	// the CCU's configured backup target (external storage) instead, and
	// any other deployment can aim it at a mount that is not the daemon's
	// state directory. Changing it needs a restart — the storage is
	// constructed once during bring-up.
	Dir string `yaml:"dir,omitempty" json:"dir,omitzero" cfg:"expert"`
	// Schedule is how often each configured central is backed up
	// automatically. Zero disables scheduled backups (manual backups via the
	// REST/UI surface still work).
	Schedule time.Duration `yaml:"schedule,omitempty" json:"schedule,omitzero" cfg:"expert"`
	// KeepLast bounds the number of scheduled backups retained per central:
	// after a successful backup the oldest beyond this count are pruned. Zero
	// keeps all.
	KeepLast int `yaml:"keep_last,omitempty" json:"keep_last,omitzero" cfg:"expert"`
}

// AlarmConfig configures the alarm engine (notes/concepts/alarm-concept.md §14).
// Relational alarm data (areas, sensors, outputs) is first-class
// domain data managed via REST/UI, not config material — this section
// carries only the global engine settings.
type AlarmConfig struct {
	// Enabled starts the alarm service; nil defaults to true (the
	// engine is inert without configured areas, so "on" is safe).
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
	// DefaultSirenSeconds bounds one acoustic activation when an
	// output does not configure its own duration.
	//
	// This field, MaxAcousticPerIncidentSeconds and StopVerifySeconds
	// are the operator-facing source of the three acoustic budgets: the
	// daemon copies them into the alarm engine's settings at wiring
	// time. Zero selects the default here; a negative value is refused
	// by validateAlarmSeconds rather than silently rewritten further
	// down.
	DefaultSirenSeconds int `yaml:"default_siren_seconds" json:"default_siren_seconds" cfg:"basic"`
	// MaxAcousticPerIncidentSeconds is the cumulative acoustic budget
	// of one incident across all re-triggers and restarts.
	MaxAcousticPerIncidentSeconds int `yaml:"max_acoustic_per_incident_seconds" json:"max_acoustic_per_incident_seconds" cfg:"expert"`
	// StopVerifySeconds bounds how long an unverified siren stop is
	// retried before it becomes a health incident.
	StopVerifySeconds int `yaml:"stop_verify_seconds" json:"stop_verify_seconds" cfg:"expert"`
	// JournalRetentionDays is the age at which alarm-journal entries are
	// pruned. Zero selects the default of 90 days; a negative value turns
	// the pruning off.
	JournalRetentionDays int `yaml:"journal_retention_days" json:"journal_retention_days" cfg:"basic"`
	// RestartLoopBreaker caps restore-driven output re-fires per
	// incident before degradation to optical and notifications.
	RestartLoopBreaker int `yaml:"restart_loop_breaker" json:"restart_loop_breaker" cfg:"expert"`
	// DuressVisibility bounds where a duress-code use or a silent panic
	// trigger may appear: "hidden", "notify_only" (default) or "full".
	//
	// The threat model is not that Home Assistant is insecure — it is
	// that whoever stands next to you sees the same screen you do. A
	// hallway wall tablet, or a lock-screen banner while the attacker
	// watches, defeats the covert trigger the feature exists for. But an
	// installation that notifies only through Home Assistant and runs no
	// webhook would get no duress notification at all under a
	// hidden-only policy, which is a safety function failing silently.
	// The trade-off therefore belongs to the operator.
	DuressVisibility string `yaml:"duress_visibility" json:"duress_visibility" cfg:"expert"`
}

// AlarmEnabled reports the tri-state Enabled flag with its nil→true
// default.
func (c AlarmConfig) AlarmEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// PersistenceConfig groups the cross-cutting persistence-tuning knobs
// that the daemon's SQLite-backed caches expose to operators. Each
// block defaults to "feature on, sensible defaults"; zero-valued
// fields fall back to the hard-coded constants the wiring uses.
//
// Today [PersistenceConfig.ValuesCache] is wired through. Future caches
// (e.g. linkprofile snapshots) get their own sub-block here.
type PersistenceConfig struct {
	ValuesCache ValuesCacheConfig `yaml:"values_cache,omitempty" json:"values_cache,omitzero" cfg:"expert"`
}

// ValuesCacheConfig overrides the defaults baked into the wire-DP
// VALUES persistence introduced by ADR 0019.
//
// All fields are optional. A zero value means "use the daemon
// default" — currently:
//   - Enabled:          true  (opt-out, not opt-in)
//   - FlushInterval:    60 s
//   - DisabledCentrals: empty (every central writes to the cache)
type ValuesCacheConfig struct {
	// Enabled is the master switch. Set to false to skip wiring the
	// store, the restore pass and the periodic flusher entirely.
	// Defaults to true (opt-out). Use *bool so the YAML decoder can
	// distinguish "not set" from "explicitly false".
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"expert"`

	// FlushInterval overrides the periodic-flush cadence. Zero falls
	// back to [adapter.DefaultValuesCacheFlushInterval] (60 s).
	FlushInterval time.Duration `yaml:"flush_interval,omitempty" json:"flush_interval,omitempty" cfg:"expert"`

	// DisabledCentrals lists central names whose data points must be
	// kept out of the cache entirely. Useful for test rigs in a
	// multi-CCU deployment where one central is non-production.
	// Empty list (default) caches every central.
	DisabledCentrals []string `yaml:"disabled_centrals,omitempty" json:"disabled_centrals,omitempty" cfg:"expert"`
}

// ValuesCacheEnabled reports whether the values cache should be wired
// for the central. Returns true when:
//   - the feature is enabled (default true), AND
//   - the central is NOT listed in DisabledCentrals.
func (c ValuesCacheConfig) ValuesCacheEnabled(centralName string) bool {
	if c.Enabled != nil && !*c.Enabled {
		return false
	}
	return !slices.Contains(c.DisabledCentrals, centralName)
}

// ReliabilityConfig overrides reliability-stack defaults. All fields
// default to the built-in values when zero; set them explicitly to pin
// behaviour. The built-in defaults are:
//   - command retry initial delay = 2s (go-hmrpc reliability.DefaultInitialBackoff)
//   - command throttle inter-command delay = 0 (no pacing)
type ReliabilityConfig struct {
	// CommandRetryInitialDelay overrides the first backoff delay in
	// [reliability.RetryConfig.Initial]. Zero (default) keeps the
	// production-hardened 2 s default (go-hmrpc reliability.DefaultInitialBackoff).
	// Lower it (e.g. 100ms) for a fast test rig.
	CommandRetryInitialDelay time.Duration `yaml:"command_retry_initial_delay,omitempty" json:"command_retry_initial_delay,omitempty" cfg:"expert"`

	// CommandThrottleInterCommandDelay overrides the minimum gap
	// between consecutive throttled commands. Zero (default) leaves the
	// openccu-loom throttle in "no inter-command pacing" mode. Set to
	// e.g. 50ms or 500ms to pin a specific gap on heavily-loaded
	// BidCos-RF interfaces.
	CommandThrottleInterCommandDelay time.Duration `yaml:"command_throttle_inter_command_delay,omitempty" json:"command_throttle_inter_command_delay,omitempty" cfg:"expert"`
}

// CCUDataConfig locates the archives produced by the CCU metadata
// extract scripts. Both paths are optional; graceful fallback is
// raw parameter / model names in the UI.
type CCUDataConfig struct {
	TranslationsPath string `yaml:"translations_path" json:"translations_path" cfg:"expert"`
	EasymodePath     string `yaml:"easymode_path" json:"easymode_path" cfg:"expert"`
}

// LoggingConfig controls structured logging.
//
// Overrides maps a dot-separated logger subsystem path
// (e.g. `openccu-loom.central.adapter`, or `go-hmrpc.receiver` for the
// callback listeners) to one of
// debug|info|warn|error. Static config-time overrides are useful for
// reproducing a known-noisy subsystem at boot; the diagnostics REST
// endpoint installs additional runtime overrides on top, with a TTL,
// without touching the YAML file.
type LoggingConfig struct {
	Level     string            `yaml:"level" json:"level" cfg:"basic"`   // debug|info|warn|error
	Format    string            `yaml:"format" json:"format" cfg:"basic"` // json|text|text-color
	Overrides map[string]string `yaml:"overrides,omitempty" json:"overrides,omitempty" cfg:"expert"`
}

// logLevels and logFormats are the accepted domains of [LoggingConfig].
//
// They are stated once because the same LoggingConfig value is validated
// at both config tiers — by [BootstrapConfig.Validate] before the
// database is open and by [Config.Validate] on every load and every
// section save. While each tier spelled the domain out for itself, a
// value added to one of them was invisible in the other: the daemon
// would boot on the new level while `openccu-loom backup` refused the
// same file, and the bootstrap parse error at daemon start is discarded,
// so the operator's env_file setting would go missing without a log
// line.
var (
	logLevels  = []string{"debug", "info", "warn", "error"}
	logFormats = []string{"json", "text", "text-color"}
)

// Boot defaults shared by both config tiers. Both are resolved before
// the database is open, and both are read again from the full tier, so a
// one-sided edit would leave the daemon and a CLI subcommand pointing at
// different state directories or bind addresses.
const (
	defaultDataDir    = "./var"
	defaultRESTListen = ":8119"
	defaultLogLevel   = "info"
	defaultLogFormat  = "json"
)

// applyDefaults fills the two logging leaves every tier defaults the
// same way. Overrides stays nil when unset — an empty map and no map
// behave identically at the sink.
func (l *LoggingConfig) applyDefaults() {
	if l.Level == "" {
		l.Level = defaultLogLevel
	}
	if l.Format == "" {
		l.Format = defaultLogFormat
	}
}

// validate rejects a level or format outside the accepted domain. The
// error strings name the field as the operator typed it, so both tiers
// and the SPA save toast read the same way.
func (l LoggingConfig) validate() error {
	if !slices.Contains(logLevels, l.Level) {
		return fmt.Errorf("config: invalid logging.level %q", l.Level)
	}
	if !slices.Contains(logFormats, l.Format) {
		return fmt.Errorf("config: invalid logging.format %q", l.Format)
	}
	return nil
}

// CallbackConfig governs the XML-RPC + BIN-RPC callback servers.
//
// PortRange, when set, takes precedence over Port for the XML-RPC
// listener. The precedence is what makes the range reachable at all:
// [Config.applyDefaults] fills Port with 8120, so a rule of "range
// applies only when Port is 0" could never fire once defaults had run —
// which is on every boot, and again on every DB-tier overlay.
type CallbackConfig struct {
	Host    string `yaml:"host" json:"host" cfg:"expert"`
	Port    int    `yaml:"port" json:"port" cfg:"expert"`         // XML-RPC; ignored when PortRange is set
	BinPort int    `yaml:"bin_port" json:"bin_port" cfg:"expert"` // BIN-RPC; 0 resolves to the 8129 default, same as Port — no range equivalent exists for this listener
	// PortRange bounds the XML-RPC listener to "<lo>-<hi>" (e.g.
	// "30000-30099"); the server binds the first free port in it. Empty
	// leaves Port in charge.
	PortRange      string `yaml:"port_range" json:"port_range" cfg:"expert"`
	PublicHost     string `yaml:"public_host" json:"public_host" cfg:"expert"`         // optional NAT override
	MaxConnections int    `yaml:"max_connections" json:"max_connections" cfg:"expert"` // per-listener concurrent-connection cap; 0 = default (64)
	// RestrictSourceIPs accepts callbacks only from the addresses of the
	// configured CCUs and from loopback. Nil means on: a callback carries no
	// credential, so its source address is the only thing that tells a CCU
	// from any other host on the network. False accepts every source, which a
	// daemon needs behind a NAT that rewrites the CCU's address.
	RestrictSourceIPs *bool `yaml:"restrict_source_ips,omitempty" json:"restrict_source_ips,omitempty" cfg:"expert"`
}

// SourceIPsRestricted reports whether the callback listeners accept only the
// configured CCUs, applying the default-true policy when the pointer is nil.
func (c CallbackConfig) SourceIPsRestricted() bool {
	return orDefault(c.RestrictSourceIPs, true)
}

// NorthConfig bundles north-bound server settings.
type NorthConfig struct {
	REST      NorthREST      `yaml:"rest" json:"rest" cfg:"basic"`
	UI        NorthUI        `yaml:"ui" json:"ui" cfg:"basic"`
	MQTT      NorthMQTT      `yaml:"mqtt" json:"mqtt" cfg:"basic"`
	Matter    NorthMatter    `yaml:"matter" json:"matter" cfg:"basic"`
	MCP       NorthMCP       `yaml:"mcp" json:"mcp" cfg:"basic"`
	Discovery NorthDiscovery `yaml:"discovery" json:"discovery" cfg:"basic"`
	Webhook   NorthWebhook   `yaml:"webhook" json:"webhook" cfg:"basic"`
	// Measurements is omitted from a serialised config while unset, like
	// every opt-in block that was added after the first stored sections.
	Measurements NorthMeasurements `yaml:"measurements,omitempty" json:"measurements,omitzero" cfg:"expert"`
}

// NorthMeasurements configures the measurement forwarder: the north-bound
// plane that hands numeric data-point values to an external time-series
// store. The daemon keeps no measurement history of its own. Default off.
//
// The shipped target speaks InfluxDB line protocol; Kind leaves room for
// further targets.
//
// This block is DB-tier config: it is seeded into the config_sections
// table and editable through the SPA, like north.mqtt.
type NorthMeasurements struct {
	// Enabled is the master switch. Defaults to false (opt-in). Use
	// *bool so the YAML decoder can distinguish "not set" from
	// "explicitly false".
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"expert"`

	// Kind selects the target. Empty or "influxdb" = InfluxDB line
	// protocol (the only target today).
	Kind string `yaml:"kind,omitempty" json:"kind,omitempty" cfg:"expert"`

	// Endpoint is the base URL of the target (e.g. http://influx:8086). A
	// login in it is not sent: the write token takes the Authorization header.
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty" cfg:"expert"`

	// Org and Bucket are the InfluxDB v2 write target.
	Org    string `yaml:"org,omitempty" json:"org,omitempty" cfg:"expert"`
	Bucket string `yaml:"bucket,omitempty" json:"bucket,omitempty" cfg:"expert"`

	// TokenEnv names the environment variable that holds the write
	// token. The token is a secret and is never stored in config (ADR
	// 0027); the daemon reads os.Getenv(TokenEnv) at wiring time.
	TokenEnv string `yaml:"token_env,omitempty" json:"token_env,omitempty" cfg:"expert"`

	// FlushInterval overrides how often buffered samples are written to
	// the target. Zero falls back to the daemon default (5s).
	FlushInterval time.Duration `yaml:"flush_interval,omitempty" json:"flush_interval,omitempty" cfg:"expert"`

	// Include lists parameter-name globs to forward. Empty (default)
	// forwards every numeric VALUES parameter. A non-empty list forwards
	// only parameters matching at least one pattern (e.g. "TEMPERATURE",
	// "*POWER*", "ACTUAL_*").
	Include []string `yaml:"include,omitempty" json:"include,omitempty" cfg:"expert"`

	// Exclude lists parameter-name globs to drop. Exclude always wins
	// over Include. Empty (default) excludes nothing.
	Exclude []string `yaml:"exclude,omitempty" json:"exclude,omitempty" cfg:"expert"`

	// DisabledCentrals lists central names whose data points must not be
	// forwarded. Empty (default) forwards every central.
	DisabledCentrals []string `yaml:"disabled_centrals,omitempty" json:"disabled_centrals,omitempty" cfg:"expert"`
}

// MeasurementsKindInfluxDB is the one forwarding target the daemon ships.
const MeasurementsKindInfluxDB = "influxdb"

// IsEnabled reports whether the forwarder is switched on at all,
// independent of any single central.
func (c NorthMeasurements) IsEnabled() bool {
	return c.Enabled != nil && *c.Enabled
}

// EnabledFor reports whether the named central is forwarded: the feature
// is on and the central is not in DisabledCentrals.
func (c NorthMeasurements) EnabledFor(centralName string) bool {
	return c.IsEnabled() && !slices.Contains(c.DisabledCentrals, centralName)
}

// validate checks the block when it is switched on. A disabled block is
// not validated: an operator may keep a half-filled target around.
func (c NorthMeasurements) validate() error {
	if !c.IsEnabled() {
		return nil
	}
	if k := strings.ToLower(c.Kind); k != "" && k != MeasurementsKindInfluxDB {
		return fmt.Errorf("config: north.measurements.kind %q is not supported (use %q)", c.Kind, MeasurementsKindInfluxDB)
	}
	if strings.TrimSpace(c.Endpoint) == "" {
		return errors.New("config: north.measurements.endpoint is required when north.measurements.enabled is true")
	}
	return nil
}

// NorthWebhook configures the outbound webhook bridge — a north-bound
// adapter that POSTs a signed JSON payload to an operator-configured URL on
// datapoint, system-status and incident events. Disabled by default.
//
// A single endpoint is supported. Several would need secret-class values
// masked inside list elements and a stable element identity across config
// edits, neither of which the secret round-trip handles.
type NorthWebhook struct {
	// Enabled is the feature flag. Default false; while disabled the daemon
	// subscribes to no event bus and POSTs nothing. Changing it is
	// restart-required (the bridge is wired once at boot).
	Enabled bool `yaml:"enabled" json:"enabled" cfg:"basic"`

	// URL is the absolute http(s) endpoint the bridge POSTs each event to.
	// Empty disables delivery even when Enabled is true. A user name and a
	// password in it are sent as Basic authentication.
	URL string `yaml:"url" json:"url" cfg:"basic"`

	// Secret is the shared key for the HMAC-SHA256 body signature sent in
	// the X-OpenCCU-Signature header. Empty means the bridge sends no
	// signature header (receiver cannot verify authenticity).
	Secret string `yaml:"secret" json:"secret" cfg:"secret"`

	// Events is an allowlist of event-type tags to deliver (e.g.
	// "datapoint.value_changed"). Empty means all supported events.
	Events []string `yaml:"events" json:"events" cfg:"basic"`

	// Centrals is an allowlist of central names to deliver events for.
	// Empty means all centrals.
	Centrals []string `yaml:"centrals" json:"centrals" cfg:"basic"`

	// ParameterGlob, when set, restricts datapoint events to those whose
	// parameter name matches the glob (e.g. "*TEMPERATURE*"). Empty means
	// no parameter filter. Non-datapoint events are unaffected.
	ParameterGlob string `yaml:"parameter_glob" json:"parameter_glob" cfg:"expert"`

	// TimeoutMs is the per-delivery HTTP timeout in milliseconds. Zero
	// selects the 10s default; a negative value is rejected by
	// [Config.Validate] rather than silently falling back to it.
	TimeoutMs int `yaml:"timeout_ms" json:"timeout_ms" cfg:"expert"`

	// Inbound is the reverse direction: a REST surface external systems POST
	// to in order to set a datapoint value or trigger a program. Disabled by
	// default and independent of the outbound endpoint above.
	Inbound NorthWebhookInbound `yaml:"inbound" json:"inbound" cfg:"basic"`
}

// Timeout returns the configured per-delivery timeout, or the 10s default
// when TimeoutMs is unset (zero or negative).
func (w NorthWebhook) Timeout() time.Duration {
	if w.TimeoutMs <= 0 {
		return 10 * time.Second
	}
	return time.Duration(w.TimeoutMs) * time.Millisecond
}

// NorthWebhookInbound configures the inbound webhook REST surface — the
// endpoints external systems POST to in order to set a datapoint value
// (`POST /api/v1/webhook/value`) or trigger a program
// (`POST /api/v1/webhook/program`). These are real device writes / program
// runs, so they carry the same authorization weight as the equivalent REST
// calls. Disabled by default; the routes are mounted only when Enabled, so
// toggling it is restart-required (mirrors the outbound bridge).
type NorthWebhookInbound struct {
	// Enabled is the feature flag. Default false; while disabled the daemon
	// mounts no inbound webhook route (404).
	Enabled bool `yaml:"enabled" json:"enabled" cfg:"basic"`

	// Token is an optional inbound-specific bearer token accepted in addition
	// to the normal REST auth chain, so a header-only caller (e.g. a doorbell)
	// can POST without a session or user token. Empty means only the normal
	// auth chain applies. Sent as `Authorization: Bearer <token>`.
	Token string `yaml:"token" json:"token" cfg:"secret"`
}

// NorthMCP configures the Model Context Protocol server — a north-bound
// adapter that exposes the domain to LLM agents as tools over a
// Streamable-HTTP transport. Disabled by default; read-only even when
// enabled until AllowWrites is also set. See ADR 0025.
type NorthMCP struct {
	// Enabled is the feature flag. Default false; flip explicitly to
	// expose the MCP server. While disabled the daemon registers no MCP
	// route and advertises no mcp.* capability.
	Enabled bool `yaml:"enabled" json:"enabled" cfg:"basic"`

	// AllowWrites gates the write-capable tools (set_datapoint, …).
	// Default false: enabling the adapter alone yields a read-only
	// surface. An operator who wants agent-driven control opts in twice.
	AllowWrites bool `yaml:"allow_writes" json:"allow_writes" cfg:"basic"`

	// Path is the HTTP mount path for the Streamable-HTTP transport,
	// served on the existing REST listener. Defaults to "/mcp".
	Path string `yaml:"path" json:"path" cfg:"expert"`
}

// MountPath returns the configured MCP mount path, or the "/mcp"
// default when unset.
func (m NorthMCP) MountPath() string {
	if m.Path == "" {
		return "/mcp"
	}
	return m.Path
}

// mcpMountPathPattern is the shape [NorthMCP.MountPath] must have to be
// usable as an http.ServeMux pattern: one or more slash-separated segments
// of URI-unreserved characters. Anything outside that set is rejected
// rather than sanitised — a wildcard brace makes ServeMux panic while
// parsing the pattern, and a percent escape would mount the adapter on a
// path the operator did not write.
var mcpMountPathPattern = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)

// ValidateMountPath reports why the effective mount path cannot be
// registered on the daemon's HTTP mux.
//
// The value is handed to http.ServeMux verbatim, and ServeMux answers a
// malformed pattern with a panic during registration, not an error: the
// daemon dies in bring-up, on every subsequent start, with the offending
// value already persisted and the UI that would fix it unreachable. The
// root mount is rejected for the same reason — the MCP mount registers
// "/" itself as the fall-through to the REST router, so mounting MCP
// there registers one pattern twice.
func (m NorthMCP) ValidateMountPath() error {
	path := m.MountPath()
	if !mcpMountPathPattern.MatchString(path) {
		return fmt.Errorf(
			"config: north.mcp.path must be an absolute path of unreserved characters "+
				"with no trailing slash (e.g. %q): %q", "/mcp", path,
		)
	}
	return nil
}

// NorthDiscovery groups LAN-discovery surfaces external clients use
// to locate the daemon without manual configuration. See ADR 0021.
type NorthDiscovery struct {
	MDNS NorthDiscoveryMDNS `yaml:"mdns" json:"mdns" cfg:"basic"`
	SSDP NorthDiscoverySSDP `yaml:"ssdp" json:"ssdp" cfg:"basic"`
}

// NorthDiscoverySSDP configures active SSDP / UPnP discovery of Homematic /
// OpenCCU central units on the LAN. When enabled the daemon periodically
// multicasts an M-SEARCH, follows each responder's `basic_dev.cgi`, and
// surfaces matching CCUs in the UI so the operator can adopt or ignore them.
//
// Default is enabled: it only reads the network (a multicast probe — no data
// about the daemon leaves the LAN) and simply finds nothing when multicast is
// unavailable (e.g. some container network setups).
type NorthDiscoverySSDP struct {
	// Enabled toggles the discovery scan. Defaults to true.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
	// Interval is how often the daemon re-runs the M-SEARCH scan. Zero / unset
	// falls back to 60s.
	Interval time.Duration `yaml:"interval" json:"interval" cfg:"basic"`
}

// IsEnabled reports whether SSDP discovery is on, applying the default-true
// policy when the pointer is nil.
func (s NorthDiscoverySSDP) IsEnabled() bool {
	return orDefault(s.Enabled, true)
}

// ResolveInterval returns the configured scan interval, defaulting to 60s.
func (s NorthDiscoverySSDP) ResolveInterval() time.Duration {
	if s.Interval <= 0 {
		return 60 * time.Second
	}
	return s.Interval
}

// NorthDiscoveryMDNS configures the daemon's self-advertisement on
// the local network via mDNS / Zeroconf. When enabled, the daemon
// publishes one `_openccu-loom._tcp.local.` record whose port mirrors
// `North.REST.Listen` so Home Assistant (and other zeroconf-aware
// clients) can auto-discover the instance.
//
// Default is enabled — opt-out is intended for security-sensitive
// deployments where LAN visibility of the daemon is unwanted.
type NorthDiscoveryMDNS struct {
	// Enabled toggles the advertisement. Defaults to true.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
	// InstanceName is the leftmost label of the SRV / TXT record
	// (`<instance>._openccu-loom._tcp.local.`). Empty falls back to
	// the OS hostname (with any `.local` suffix stripped).
	InstanceName string `yaml:"instance_name" json:"instance_name" cfg:"basic"`
}

// IsEnabled reports whether mDNS advertisement is on, applying the
// default-true policy when the pointer is nil.
func (m NorthDiscoveryMDNS) IsEnabled() bool {
	return orDefault(m.Enabled, true)
}

// ResolveInstanceName returns the configured InstanceName or the OS
// hostname (with any ".local" suffix stripped) when unset. Beyond mDNS
// advertising, this is the daemon's instance identity used as the
// leading component of the wire interface_id (ADR-0024).
func (m NorthDiscoveryMDNS) ResolveInstanceName() string {
	if m.InstanceName != "" {
		return m.InstanceName
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return strings.TrimSuffix(h, ".local")
	}
	return ""
}

// The values of [NorthMatter.TCP]. MatterTCPOff is what an unset key
// defaults to.
const (
	MatterTCPOff      = "off"
	MatterTCPIncoming = "incoming"
	MatterTCPOutgoing = "outgoing"
	MatterTCPBoth     = "both"
)

// MatterTCPModes lists the accepted [NorthMatter.TCP] values, in the
// order the validator names them.
var MatterTCPModes = []string{MatterTCPOff, MatterTCPIncoming, MatterTCPOutgoing, MatterTCPBoth}

// NorthMatter configures the Matter bridge runtime. Disabled by
// default — when enabled, the daemon stands up the UDP listener,
// assembles the endpoint topology, and advertises via mDNS. See
// ADR 0012 for the rollout plan.
type NorthMatter struct {
	// Enabled is the feature flag. Defaults to false; flip explicitly
	// when running the bridge against commissioners.
	Enabled bool `yaml:"enabled" json:"enabled" cfg:"basic"`

	// Listen is the UDP bind address. Empty defaults to ":5540" via
	// the udp package's MatterPort default. Use ":0" in tests / CI to
	// let the OS pick a port.
	Listen string `yaml:"listen" json:"listen" cfg:"expert"`

	// PreferIPv4 forces an IPv4-only socket. Default (false) opens an
	// IPv6 dual-stack socket which also accepts IPv4 traffic.
	PreferIPv4 bool `yaml:"prefer_ipv4" json:"prefer_ipv4" cfg:"expert"`

	// TCP selects the Matter TCP transport roles (Matter 1.4+, matter.js
	// NetworkServer.ts resolveTcpConfig): "off" (the default — UDP only,
	// the operational record carries no T key), "incoming" (accept TCP
	// connections on the UDP port — the tcpServer role), "outgoing" (open
	// them — the tcpClient role) or "both". A controller that supports
	// TCP then moves large payloads (wildcard reads, OTA) off MRP.
	TCP string `yaml:"tcp" json:"tcp" cfg:"expert"`

	// ExposeSecondaryChannels, when true, projects a device's secondary
	// channel-group members — the status transmitter channel and the
	// additional virtual-receiver actor channels — as their own Matter
	// endpoints in addition to the primary (group-master) channel.
	//
	// Default false: one physical HmIP device projects a SINGLE Matter
	// endpoint from its primary channel. A switch / dimmer / cover / lock /
	// siren / valve models its actor as a channel group (primary receiver +
	// a status transmitter + extra virtual-receiver link slots); exposing
	// every member would surface the same physical device as several
	// duplicate endpoints in Apple / Google Home. This mirrors HA-Discovery,
	// which already marks secondary channels enabled-by-default false.
	//
	// Matter-only: MQTT, HA-Discovery and the REST/WS surfaces always carry
	// every channel regardless of this flag.
	ExposeSecondaryChannels bool `yaml:"expose_secondary_channels" json:"expose_secondary_channels" cfg:"expert"`

	// IncludeMeasurements exposes derived sensors — apparent temperature,
	// dew point, dew-point spread, enthalpy, frost point, vapor
	// concentration, operating-voltage level and derived binary state —
	// as Matter measurement endpoints alongside the device's primary
	// projection.
	//
	// Off by default because these are calculated from data the CCU
	// already reports rather than read from the device: a controller that
	// shows every one of them turns a single wall thermostat into a row
	// of sensors most users did not ask for. ADR 0049 keeps genuine extra
	// sensors visible, and this flag is how an operator opts into the
	// derived ones.
	//
	// The exposure surface offers these data points regardless of this
	// flag — it reports what the model *can* project — so a data point
	// allowlisted while the flag is off stays allowlisted and starts
	// materialising the moment it is turned on.
	//
	// Matter-only: MQTT, HA-Discovery and the REST/WS surfaces always
	// carry derived sensors regardless of this flag.
	IncludeMeasurements bool `yaml:"include_measurements" json:"include_measurements" cfg:"expert"`

	// ThermostatHoldAndRunningState serves two more attributes on every
	// bridged thermostat: whether it heats right now
	// (ThermostatRunningState) and whether it follows its week program
	// (TemperatureSetpointHold: Off is HM AUTO, On is MANU), two optional
	// attributes of the Thermostat cluster.
	//
	// Off by default until Apple Home and Google Home are verified with
	// it. Off leaves the thermostat surface exactly as it was.
	// Switching it — on or off — changes the thermostat's surface, and
	// Apple Home has been observed to need the bridge paired again after
	// such a change. It is kept apart from ThermostatSchedules so each can
	// be tried alone.
	ThermostatHoldAndRunningState bool `yaml:"thermostat_hold_and_running_state" json:"thermostat_hold_and_running_state" cfg:"expert"`

	// ThermostatSchedules serves a thermostat's week programs as the
	// MatterScheduleConfiguration feature: read, switched and written.
	// matter.js implements the feature but does not run a schedule against
	// the clock (ThermostatServer.ts:218-219 at db91886c); the CCU does.
	//
	// Off by default. Off leaves the thermostat surface exactly as it was.
	// Switching it — on or off — changes the thermostat's surface, and
	// Apple Home has been observed to need the bridge paired again after
	// such a change. With both this and ThermostatHoldAndRunningState on
	// (one switch then), an Apple Home pairing failed outright; which part
	// Apple refuses is not measured.
	ThermostatSchedules bool `yaml:"thermostat_schedules" json:"thermostat_schedules" cfg:"expert"`

	// SpecLevel caps what the bridge serves at a Matter specification
	// level go-fabric knows (one of go-fabric's schema.Levels, e.g.
	// "1.4.2"): optional surface the level does not know is not served,
	// and a device whose type the level does not know is not exposed.
	// Empty is go-fabric's own level, which changes nothing. Meant for a
	// controller that is known to work up to one level.
	SpecLevel string `yaml:"spec_level" json:"spec_level" cfg:"expert"`

	// ControllerProfile names the Matter controller the bridge is paired
	// with (one of go-fabric's surface.Profiles: alexa, apple-home,
	// google-home, home-assistant, smartthings). A profile removes what
	// go-fabric has reproduced that controller failing on and records a
	// warning for what was only reported. Empty selects none.
	ControllerProfile string `yaml:"controller_profile" json:"controller_profile" cfg:"expert"`

	// VendorID is the Matter vendor identifier the bridge reports. Vendor
	// identifiers are allocated by the Connectivity Standards Alliance
	// (Matter Core 1.6.1 §2.5.2). Defaults to 0xFFF1 when unset, the first
	// of the test vendor ids 0xFFF1 to 0xFFF4 that section reserves for
	// test and development — never ship that value in production.
	VendorID uint16 `yaml:"vendor_id" json:"vendor_id" cfg:"expert"`

	// ProductID is the vendor-assigned product identifier. Defaults
	// to 0x8000 when unset.
	ProductID uint16 `yaml:"product_id" json:"product_id" cfg:"expert"`

	// NodeLabel is the bridge's user-visible label. Defaults to
	// "openccu-loom" when unset.
	NodeLabel string `yaml:"node_label" json:"node_label" cfg:"basic"`

	// Discriminator is the 12-bit Matter commissioning discriminator.
	// Defaults to 0xF00 when unset.
	Discriminator uint16 `yaml:"discriminator" json:"discriminator" cfg:"expert"`

	// MDNSAdvertise selects the mDNS advertiser implementation:
	//   - "" (unset): defaults to "zeroconf" — commissioners can only
	//     discover the bridge when its records are actually on the
	//     network, so the enabled bridge advertises by default.
	//   - "zeroconf": multicast `_matter._tcp` + `_matterc._udp` records
	//     so commissioners (Apple Home, Google Home, chip-tool) find the
	//     bridge by service-type instead of needing an explicit IP/port.
	//     The commissionable record is published with `_L<long>` /
	//     `_S<short>` / `_V<vendor>` subtypes whenever a commissioning
	//     window is open and withdrawn on close.
	//   - "noop": explicit opt-out — in-memory only, no multicast
	//     traffic. Fine for unit tests and when discovery is handled
	//     out-of-band. Commissioning by QR scan CANNOT work in this
	//     mode; commissioners never see the bridge.
	MDNSAdvertise string `yaml:"mdns_advertise" json:"mdns_advertise" cfg:"expert"`

	// MDNSInterfaces restricts the node's mDNS responder to the named host
	// interfaces (go-fabric node.MDNS.Interfaces): it announces and answers
	// on them alone, with their addresses. Empty, the default, keeps every
	// multicast-capable interface. A container or virtualisation bridge
	// (docker0, hassio, …) stays filtered even when named. A name the host
	// does not have is accepted and reported by the node's mDNS diagnosis.
	// Meant for a dual-homed host behind an mDNS reflector, whose
	// controllers would otherwise cache the far network's address too.
	MDNSInterfaces []string `yaml:"mdns_interfaces,omitempty" json:"mdns_interfaces,omitempty" cfg:"expert"`

	// Commissioning configures the PASE credentials the node facade
	// runs the bridge's own commissioning window on. A valid Passcode
	// is the long-lived setup code (printed labels, the REST window on
	// configured credentials); Passcode=0 makes the daemon run the
	// process on a random passcode, which the REST window on
	// configured credentials then refuses — the ephemeral window
	// needs no configured passcode.
	Commissioning NorthMatterCommissioning `yaml:"commissioning" json:"commissioning" cfg:"basic"`

	// CASE is accepted for compatibility and has no effect: the node
	// facade answers CASE with the operational identity each commissioner
	// installed (NOC + ICAC + operational private key + IPK), persisted
	// per fabric and rehydrated at boot, so commissioned controllers
	// reconnect without re-pairing. The operational private key is
	// stored unencrypted at rest; protecting the data directory is the
	// operator's responsibility.
	CASE NorthMatterCASE `yaml:"case" json:"case" cfg:"expert"`

	// Attestation configures the bridge's Device Attestation surface
	// (DAC + PAI + CD bytes + DAC private key). When the chain the four
	// paths name loads, the bridge's OperationalCredentials cluster
	// (go-fabric cluster/core) presents it to commissioners. With all
	// four empty the node facade builds the CSA test chain for the
	// configured vendor and product, which the ecosystems and chip-tool
	// accept as a test device. A named chain that does not load closes
	// new commissioning; see [NorthMatterAttestation].
	Attestation NorthMatterAttestation `yaml:"attestation" json:"attestation" cfg:"expert"`

	// DevRotateUniqueIDs mixes a per-boot 16-byte random salt into
	// every bridged endpoint's Matter UniqueID derivation. Default
	// false matches matter.js + chip's "stable UniqueID across
	// restarts" behaviour — production Apple Home / Google Home
	// installations rely on a stable identity per (bridge, endpoint)
	// to recognise accessories after a daemon restart. Setting this
	// to true rotates the identity at every boot, which is useful for
	// a controller test that asserts the UID changes across
	// restarts, and for the dev-mode "force-fresh-pair" workflow
	// after an Apple HMHome cache corruption. Toggling this in
	// production breaks accessory recognition; users must re-link
	// every device in the Home app after each daemon restart.
	DevRotateUniqueIDs bool `yaml:"dev_rotate_unique_ids" json:"dev_rotate_unique_ids" cfg:"expert"`

	// EnableTimeSync mounts the TimeSynchronization cluster (0x0038) on the
	// Root endpoint. Tri-state via *bool: nil / false → not mounted, which is
	// the safe default — matter.js lists TimeSynchronization as optional-only
	// on the RootNode and Apple Home's HAP service mapper may reject an
	// unexpected RootNode cluster at pairing. Set true only when a controller
	// genuinely needs the bridge to expose a time-sync surface (re-pair
	// afterwards).
	EnableTimeSync *bool `yaml:"enable_time_sync,omitempty" json:"enable_time_sync,omitempty" cfg:"expert"`
}

// TimeSyncEnabled reports whether the TimeSynchronization cluster (0x0038)
// should be mounted on the Root endpoint. Default (unset) is false.
func (m NorthMatter) TimeSyncEnabled() bool {
	return m.EnableTimeSync != nil && *m.EnableTimeSync
}

// WithDefaults returns a copy of m with every documented zero-value
// default applied. This is the single defaulting point for the Matter
// runtime: the bridge core, the commissioning-window opener, the mDNS
// advertisement, and the REST setup-payload endpoint must all consume
// the SAME defaulted view. Defaulting only a subset used to split the
// bridge identity: the bridge core saw discriminator 0xF00 while the
// QR code, manual code, and mDNS TXT record carried the raw 0 —
// commissioners then filtered for the wrong discriminator.
//
// The persisted config is never mutated — operators keep seeing (and
// saving) their own values; unset fields stay unset on disk.
func (m NorthMatter) WithDefaults() NorthMatter {
	out := m
	if out.VendorID == 0 {
		out.VendorID = 0xFFF1
	}
	if out.ProductID == 0 {
		out.ProductID = 0x8000
	}
	if out.NodeLabel == "" {
		out.NodeLabel = "openccu-loom"
	}
	if out.Discriminator == 0 {
		out.Discriminator = 0xF00
	}
	if out.TCP == "" {
		out.TCP = MatterTCPOff
	}
	if out.MDNSAdvertise == "" {
		// An enabled bridge that never advertises is undiscoverable —
		// operators read "Matter enabled + passcode set" as pairable, so
		// the default must put records on the network. "noop" remains an
		// explicit opt-out for hermetic tests / out-of-band discovery.
		out.MDNSAdvertise = "zeroconf"
	}
	if out.Commissioning.Iterations == 0 {
		// The spec floor, taken from the package that owns the window
		// the validator also checks against — a literal here could drift
		// below its own validator and make the default unsavable.
		out.Commissioning.Iterations = spake2.IterationsMin
	}
	return out
}

// NorthMatterAttestation carries vendor-supplied attestation
// material. All four files are PEM- or DER-encoded; the loader
// auto-detects format on read. The DAC private key MUST match the
// public key embedded in the DAC certificate. All four empty selects the
// CSA test chain; any path set makes the chain mandatory. A chain that does
// not load — a file missing, a key that is not the DAC's — shuts new
// commissioning rather than pairing as the test vendor; the bridge keeps
// serving the controllers already paired, since attestation is checked only
// while commissioning.
//
// Operators that ship a real device under their own VID + PID
// populate all four fields. Test deployments leave them empty; the CSA
// test chain pairs with Apple Home, Google Home and chip-tool without
// `--bypass-attestation-verifier`.
type NorthMatterAttestation struct {
	// DACPath is the filesystem path to the Device Attestation
	// Certificate. PEM (".pem") or DER (".der") accepted; the
	// loader sniffs the magic bytes.
	DACPath string `yaml:"dac_path" json:"dac_path" cfg:"expert"`
	// DACKeyPath is the filesystem path to the DAC's P-256 private
	// key. PEM or DER, PKCS#8 or SEC1 (attestation.LoadChainFiles).
	// Path itself is operator-visible; the file's contents are treated
	// as a secret.
	DACKeyPath string `yaml:"dac_key_path" json:"dac_key_path" cfg:"secret"`
	// PAIPath is the filesystem path to the Product Attestation
	// Intermediate cert.
	PAIPath string `yaml:"pai_path" json:"pai_path" cfg:"expert"`
	// CDPath is the filesystem path to the CSA-signed Certification
	// Declaration (CMS message).
	CDPath string `yaml:"cd_path" json:"cd_path" cfg:"expert"`
}

// NorthMatterCommissioning carries the parameters the PASE acceptor
// needs to verify a commissioner. The values are typically printed
// on the device's setup-code label or QR sheet; never check them
// into source control.
type NorthMatterCommissioning struct {
	// Passcode is the 27-bit Matter setup code (Matter Core 1.6.1
	// §5.1.1.6), between 00000001 and 99999998. With 0 the daemon runs
	// on a random passcode nobody is shown and refuses the window on
	// configured credentials; the ephemeral window works without one.
	//
	// The range is enforced — together with the trivially-guessable
	// codes the spec forbids (§5.1.7.1) — by validateMatter, which asks
	// go-fabric's secure/setup.IsValidSetupPIN so the config tier and
	// the PASE builder accept exactly the same set.
	Passcode uint32 `yaml:"passcode" json:"passcode" cfg:"secret"`

	// Iterations is the PBKDF2 iteration count (1000..100000 per
	// Matter Core 1.6.1 §3.9). Defaults to 1000 when 0.
	Iterations int `yaml:"iterations" json:"iterations" cfg:"expert"`

	// ConcurrentPairings is accepted for compatibility and has no
	// effect: go-fabric's node facade, which runs the bridge since ADR
	// 0084 phase 3, isolates the PASE adapter per exchange always, so
	// multiple commissioners can pair in parallel whatever this says.
	ConcurrentPairings bool `yaml:"concurrent_pairings" json:"concurrent_pairings" cfg:"expert"`

	// EphemeralWindow, when true, makes every REST-driven Open
	// Commissioning Window call generate a fresh discriminator +
	// passcode + Spake2+ verifier for the window's lifetime. The
	// configured Passcode then serves only the window the uncommissioned
	// node opens at start (e.g. the operator pre-prints a label code).
	//
	// Recommended for production: pairing codes auto-rotate and the
	// configured passcode never leaves the bridge process. The window
	// runs on the node facade's basic window with the fresh
	// credentials; the configured ones return when it closes.
	EphemeralWindow bool `yaml:"ephemeral_window" json:"ephemeral_window" cfg:"basic"`

	// WindowWhileUnpaired, when true, keeps the bridge open for pairing
	// for as long as it has no controller: it opens its commissioning
	// window at start and after the last controller is removed, for up to
	// 48 hours, on the configured passcode, or on random credentials nobody
	// is shown when none is configured. False, the default, opens none: the
	// bridge is not commissionable until the operator opens a window on the
	// Matter pairing page. The inverse of go-fabric's
	// node.Commissioning.WindowOnDemand.
	//
	// It replaces `window_on_demand`, whose default was the open window. A
	// stored section carries every key, so its false says nothing about
	// what the operator wants; the old key is dropped when it is read.
	WindowWhileUnpaired bool `yaml:"window_while_unpaired" json:"window_while_unpaired" cfg:"basic"`

	// retiredSalt records that the source still set `salt`, a key the
	// daemon no longer reads: go-fabric draws a fresh PBKDF salt for every
	// commissioning window it opens, as matter.js does, so a configured
	// salt never reached a commissioner. A file or a stored section that
	// still carries it loads as before — the key is dropped — and the
	// bridge start names it ([NorthMatterCommissioning.SetsRetiredSalt]).
	retiredSalt bool
}

// SetsRetiredSalt reports whether the source this value was decoded from
// still set the retired `salt` key.
func (c NorthMatterCommissioning) SetsRetiredSalt() bool { return c.retiredSalt }

// UnmarshalYAML decodes the block and notes a retired `salt` key, which
// the YAML decoder would otherwise drop without a trace.
func (c *NorthMatterCommissioning) UnmarshalYAML(value *yaml.Node) error {
	type alias NorthMatterCommissioning
	if err := value.Decode((*alias)(c)); err != nil {
		return err
	}
	if value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(value.Content); i += 2 {
			if value.Content[i].Value == "salt" && value.Content[i+1].Value != "" {
				c.retiredSalt = true
			}
		}
	}
	return nil
}

// UnmarshalJSON tolerates a JSON string for `passcode` in addition to a
// number. Config UIs render the Matter setup code as a secret text field
// (it is an 8-digit code where leading zeros are significant), so the
// REST section-PUT body arrives with the passcode quoted; decoding that
// straight into a uint32 otherwise fails with "cannot unmarshal string
// ... of type uint32". Every other field keeps strict decoding, including
// rejection of unknown keys, to match the section-validation contract.
//
// JSON only: yaml.v3 calls [NorthMatterCommissioning.UnmarshalYAML]
// instead, so config.yaml continues to use a plain numeric passcode.
//
// The shadow field is seeded with the receiver's current passcode so an
// omitted `passcode` key keeps the stored value, exactly as every field
// decoded through the embedded alias does. The DB-tier overlay decodes a
// stored section onto the config the YAML tier already produced, and its
// contract is that a key the payload omits keeps the value underneath —
// an unconditional overwrite would zero the operator's setup code the
// moment a single stored row omits that one leaf, silently leaving the
// Matter bridge advertising with no pairing handler attached.
func (c *NorthMatterCommissioning) UnmarshalJSON(data []byte) error {
	type alias NorthMatterCommissioning
	aux := &struct {
		Passcode flexUint32 `json:"passcode"`
		// Salt takes the retired key a section stored by an earlier
		// release still carries, which the strict decode would refuse.
		Salt *string `json:"salt"`
		// WindowOnDemand is the key WindowWhileUnpaired replaced.
		WindowOnDemand *bool `json:"window_on_demand"`
		*alias
	}{Passcode: flexUint32(c.Passcode), alias: (*alias)(c)}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(aux); err != nil {
		return err
	}
	c.Passcode = uint32(aux.Passcode)
	if aux.Salt != nil && *aux.Salt != "" {
		c.retiredSalt = true
	}
	return nil
}

// flexUint32 decodes a uint32 from either a JSON number or a numeric
// JSON string. An empty string decodes to 0; a JSON null leaves the
// receiver untouched, matching encoding/json's treatment of null for
// non-pointer types.
type flexUint32 uint32

func (f *flexUint32) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		if s = strings.TrimSpace(s); s == "" {
			*f = 0
			return nil
		}
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return fmt.Errorf("invalid numeric string %q: %w", s, err)
		}
		*f = flexUint32(n)
		return nil
	}
	var n uint32
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	*f = flexUint32(n)
	return nil
}

// NorthMatterCASE is accepted for compatibility and has no effect: the
// operational identity CASE answers with is the one each commissioner
// installs through AddNOC, persisted per fabric and reloaded at boot by
// go-fabric's node facade (ADR 0084 phase 3). Before the first AddNOC the
// facade answers Sigma1 with an ephemeral key that cannot complete a
// handshake, so there is no identity to configure.
type NorthMatterCASE struct {
	// NodeID is ignored; the operational node id is the one the
	// commissioner assigns in the NOC.
	NodeID uint64 `yaml:"node_id" json:"node_id" cfg:"expert"`

	// FabricID is ignored; the fabric id is the one the commissioner's
	// NOC carries.
	FabricID uint64 `yaml:"fabric_id" json:"fabric_id" cfg:"expert"`
}

// TracingConfig controls span export to an external collector.
// Export is disabled by default (empty OTLPEndpoint).
type TracingConfig struct {
	// OTLPEndpoint, when non-empty, enables OTLP/HTTP trace export to
	// <endpoint>/v1/traces. Empty (default) disables export. A user name and
	// a password in it are sent as Basic authentication.
	OTLPEndpoint string `yaml:"otlp_endpoint" json:"otlp_endpoint" cfg:"expert"`
}

// NorthREST configures the REST+WS server.
type NorthREST struct {
	Listen string   `yaml:"listen" json:"listen" cfg:"basic"`
	CORS   []string `yaml:"cors" json:"cors" cfg:"basic"`
	// PublicURL is the externally-reachable base URL of this daemon's
	// REST + Config-UI surface, e.g. "https://loom.example.de". Set it
	// when the daemon sits behind a reverse proxy (Traefik, nginx, …)
	// that terminates TLS and routes a hostname to the REST listener:
	// the CCU add-on's "Open Config UI" button then links straight at
	// the proxy instead of the direct host:port heuristic, which a
	// browser on the public side cannot reach. Empty (the default) keeps
	// the heuristic — correct for a LAN install hitting the CCU directly.
	// No path suffix: the SPA mount (/app/) is appended by ConfigUIURL.
	PublicURL string `yaml:"public_url" json:"public_url" cfg:"basic"`
	// Enabled is the master switch for the REST + WebSocket
	// server. Defaults to true when absent — the daemon has no
	// operator surface without it. Use *bool so the YAML decoder
	// can distinguish "not set" from "explicitly false".
	Enabled *bool      `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
	Auth    AuthConfig `yaml:"auth" json:"auth" cfg:"basic"`
	// OpenAPISpecPath is the on-disk path of the API spec. The
	// daemon loads it at boot and, when [OpenAPIValidate] is true,
	// installs the [middleware.OpenAPIValidator] in the REST
	// chain. Empty falls back to `assets/openapi.yaml` resolved
	// against the daemon's working directory; a missing file is
	// tolerated (the validator is not installed), so work on the spec
	// does not block the daemon.
	OpenAPISpecPath string `yaml:"openapi_spec_path" json:"openapi_spec_path" cfg:"expert"`
	// OpenAPIValidate toggles request validation against the spec.
	// Pointer-bool with three states:
	//   - nil   → unset in YAML → defaults to TRUE (validation on).
	//             The spec declares the endpoints
	//             `TestOpenAPIDeclaresMVPEndpoints` lists,
	//             so production should leave this unset.
	//   - true  → explicit on (same as nil).
	//   - false → explicit opt-out; useful during a spec migration
	//             on a fork where some endpoint is missing in the
	//             local spec copy.
	OpenAPIValidate *bool `yaml:"openapi_validate,omitempty" json:"openapi_validate,omitempty" cfg:"expert"`
	// WS holds knobs scoped to the WebSocket surface (replay buffer,
	// future heartbeat tuning).
	WS NorthRESTWS `yaml:"ws" json:"ws" cfg:"expert"`
	// RateLimit configures the per-identity REST rate limiter.
	// Defaults to disabled — operators flip after profiling.
	RateLimit NorthRESTRateLimit `yaml:"rate_limit" json:"rate_limit" cfg:"basic"`
	// CSRFEnabled mounts the double-submit cookie/header guard for
	// mutating REST endpoints. Enabled by default because the SPA is
	// served by the same daemon and every browser-facing deployment
	// needs this protection. Set to false only for pure API-token
	// deployments where no browser session cookies are issued.
	CSRFEnabled *bool `yaml:"csrf_enabled,omitempty" json:"csrf_enabled,omitempty" cfg:"basic"`
	// CSRFSecure sets the Secure flag on the CSRF cookie. Enable when
	// the daemon is behind an HTTPS/TLS terminator.
	CSRFSecure bool `yaml:"csrf_secure" json:"csrf_secure" cfg:"basic"`
	// Tracing configures span export to an external OTLP collector.
	// Disabled by default (empty OTLPEndpoint).
	Tracing TracingConfig `yaml:"tracing" json:"tracing" cfg:"expert"`
	// TLSCertFile / TLSKeyFile, when both set, switch the REST + SPA
	// listener to HTTPS. The same port serves the API and the SPA, so
	// enabling TLS here secures both. PEM-encoded. The certificate
	// CONTENT is hot-reloaded on file change (and after an upload via
	// POST /admin/tls/certificate) without a daemon restart; the PATHS
	// are not — the reloader and the TLS listener are built at boot, so
	// switching HTTPS on or off is restart-required (see restart.go).
	// A pair that does not load is replaced by a temporary self-signed
	// certificate; it never turns HTTPS off.
	// Empty (the default) keeps plain HTTP — correct behind a
	// TLS-terminating reverse proxy (see PublicURL / CSRFSecure).
	TLSCertFile string `yaml:"tls_cert_file" json:"tls_cert_file" cfg:"basic"`
	TLSKeyFile  string `yaml:"tls_key_file" json:"tls_key_file" cfg:"basic"`
}

// TLSEnabled reports whether both the certificate and key paths are set,
// i.e. the listener should serve HTTPS.
func (n NorthREST) TLSEnabled() bool {
	return n.TLSCertFile != "" && n.TLSKeyFile != ""
}

// NorthRESTWS tunes the WebSocket subsystem.
type NorthRESTWS struct {
	// ReplayCapacity is the in-memory ring-buffer ceiling for
	// subscribe-with-since replays (ADR-0022). Default 1024 events;
	// 0 is rewritten to 1024 at load, so the buffer cannot be
	// disabled. Operators with high-event-rate deployments can
	// raise this; the memory cost grows with the capacity and the size
	// of the buffered events.
	ReplayCapacity int `yaml:"replay_capacity" json:"replay_capacity" cfg:"expert"`
}

// NorthRESTRateLimit configures the per-identity REST rate limiter.
// Defaults emit no enforcement (Enabled = false) — operators opt in
// after profiling their typical client traffic. When enabled the
// middleware emits HTTP 429 problem+json with a Retry-After header
// per RFC 9110 §10.2.3 for the openapi.yaml Problem-schema-documented
// rate_limited contract.
type NorthRESTRateLimit struct {
	// Enabled toggles the middleware. Defaults to false; flip
	// explicitly once steady-state traffic is profiled.
	Enabled bool `yaml:"enabled" json:"enabled" cfg:"basic"`
	// RequestsPerSecond is the steady-state token-refill rate per
	// identity. Defaults to 10 when zero.
	RequestsPerSecond float64 `yaml:"requests_per_second" json:"requests_per_second" cfg:"expert"`
	// Burst is the token-bucket size: how many requests one identity
	// can send in a row after a pause before the refill rate gates it.
	// Defaults to 30 when zero.
	Burst int `yaml:"burst" json:"burst" cfg:"expert"`
}

// OpenAPIValidateEnabled returns the effective OpenAPI-validation
// setting after applying the nil-default convention. Daemons should
// read through this helper rather than touching the pointer directly.
func (n NorthREST) OpenAPIValidateEnabled() bool {
	return orDefault(n.OpenAPIValidate, true)
}

// ConfigUIURL returns the externally-reachable Config-UI (SPA) URL
// derived from PublicURL, or "" when no public URL is configured. The
// SPA is mounted at /app/ on the REST listener, so the mount path is
// appended to the operator-supplied origin (any trailing slash on
// PublicURL is collapsed first). The CCU add-on writes this value to a
// hint file that config.cgi links at.
func (n NorthREST) ConfigUIURL() string {
	if n.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(n.PublicURL, "/") + "/app/"
}

// IsEnabled reports whether the REST + WebSocket server should run.
// nil → true (the default), so an operator only has to set
// `enabled: false` to opt out.
func (n NorthREST) IsEnabled() bool {
	return orDefault(n.Enabled, true)
}

// NorthUI configures the server-rendered bootstrap surface.
type NorthUI struct {
	// Enabled is the master switch for the server-rendered bootstrap
	// surface (/health, /about — the no-JS diagnostic fallback;
	// login, OIDC and first-run setup live in the SPA, ADR 0045).
	// Defaults to true when absent. Use
	// *bool so the YAML decoder can distinguish "not set" from
	// "explicitly false".
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`

	// Embedded declares that Home Assistant owns this daemon's config
	// surface — the Homematic(IP) Local integration runs against THIS
	// daemon. It selects the `embedded` surface profile, which hides what
	// HA already owns. The profile is navigation only: no permission
	// depends on it.
	//
	// It is deliberately NOT derived from the Ingress signal. Being behind
	// HA Ingress answers "am I proxied by HA?", not "does HA own my config
	// surface?" — two propositions that come apart: the add-on runs in
	// deployments that never configure the integration, and the remote
	// proxy add-on forwards X-Ingress-Path without any say over the
	// profile the remote daemon serves. Only the operator knows the
	// answer, so it is declared. nil → false.
	//
	// Where that declaration APPLIES is a separate question — see
	// [NorthUI.EmbeddedScope].
	Embedded *bool `yaml:"embedded,omitempty" json:"embedded,omitempty" cfg:"basic"`

	// BoxNotices mirrors the daemon's operator warnings onto the Status
	// page of the openccu-lite box the daemon runs on, as the add-on's
	// notices (ADR 0090). Tri-state: nil defaults to whether the daemon
	// runs as the openccu-lite add-on — ON there, OFF in any other build;
	// an explicit true/false overrides. Resolved by the composition root,
	// which knows the add-on stamp. Outside the add-on there is no box to
	// post to and the switch has no effect.
	BoxNotices *bool `yaml:"box_notices,omitempty" json:"box_notices,omitempty" cfg:"basic"`

	// EmbeddedScope limits where the Embedded declaration takes effect.
	//
	// The two questions are genuinely different. Embedded says Home
	// Assistant owns the config surface; this says whether that ownership
	// should also shape the UI of someone who opened this daemon's own
	// URL directly. The reason for hiding is that Home Assistant already
	// shows the same editor and two doors confuse — an argument that
	// holds inside the HA panel and does not hold for a browser that was
	// deliberately pointed at Loom.
	//
	// [EmbeddedScopeInsideHA] (the default) applies the embedded profile
	// only to requests that arrive through Home Assistant, which the
	// Supervisor's X-Ingress-Path header marks (the remote proxy add-on
	// forwards it). [EmbeddedScopeAlways] restores the daemon-wide
	// behaviour for operators who want one reduced UI everywhere.
	//
	// Scoping on a header is sound here ONLY because hiding is navigation
	// and nothing else: a client on the directly-exposed port can send
	// the header, and all it buys them is a shorter menu. It would not be
	// sound if this gated authorization. "" → [EmbeddedScopeInsideHA].
	EmbeddedScope EmbeddedScope `yaml:"embedded_scope,omitempty" json:"embedded_scope,omitempty" cfg:"basic"`

	// Profiles carries per-profile surface overrides, keyed by profile
	// name (see [SurfaceProfiles]) and then by
	// surface id. It is SPARSE by construction: only deviations from the
	// shipped default are stored, so a view added in a later release
	// arrives with the default its own code assigns instead of being
	// invisible because it was missing from a frozen snapshot.
	//
	// Edited through the dedicated /api/v1/ui/surfaces endpoint rather
	// than the generic section editor, which cannot render a nested map.
	Profiles map[string]map[string]SurfaceState `yaml:"profiles,omitempty" json:"profiles,omitempty" cfg:"basic"`
}

// SurfaceState is the stored visibility of a single UI surface. The
// string form keeps the YAML self-describing (`nav.alarm: hidden` reads
// as what it does, `nav.alarm: false` does not).
type SurfaceState string

const (
	// SurfaceVisible shows a surface that the shipped default hides.
	SurfaceVisible SurfaceState = "visible"
	// SurfaceHidden hides a surface that the shipped default shows.
	SurfaceHidden SurfaceState = "hidden"
)

// EmbeddedScope names where the embedded declaration applies.
//
// loom:reachable:reason="carried by NorthUI.EmbeddedScope and read by ActiveProfileFor on every /ui/surfaces request; a method-less string alias the analyzer's type heuristic cannot see used"
type EmbeddedScope string

const (
	// EmbeddedScopeInsideHA applies the embedded profile only to requests
	// that arrive through Home Assistant. The default: the reason for
	// hiding is that HA shows the same editor, which is not true for a
	// browser pointed straight at this daemon.
	EmbeddedScopeInsideHA EmbeddedScope = "inside_ha"
	// EmbeddedScopeAlways applies it to every request, however the UI was
	// reached — the daemon-wide behaviour of 0.55.x and earlier.
	EmbeddedScopeAlways EmbeddedScope = "always"
)

// Surface profile names. One per host that can own part of the config
// surface: nobody, Home Assistant, or the openccu-lite box. The set is
// closed — every further profile adds a column to the shipped default
// table that has to be reviewed surface by surface against what that
// host really provides — and [SurfaceProfiles] is its single listing.
const (
	// ProfileStandalone is live when no host owns anything. It ships
	// with every surface visible.
	ProfileStandalone = "standalone"
	// ProfileEmbedded is live when Embedded is true and the request falls
	// into the embedded scope.
	ProfileEmbedded = "embedded"
	// ProfileLite is live for a request the openccu-lite box vouches for
	// with a shell session. It hides what the box's own shell provides.
	ProfileLite = "lite"
)

// SurfaceProfiles lists every profile name in the order editors render
// them. Validation, the REST payload and the registration guard all read
// this one list, so a profile cannot exist in one of them only.
func SurfaceProfiles() []string {
	return []string{ProfileStandalone, ProfileEmbedded, ProfileLite}
}

// UIOrigin names the door a Config UI request came through. It is the
// one per-request input of profile selection.
//
// loom:reachable:reason="passed by the /ui/surfaces handler into ActiveProfileFor on every request; a method-less string alias the analyzer's type heuristic cannot see used"
type UIOrigin string

const (
	// UIOriginDirect is a request to the daemon's own address.
	UIOriginDirect UIOrigin = "direct"
	// UIOriginHomeAssistant is a request proxied by Home Assistant
	// Ingress.
	UIOriginHomeAssistant UIOrigin = "home_assistant"
	// UIOriginLiteShell is a request authenticated by a session of the
	// openccu-lite box shell.
	UIOriginLiteShell UIOrigin = "lite_shell"
)

// IsEnabled reports whether the bootstrap UI should run. nil → true.
func (n NorthUI) IsEnabled() bool {
	return orDefault(n.Enabled, true)
}

// IsEmbedded reports whether Home Assistant owns this daemon's config
// surface. nil → false: a daemon that was never told so must serve
// everything.
func (n NorthUI) IsEmbedded() bool {
	return orDefault(n.Embedded, false)
}

// EmbeddedScopeOrDefault returns the effective scope. "" → inside_ha.
func (n NorthUI) EmbeddedScopeOrDefault() EmbeddedScope {
	if n.EmbeddedScope == EmbeddedScopeAlways {
		return EmbeddedScopeAlways
	}
	return EmbeddedScopeInsideHA
}

// ActiveProfile names the profile the operator's declaration selects,
// ignoring where it applies. It answers "what did the operator ask
// for?" — the right question for an audit entry, and the wrong one for
// serving a request. Use [NorthUI.ActiveProfileFor] for the latter.
func (n NorthUI) ActiveProfile() string {
	if n.IsEmbedded() {
		return ProfileEmbedded
	}
	return ProfileStandalone
}

// ActiveProfileFor names the profile to serve one request, given the
// door it came through.
//
// With the default scope an embedded daemon still serves the full UI to
// someone who opened its own URL: they chose this UI over the Home
// Assistant panel, and the duplicate-editor argument that motivates
// hiding does not apply to them.
//
// The lite profile needs no declaration. That Home Assistant proxies a
// request does not say it owns the config surface, so that ownership is
// declared; a request the box's shell session authenticates is itself
// the fact that the box owns the accounts and the login it came with.
//
// [EmbeddedScopeAlways] outranks the shell: it is the operator asking for
// one reduced UI on every door.
func (n NorthUI) ActiveProfileFor(origin UIOrigin) string {
	if n.IsEmbedded() && n.EmbeddedScopeOrDefault() == EmbeddedScopeAlways {
		return ProfileEmbedded
	}
	switch origin {
	case UIOriginLiteShell:
		return ProfileLite
	case UIOriginHomeAssistant:
		if n.IsEmbedded() {
			return ProfileEmbedded
		}
	case UIOriginDirect:
	}
	return ProfileStandalone
}

// SurfaceOverrides returns the stored overrides of one profile. The
// returned map is never nil, so callers can range over it directly.
func (n NorthUI) SurfaceOverrides(profile string) map[string]SurfaceState {
	if n.Profiles == nil {
		return map[string]SurfaceState{}
	}
	out := make(map[string]SurfaceState, len(n.Profiles[profile]))
	maps.Copy(out, n.Profiles[profile])
	return out
}

// NorthMQTT configures the MQTT bridge.
type NorthMQTT struct {
	Enabled   bool   `yaml:"enabled" json:"enabled" cfg:"basic"`
	BrokerURL string `yaml:"broker_url" json:"broker_url" cfg:"basic"` // tcp://host:1883
	ClientID  string `yaml:"client_id" json:"client_id" cfg:"basic"`
	Username  string `yaml:"username" json:"username" cfg:"basic"`
	Password  string `yaml:"password" json:"password" cfg:"secret"`
	TopicBase string `yaml:"topic_base" json:"topic_base" cfg:"basic"`
	// RawEnabled turns on the raw topic plane: the state, availability and
	// command topics under TopicBase. It carries the actual values, so the
	// HA discovery plane depends on it — see DiscoveryEnabled.
	RawEnabled bool `yaml:"raw_enabled" json:"raw_enabled" cfg:"basic"`
	// DiscoveryEnabled turns on the Home Assistant discovery plane, which
	// declares entities that reference raw-plane topics. Enabling it implies
	// RawEnabled: [Config.applyDefaults] turns the raw plane on (with a
	// warning) rather than letting the daemon publish a device tree whose
	// entities can never receive a value.
	DiscoveryEnabled bool `yaml:"discovery_enabled" json:"discovery_enabled" cfg:"basic"`

	// DiscoveryBundles publishes one retained document per device
	// (`homeassistant/device/<node_id>/config`) instead of one retained
	// config per entity. Requires DiscoveryEnabled.
	//
	// It is an operator decision and stays off by default, because turning
	// it on migrates every retained config this daemon has on the broker and
	// turning it back off migrates them again. Home Assistant keeps the
	// entities across both directions — their unique ids do not change, and
	// its registry is keyed on those rather than on the discovery topic,
	// measured against a live instance in ADR 0070's amendment of
	// 2026-09-10 — but neither direction is free, and neither should happen
	// because someone upgraded.
	DiscoveryBundles bool `yaml:"discovery_bundles" json:"discovery_bundles" cfg:"expert"`

	// DiscoveryRetractUnscoped lets the retained-config sweeps claim the
	// discovery node ids this daemon published BEFORE the node id was scoped
	// by `topic_base` (`<central>_…`, `alarm`, `security`, `daemon`) so they
	// can be retracted. Requires DiscoveryEnabled; meaningless on the default
	// topic_base, where that namespace is already this daemon's own.
	//
	// It is off by default and must stay an operator decision. A retained
	// discovery config carries no clue to which daemon wrote it — the sweep
	// sees the node id alone — so an unscoped one is indistinguishable from
	// the config a SIBLING daemon on the default topic_base is publishing
	// right now. Turning this on with such a sibling on the broker retracts
	// every one of its device, hub, alarm and security configs; Home
	// Assistant deletes those entities and the device-registry rows that lose
	// their last entity, and neither has a migration path.
	//
	// Turn it on for one boot when you are certain no default-base daemon
	// shares the broker, then turn it off again. See
	// docs/external-clients/ha-unique-id-migration.md.
	DiscoveryRetractUnscoped bool `yaml:"discovery_retract_unscoped,omitempty" json:"discovery_retract_unscoped,omitempty" cfg:"expert"`

	// BirthTopic is the topic Home Assistant announces itself on, as set in
	// its MQTT integration's options; on "online" there the daemon
	// republishes every discovery config. Empty means Home Assistant's
	// default, `homeassistant/status` ([DefaultMQTTBirthTopic]), which it
	// keeps whatever its discovery prefix is. A topic name, so no `+` or
	// `#`, no leading or trailing whitespace and nothing inside TopicBase;
	// [Config.Validate] refuses each.
	BirthTopic string `yaml:"birth_topic,omitempty" json:"birth_topic,omitempty" cfg:"expert"`

	// ProtocolVersion selects the MQTT wire dialect: "5" (default when
	// empty) or "3.1.1" for brokers without MQTT 5.0 support. There is
	// no silent downgrade — a v5 connect against a v3-only broker
	// surfaces a named error, and this knob is the fix.
	ProtocolVersion string `yaml:"protocol_version,omitempty" json:"protocol_version,omitempty" cfg:"expert"`

	// TLSCAFile names a PEM CA bundle the broker certificate is verified
	// against instead of the system roots — for a broker whose certificate
	// a private CA issued. TLS itself is selected by the broker_url scheme
	// (tls, ssl, mqtts), so this requires one; an absolute path is required
	// for the reason api_token_file needs one. [Config.Validate] loads the
	// bundle, so a missing or unusable file is refused at boot and on a
	// Config-UI save with an error naming it rather than surfacing as a
	// reconnect loop. The file is read when the connection is built, so a
	// replaced bundle takes effect on the next restart or MQTT reload.
	TLSCAFile string `yaml:"tls_ca_file,omitempty" json:"tls_ca_file,omitempty" cfg:"expert"`
	// TLSInsecureSkipVerify disables the verification of the broker
	// certificate. Dangerous — anyone on the path can impersonate the broker
	// and read the credentials — so it is never a default, is logged as a
	// warning whenever a connection is built, requires a TLS broker_url and
	// cannot be combined with tls_ca_file.
	TLSInsecureSkipVerify bool `yaml:"tls_insecure_skip_verify,omitempty" json:"tls_insecure_skip_verify,omitempty" cfg:"expert"`

	// SubDevicesEnabled puts each channel group of a multi-channel-group
	// device, and a device's schedule, on a Home Assistant child device of
	// the device: the entity's MQTT discovery keeps the device's own block
	// and adds `device.child_device` with the identifier
	// `openccu-loom_<addr>-<group_no>` or `openccu-loom_<addr>_schedule`.
	// Needs Home Assistant 2026.11.0 or later — an earlier core refuses a
	// device block with that key and drops the entity. Off, a channel group
	// stays on the device and the schedule is a device of its own linked
	// with `via_device`.
	SubDevicesEnabled bool `yaml:"sub_devices_enabled" json:"sub_devices_enabled" cfg:"basic"`

	// LastSeenInterval is the shortest gap between two publishes of one
	// device's "last seen" item (`<addr>/last_seen` and its disabled-by-
	// default Home Assistant sensor). The time moves on every report of
	// the device, so the interval bounds the broker writes a chatty device
	// causes; the last report inside an interval is published when it
	// ends. REST and MCP carry the exact time regardless. Zero or unset
	// falls back to 60 s.
	LastSeenInterval time.Duration `yaml:"last_seen_interval,omitempty" json:"last_seen_interval,omitempty" cfg:"expert"`

	// RetainCleanupWindowMs is the broker snapshot window (in milliseconds)
	// used by RunRetainCleanupOnce and RunDiscoveryOrphanCleanupOnce.
	// The daemon subscribes to the legacy/discovery topic prefix and waits
	// this long for the broker to deliver all retained messages before
	// processing the eviction list.
	//
	// Valid range: 500–30000 ms. Zero falls back to the default (2000 ms).
	// Raising the value helps on high-latency brokers or large retained-message
	// stores; lowering it shortens boot time at the risk of missing some
	// retained messages.  [default: 2000]
	RetainCleanupWindowMs int `yaml:"retain_cleanup_window_ms" json:"retain_cleanup_window_ms,omitempty" cfg:"expert"`

	// Maintenance configures the mqtt-smarthome 2.0 maintenance topics
	// (`<topic_base>/maintenance/…`, ADR 0083): log level and restart
	// commands and the periodic process statistics.
	Maintenance NorthMQTTMaintenance `yaml:"maintenance" json:"maintenance" cfg:"expert"`
}

// NorthMQTTMaintenance configures the mqtt-smarthome 2.0 §7 maintenance
// topics under `<topic_base>/maintenance/`:
//
//   - `set/loglevel` (error / warn / info / debug) sets the root level of
//     the log-level registry, not persisted;
//   - `set/restart` shuts the daemon down gracefully for its supervisor to
//     restart it — refused when no supervisor is detected;
//   - `stats` is a retained process-statistics document.
//
// On by default, as the convention recommends. Anyone allowed to publish on
// the broker can use these topics; the broker's ACLs are the only gate.
type NorthMQTTMaintenance struct {
	// Enabled switches the maintenance topics on. Nil means true.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"expert"`
	// StatsIntervalSeconds is the period of the `stats` document in
	// seconds. Nil means 60; 0 switches the document off.
	StatsIntervalSeconds *int `yaml:"stats_interval_seconds,omitempty" json:"stats_interval_seconds,omitempty" cfg:"expert"`
}

// DefaultMaintenanceStatsIntervalSeconds is the stats period when
// [NorthMQTTMaintenance.StatsIntervalSeconds] is unset.
const DefaultMaintenanceStatsIntervalSeconds = 60

// IsEnabled reports the effective maintenance switch: on unless set false.
func (m NorthMQTTMaintenance) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
}

// EffectiveStatsIntervalSeconds returns the stats period in seconds: the
// default when unset, 0 (off) when set to zero or below.
func (m NorthMQTTMaintenance) EffectiveStatsIntervalSeconds() int {
	if m.StatsIntervalSeconds == nil {
		return DefaultMaintenanceStatsIntervalSeconds
	}
	return max(*m.StatsIntervalSeconds, 0)
}

// EffectiveRetainCleanupWindow returns the broker snapshot window for retain
// cleanup as a [time.Duration], applying the default (2 s) when the field is
// zero and clamping the value to the [500 ms, 30 s] range so mis-configured
// values never produce absurdly short or indefinitely long boot stalls.
func (m NorthMQTT) EffectiveRetainCleanupWindow() time.Duration {
	const (
		defaultMs = 2000
		minMs     = 500
		maxMs     = 30000
	)
	ms := m.RetainCleanupWindowMs
	if ms <= 0 {
		ms = defaultMs
	}
	if ms < minMs {
		ms = minMs
	}
	if ms > maxMs {
		ms = maxMs
	}
	return time.Duration(ms) * time.Millisecond
}

// AuthConfig collects auth-related switches.
//
// BasicEnabled / BearerEnabled are tri-state policy gates for the two
// header-based schemes: nil defaults to enabled, an explicit false
// rejects the scheme even when credentials are configured. A scheme is
// therefore active iff its gate is on AND matching credentials exist.
// Session-cookie resolution has no gate — it is the SPA's core login
// mechanism and always installed.
type AuthConfig struct {
	BasicEnabled  *bool             `yaml:"basic_enabled,omitempty" json:"basic_enabled,omitempty" cfg:"basic"`
	BearerEnabled *bool             `yaml:"bearer_enabled,omitempty" json:"bearer_enabled,omitempty" cfg:"basic"`
	Users         map[string]string `yaml:"users" json:"users" cfg:"secret"`   // username → bcrypt hash or plaintext; seeding hashes plaintext
	Tokens        map[string]string `yaml:"tokens" json:"tokens" cfg:"secret"` // token → role
	OIDC          OIDCConfig        `yaml:"oidc" json:"oidc" cfg:"basic"`
	CCU           CCUAuthConfig     `yaml:"ccu" json:"ccu" cfg:"basic"`
	// Pairing gates the client token pairing (ADR 0076): an external
	// client on the local network asks for a token, both sides derive a
	// six-digit code, and an administrator approves by typing it in the
	// tokens panel. Enabled by default because nothing becomes a
	// credential without that typed approval; switch it off to remove
	// the unauthenticated surface entirely.
	Pairing   PairingAuthConfig `yaml:"pairing" json:"pairing" cfg:"basic"`
	HAIngress HAIngressConfig   `yaml:"ha_ingress" json:"ha_ingress" cfg:"basic"`
	// OcculiteSSO accepts the openccu-lite box-shell session as a daemon
	// identity over the lite ingress (ADR 0079).
	OcculiteSSO OcculiteSSOConfig `yaml:"occulite_sso" json:"occulite_sso" cfg:"basic"`
	// SessionIdleTimeout evicts a login session that has not been used
	// within the window, even while its absolute lifetime is still
	// running — it caps how long a stolen but unused session cookie stays
	// usable. Zero (the default) disables the idle check, leaving only the
	// absolute session lifetime in charge.
	SessionIdleTimeout time.Duration `yaml:"session_idle_timeout,omitempty" json:"session_idle_timeout,omitempty" cfg:"expert"`
	// TrustedProxies lists the reverse proxies, as IP addresses or CIDR
	// networks, whose X-Forwarded-For header names the client a login attempt
	// is counted for. Empty (the default) counts for the direct peer, which
	// behind a proxy is one budget for everybody. Only the login limits read
	// it: Home Assistant's ingress, the pairing's local-network check and the
	// callback listeners keep to the direct peer. A listed network must hold
	// proxies only: a client in it could name the address it is counted for.
	// No omitempty, so that a cleared list replaces one from the file.
	TrustedProxies []string `yaml:"trusted_proxies" json:"trusted_proxies" cfg:"expert"`
}

// ParseTrustedProxies reads the entries of `north.rest.auth.trusted_proxies`.
// A network that holds every address is refused: with it anybody could name
// the address an attempt is counted for.
func ParseTrustedProxies(entries []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(entries))
	for i, entry := range entries {
		entry = strings.TrimSpace(entry)
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, addrErr := netip.ParseAddr(entry)
			if addrErr != nil || addr.Zone() != "" {
				return nil, fmt.Errorf("config: north.rest.auth.trusted_proxies[%d]: %q is neither an IP address nor a network in CIDR form", i, entry)
			}
			addr = addr.Unmap()
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Bits() == 0 || prefix.Addr().Is4In6() {
			return nil, fmt.Errorf("config: north.rest.auth.trusted_proxies[%d]: %q: name the proxy's address or its network", i, entry)
		}
		out = append(out, prefix.Masked())
	}
	return out, nil
}

// PairingAuthConfig gates the client token pairing surface.
type PairingAuthConfig struct {
	// Enabled toggles the three unauthenticated pairing routes. Defaults
	// to true; the admin card and its routes stay regardless (they just
	// have nothing to show when this is off).
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
}

// IsEnabled resolves the pairing gate, defaulting to enabled.
func (p PairingAuthConfig) IsEnabled() bool {
	return orDefault(p.Enabled, true)
}

// BasicAuthEnabled resolves the tri-state Basic gate: nil defaults to
// enabled so existing configs keep working unchanged.
func (a AuthConfig) BasicAuthEnabled() bool {
	return orDefault(a.BasicEnabled, true)
}

// BearerAuthEnabled resolves the tri-state Bearer gate: nil defaults
// to enabled so existing configs keep working unchanged.
func (a AuthConfig) BearerAuthEnabled() bool {
	return orDefault(a.BearerEnabled, true)
}

// HAIngressConfig opts into trusting Home Assistant Ingress: when the daemon
// runs as the supervised HA add-on behind Ingress, a request proxied by the
// Supervisor is treated as an authenticated admin without a local login (see
// ADR 0044). It is a deliberate auth bypass, so it is OFF by default and
// guarded by several independent conditions resolved by the composition root:
//   - the daemon must run as the Home Assistant add-on (its resolved deployment),
//   - the request's real TCP peer (RemoteAddr, never X-Forwarded-For) must fall
//     inside TrustedProxyCIDR (the Supervisor's Docker subnet), and
//   - the request must carry the Supervisor's X-Ingress-Path header.
//
// It maps to a single admin identity only — HA does not pass the user's name
// or role to the add-on, so the safety contract is that the add-on's
// config.yaml keeps `panel_admin: true` (only HA admins reach Ingress). A
// genuine Bearer token or session always wins over the passthrough, so a
// scoped token is never silently elevated.
type HAIngressConfig struct {
	// Enabled is tri-state: nil defaults to the deployment — ON in the
	// HA add-on (where Ingress is admin-only via panel_admin: true), OFF in a
	// plain build / Docker image. An explicit true/false overrides. Resolved by
	// the composition root (it depends on the resolved deployment, which
	// config does not know). Even when ON the passthrough only ever fires for
	// a genuine Supervisor-proxied request (see the gates above).
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
	// TrustedProxyCIDR is the network the Ingress request must originate from
	// (the request's real RemoteAddr). Empty uses the HA Supervisor default
	// (172.30.32.2/32), which the composition root applies as
	// defaultSupervisorCIDR, declared in its ingress auth wiring and used by
	// the node host check as well; a change to the value here has to be made
	// there too.
	// Only the loopback / this CIDR are ever trusted.
	TrustedProxyCIDR string `yaml:"trusted_proxy_cidr" json:"trusted_proxy_cidr" cfg:"expert"`
	// Role is the Loom role granted to a trusted Ingress request: "admin"
	// (default), "operator" or "viewer".
	Role string `yaml:"role" json:"role" cfg:"expert"`
}

// OcculiteSSOConfig opts into box-shell single sign-on: the openccu-lite gate
// hands every request it passes to the add-on the operator's box session id
// in the X-Occulite-Session header, and the daemon accepts it as an identity
// once the onboarded local box confirms the session. The header alone
// authenticates nothing — the daemon's own port is reachable without the
// gate, so every value is verified against the box before use, and the
// box account's level decides the role ("administer" is admin, "operate"
// and "configure" are operator, "read" is viewer); any other outcome
// leaves the request to the normal login. The same switch covers a
// box API token the gate accepted as `Authorization: Bearer` (ADR 0080): the
// gate then hands the token on in the same header, and the daemon accepts it
// after the box confirms it holds the add-on's own scope (operator) or Full
// access (admin). A genuine Bearer token, session or Basic credential always
// wins over the SSO identity.
type OcculiteSSOConfig struct {
	// Enabled is tri-state: nil defaults to whether the daemon runs as the
	// openccu-lite add-on — ON there (where the gate exists), OFF in any other
	// build. An explicit true/false overrides. Resolved by the composition
	// root (it depends on the add-on stamp, which config must not import).
	// Even when ON the resolver is inert without an onboarded local box to
	// verify against.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
}

// CCUAuthConfig delegates login to a CCU's own user database (see
// ADR 0043). When enabled, the login chain validates credentials against
// the named central via Session.login and maps the CCU UserLevel to a
// Loom role. Carries no secret: the credentials come from the login
// form, not the config.
type CCUAuthConfig struct {
	// Enabled is tri-state: nil (unset) defaults to the deployment
	// — true in the add-on on a CCU or a lite box, false otherwise — so the add-on
	// ships with CCU login on and a plain build keeps it off. An
	// explicit true/false overrides. Resolved by the composition root
	// (it depends on the resolved deployment, which config does not know).
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty" cfg:"basic"`
	// Primary is tri-state: nil defaults to true (when CCU auth is on,
	// the CCU is the primary source; local users are the break-glass
	// fallback). false flips to local-first / CCU-last. Break-glass-safe
	// either way — the CCU store maps every failure (wrong credentials
	// or outage) to "unauthenticated", so a local admin always falls
	// through to the local store. See ADR 0043.
	Primary *bool `yaml:"primary,omitempty" json:"primary,omitempty" cfg:"basic"`
	// Central names the CentralConfig whose user database authenticates
	// logins. Empty selects the first configured central.
	Central string `yaml:"central" json:"central" cfg:"basic"`
	// MinUserLevel rejects users below this CCU UserLevel (0 = UPL_NONE
	// is always denied). Default 1 (guest) admits any real user.
	MinUserLevel int `yaml:"min_user_level" json:"min_user_level" cfg:"expert"`
	// RoleMapping overrides the default UserLevel → Loom-role mapping.
	// Keys are the CCU UserLevel as a string ("8","2","1"); values are
	// "admin" / "operator" / "viewer". Empty uses the ADR 0043 defaults.
	RoleMapping map[string]string `yaml:"role_mapping" json:"role_mapping" cfg:"expert"`
}

// OIDCConfig describes one OpenID Connect provider. Empty Issuer
// disables the flow.
type OIDCConfig struct {
	Enabled      bool   `yaml:"enabled" json:"enabled" cfg:"basic"`
	Issuer       string `yaml:"issuer" json:"issuer" cfg:"basic"`
	ClientID     string `yaml:"client_id" json:"client_id" cfg:"basic"`
	ClientSecret string `yaml:"client_secret" json:"client_secret" cfg:"secret"`
	RedirectURL  string `yaml:"redirect_url" json:"redirect_url" cfg:"basic"`
	RoleClaim    string `yaml:"role_claim" json:"role_claim" cfg:"expert"`
	// RoleMapping gives values of the claim a role ("admin", "operator",
	// "viewer"), beside those three names themselves.
	RoleMapping map[string]string `yaml:"role_mapping" json:"role_mapping" cfg:"expert"`
	// AllowWithoutRole signs somebody the provider vouches for in as a viewer
	// when their claim gives no role. Off, they are refused.
	AllowWithoutRole bool `yaml:"allow_without_role" json:"allow_without_role" cfg:"expert"`
}

// CentralConfig describes one configured CCU.
//
// Port is the legacy single-port override applied to every configured
// interface when Ports does not name it explicitly. Ports takes
// precedence and lets operators pin a different endpoint per
// interface (keys match [hmenum.Interface] string values, e.g.
// "HmIP-RF", "BidCos-RF", "VirtualDevices").
//
// TLSInsecureSkipVerify disables certificate verification on the
// XML-RPC client. Set only against self-signed CCUs in trusted
// networks — it short-circuits hostname + chain validation.
type CentralConfig struct {
	Name string `yaml:"name" json:"name" cfg:"basic"`
	// SystemType is the kind of system behind the central: "ccu" (a CCU
	// with ReGaHss and the WebUI JSON-RPC — also what the empty value
	// means, so every configuration written before the key existed keeps
	// its meaning), "openccu-lite" (reached only through the occulited
	// HTTP API), or "auto" (detected at bring-up). It selects where
	// readiness, events, names and system management come from.
	SystemType hmenum.SystemType `yaml:"system_type,omitempty" json:"system_type,omitempty" cfg:"basic"`
	Host       string            `yaml:"host" json:"host" cfg:"basic"`
	Port       int               `yaml:"port" json:"port" cfg:"expert"`
	Ports      map[string]int    `yaml:"ports" json:"ports" cfg:"expert"`
	// JSONRPCPort overrides the HTTP(S) port of the system's web server:
	// the JSON-RPC and related top-level endpoints on a CCU
	// (/api/homematic.cgi, /config/cp_security.cgi), the occulited API on
	// openccu-lite. Zero (the default) falls back to 80 (plain) / 443
	// (TLS). Useful behind a non-standard reverse proxy or against an
	// in-process simulator bound to an OS-assigned port.
	JSONRPCPort           int             `yaml:"json_rpc_port" json:"json_rpc_port" cfg:"expert"`
	Username              string          `yaml:"username" json:"username" cfg:"basic"`
	Password              string          `yaml:"password" json:"password" cfg:"secret"`
	Interfaces            []InterfaceSpec `yaml:"interfaces" json:"interfaces" cfg:"basic"`
	TLS                   bool            `yaml:"tls" json:"tls" cfg:"basic"`
	TLSInsecureSkipVerify bool            `yaml:"tls_insecure_skip_verify" json:"tls_insecure_skip_verify" cfg:"expert"`

	// APIToken is the occulited API token an openccu-lite central
	// authenticates with (`olt_` followed by 32 lower-case hex digits).
	// Required for openccu-lite, meaningless (and rejected) for a CCU.
	APIToken string `yaml:"api_token,omitempty" json:"api_token,omitempty" cfg:"secret"`
	// APITokenFile names a file holding the API token instead of storing
	// it: the token is read per request, so a rotated file — occulited
	// mints an add-on's token anew at every start, and a container may
	// remount a secret — takes effect without a restart. Mutually
	// exclusive with api_token; the file's content is the token plus an
	// optional trailing newline.
	APITokenFile string `yaml:"api_token_file,omitempty" json:"api_token_file,omitempty" cfg:"expert"`
	// TLSFingerprint pins an openccu-lite system's TLS certificate: the
	// lower-case hex SHA-256 of the certificate's DER encoding. When set,
	// the handshake succeeds exactly when the served leaf certificate has
	// this fingerprint, whoever issued it — the usual situation for a box
	// with a self-signed certificate on the LAN. Requires tls.
	TLSFingerprint string `yaml:"tls_fingerprint,omitempty" json:"tls_fingerprint,omitempty" cfg:"expert"`
	// KeySerial is the central's key anchor (ADR 0096): the serial every
	// hub, internal and virtual-remote key is built from. Empty means the
	// first serial the central resolves is pinned as its anchor; after that
	// the anchor stays when the central moves to new hardware, so every key
	// a client holds stays valid. Set it to the old system's serial when a
	// central is re-created for a replaced system; clear it to pin the live
	// serial again on the next connect. Only the last ten characters count.
	KeySerial string `yaml:"key_serial,omitempty" json:"key_serial,omitempty" cfg:"expert"`

	// PrimaryInterface pins the CCU's primary interface for the
	// per-central health-aggregation rule (see internal/health). Empty
	// (the default) keeps the `HmIP-RF` substring heuristic that
	// works for the overwhelming majority of installations. Set this
	// when the operator runs BidCos-RF as the primary surface and
	// HmIP-RF is either absent or marginal.
	PrimaryInterface string `yaml:"primary_interface" json:"primary_interface" cfg:"expert"`

	// Visibility holds per-central visibility overrides — currently
	// just the un_ignore list that promotes otherwise-hidden parameters
	// to first-class data points. The list seeded here is a bootstrap
	// default; runtime changes via the REST surface persist in SQLite
	// and take precedence after the next daemon start.
	Visibility VisibilityConfig `yaml:"visibility" json:"visibility" cfg:"expert"`

	// CheckConnectionInterval tunes the keep-alive of this central's
	// connection. A CCU central's connection pings every 15 s; a shorter
	// positive value pings more often, and zero or a negative value leaves
	// that keep-alive as it is. An openccu-lite central is supervised by
	// its event stream and does not read the value. A short value is
	// useful in test environments where degraded-state detection must be
	// fast.
	CheckConnectionInterval time.Duration `yaml:"check_connection_interval" json:"check_connection_interval,omitempty" cfg:"expert"`

	// Behavior holds per-central custom-data-point rendering toggles
	// (light last-brightness, cover group-channel state).
	Behavior CentralBehavior `yaml:"behavior" json:"behavior" cfg:"expert"`
}

// CentralBehavior groups per-central custom-data-point rendering
// toggles. Each is a *bool so the YAML/DB decoder can distinguish
// "not set" (→ default) from an explicit value; both default to true.
type CentralBehavior struct {
	// LightLastBrightness controls a plain light turn-on. When true
	// (default) the light restores the last non-zero brightness the
	// CCU reported; when false it turns on at full (100%). Reference
	// stack key: enable_light_last_brightness.
	LightLastBrightness *bool `yaml:"light_last_brightness,omitempty" json:"light_last_brightness,omitempty" cfg:"expert"`

	// UseGroupChannelForCoverState controls cover position reporting.
	// When true (default) a cover that exposes a group-channel LEVEL
	// reports its position from the group channel; when false it
	// reports from its own channel. Reference stack key:
	// use_group_channel_for_cover_state.
	UseGroupChannelForCoverState *bool `yaml:"use_group_channel_for_cover_state,omitempty" json:"use_group_channel_for_cover_state,omitempty" cfg:"expert"`

	// EnableSysvarScan / EnableProgramScan gate the per-central hub
	// scan: when false the daemon never fetches system variables /
	// programs from the CCU, so no hub entities of that kind spawn.
	// Both default to true. Reference stack keys: enable_sysvar_scan,
	// enable_program_scan.
	EnableSysvarScan  *bool `yaml:"enable_sysvar_scan,omitempty" json:"enable_sysvar_scan,omitempty" cfg:"expert"`
	EnableProgramScan *bool `yaml:"enable_program_scan,omitempty" json:"enable_program_scan,omitempty" cfg:"expert"`

	// SysvarValueChange (default false) lets the CCU push system variable
	// values through its ValueChange long polling as they change, between
	// the periodic refreshes, which keep running. The methods arrived with
	// OpenCCU-Base 29a8db15 (tag 3.89.15 onwards); a CCU without them stays on
	// the periodic refresh. ADR 0095.
	SysvarValueChange *bool `yaml:"sysvar_value_change,omitempty" json:"sysvar_value_change,omitempty" cfg:"expert"`

	// IncludeInternalSysvars (default true) / IncludeInternalPrograms
	// (default false) control whether CCU-internal system variables /
	// programs surface as hub entities. Reference stack keys:
	// include_internal_sysvars, include_internal_programs.
	IncludeInternalSysvars  *bool `yaml:"include_internal_sysvars,omitempty" json:"include_internal_sysvars,omitempty" cfg:"expert"`
	IncludeInternalPrograms *bool `yaml:"include_internal_programs,omitempty" json:"include_internal_programs,omitempty" cfg:"expert"`

	// SysvarMarkers / ProgramMarkers restrict the hub scan to entities
	// whose CCU description carries one of the listed marker tokens
	// (prefix match). The tokens are the closed [hmenum.DescriptionMarker]
	// set (HAHM, HX, INTERNAL, MQTT). Empty (default) includes
	// everything that passes the internal filter. Reference stack keys:
	// sysvar_markers, program_markers.
	SysvarMarkers  []hmenum.DescriptionMarker `yaml:"sysvar_markers,omitempty" json:"sysvar_markers,omitempty" cfg:"expert"`
	ProgramMarkers []hmenum.DescriptionMarker `yaml:"program_markers,omitempty" json:"program_markers,omitempty" cfg:"expert"`

	// SysvarScanInterval overrides the periodic sysvar-refresh cadence
	// for this central. Zero uses the compiled-in default. Values below
	// [MinHubScanInterval] are rejected by [Config.Validate]. Reference
	// stack key: sysvar_scan_interval.
	SysvarScanInterval time.Duration `yaml:"sysvar_scan_interval,omitempty" json:"sysvar_scan_interval,omitempty" cfg:"expert"`

	// EnableDeviceFirmwareCheck (default true) gates the per-device
	// firmware-update entity surface. Reference stack key:
	// enable_device_firmware_check (which defaults false there; see
	// notes/parity/by_design.md for the divergence rationale).
	EnableDeviceFirmwareCheck *bool `yaml:"enable_device_firmware_check,omitempty" json:"enable_device_firmware_check,omitempty" cfg:"expert"`

	// DelayNewDeviceCreation (default true) holds a newly-paired device
	// back in two phases. First it waits to be accepted: the announced
	// descriptions are parked, the device is listed on the inbox surface
	// (REST GET /inbox, WS inbox.list, the SPA inbox view) flagged
	// pending_creation, and only the accept (POST /devices/{addr}/accept)
	// materialises it. The accept carries the device's first-time
	// configuration — name, rooms, functions — so the operator names it
	// at the moment it becomes usable rather than hunting it down
	// afterwards. Then it waits to be released: it is built and
	// configurable on the daemon's own surfaces but withheld from MQTT,
	// Matter and the outbound webhook until POST /devices/{addr}/release,
	// because an ecosystem keeps the identity it saw first. Reference
	// stack key: delay_new_device_creation (default off there; see
	// notes/parity/by_design.md).
	//
	// Default on, because onboarding is the daemon's own construct on
	// every system type (docs/adr/0082-device-onboarding.md): an
	// openccu-lite box has no CCU inbox, and with the hold off a new
	// device reaches every bridge under its factory name. Devices the
	// daemon already knows are never held — the bring-up builds the
	// inventory before it announces itself for events, and the
	// re-announcement of a known device is skipped — so neither an
	// upgrade nor a first start parks an existing fleet.
	//
	// The hold is durable: the decision is persisted per central and the
	// boot pull honours it, so a held-back device stays out of the model
	// across restarts. Until 0.65.4 the queue lived only in memory and
	// the pull ignored it, which made this a notice rather than a gate —
	// an unaccepted device was materialised by the next restart and its
	// inbox entry disappeared with the process.
	//
	// Switching it off returns to immediate creation: a new device is
	// built and published as soon as it is announced. It releases the
	// queue rather than leaving it: the setting means "ask me about new
	// devices", so switching it off means "stop asking" instead of
	// stranding devices in a state whose only explanation is a setting
	// that is no longer on.
	DelayNewDeviceCreation *bool `yaml:"delay_new_device_creation,omitempty" json:"delay_new_device_creation,omitempty" cfg:"basic"`
}

// LightLastBrightnessEnabled reports the resolved toggle, defaulting
// to true when unset.
func (b CentralBehavior) LightLastBrightnessEnabled() bool {
	return orDefault(b.LightLastBrightness, true)
}

// UseGroupChannelForCoverStateEnabled reports the resolved toggle,
// defaulting to true when unset.
func (b CentralBehavior) UseGroupChannelForCoverStateEnabled() bool {
	return orDefault(b.UseGroupChannelForCoverState, true)
}

// SysvarValueChangeEnabled reports the resolved toggle (default false).
func (b CentralBehavior) SysvarValueChangeEnabled() bool {
	return orDefault(b.SysvarValueChange, false)
}

// EnableSysvarScanEnabled reports the resolved toggle (default true).
func (b CentralBehavior) EnableSysvarScanEnabled() bool {
	return orDefault(b.EnableSysvarScan, true)
}

// EnableProgramScanEnabled reports the resolved toggle (default true).
func (b CentralBehavior) EnableProgramScanEnabled() bool {
	return orDefault(b.EnableProgramScan, true)
}

// IncludeInternalSysvarsEnabled reports the resolved toggle (default true).
func (b CentralBehavior) IncludeInternalSysvarsEnabled() bool {
	return orDefault(b.IncludeInternalSysvars, true)
}

// IncludeInternalProgramsEnabled reports the resolved toggle (default false).
func (b CentralBehavior) IncludeInternalProgramsEnabled() bool {
	return orDefault(b.IncludeInternalPrograms, false)
}

// EnableDeviceFirmwareCheckEnabled reports the resolved toggle. Default
// true: openccu-loom surfaces per-device firmware-update entities out
// of the box (a deliberate divergence from the reference stack's
// false default — see notes/parity/by_design.md).
func (b CentralBehavior) EnableDeviceFirmwareCheckEnabled() bool {
	return orDefault(b.EnableDeviceFirmwareCheck, true)
}

// DelayNewDeviceCreationEnabled reports the resolved toggle (default true:
// a newly-paired device waits for acceptance and release).
func (b CentralBehavior) DelayNewDeviceCreationEnabled() bool {
	return orDefault(b.DelayNewDeviceCreation, true)
}

// VisibilityConfig configures per-central visibility overrides. Empty
// fields mean "no bootstrap override — use whatever is persisted in
// SQLite, or the built-in defaults when SQLite is empty".
type VisibilityConfig struct {
	// UnIgnore lists patterns that promote parameters out of the
	// default-hidden set into the visible data-point surface, in the
	// two forms the parser accepts (see
	// [visibility.ParseUnIgnoreLine]): a bare `PARAMETER`, matching
	// every VALUES paramset on any model and channel, or the fully
	// qualified `PARAMETER:PARAMSET@MODEL:CHANNEL`, where MODEL may be
	// `all` and CHANNEL may be `all` or empty for any channel. A colon
	// without an `@` is rejected.
	//
	// The list is written per central and takes effect across the
	// whole fleet: the daemon unions every central's patterns into
	// one shared visibility decider, and a pattern matches on model,
	// channel and parameter — none of which identify a CCU. So a
	// pattern added here for one central also unhides the matching
	// parameter on every other central that has such a device.
	UnIgnore []string `yaml:"un_ignore" json:"un_ignore" cfg:"expert"`
}

// ErrNoConfig is returned when [Load] is called with an empty path.
var ErrNoConfig = errors.New("config: no path provided")

// Load parses path as YAML into a Config. Missing fields fall back
// to zero values; [Parse] applies the defaults and validates the result.
func Load(path string) (*Config, error) {
	if path == "" {
		return nil, ErrNoConfig
	}
	buf, err := os.ReadFile(path) //nolint:gosec // path comes from operator-supplied CLI arg
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	return Parse(buf)
}

// Parse ingests raw YAML bytes.
func Parse(buf []byte) (*Config, error) {
	cfg := &Config{}
	if err := yaml.Unmarshal(buf, cfg); err != nil {
		return nil, fmt.Errorf("config: parse: %w", withoutValues(err))
	}
	if err := rejectRemovedKeys(buf); err != nil {
		return nil, err
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ErrRemovedKey is returned by [Parse] for a config file that still sets a
// block the daemon no longer reads.
var ErrRemovedKey = errors.New("config: removed key")

// rejectRemovedKeys refuses a file that sets persistence.history.
//
// The YAML decoder ignores keys the struct does not have, so without this
// check a file written for a daemon that stored measurements would load
// cleanly and forward nothing: the operator's export target would be dropped
// without a word. A daemon that does not start names the problem; one that
// starts with the feature silently off does not.
func rejectRemovedKeys(buf []byte) error {
	var probe struct {
		Persistence struct {
			History yaml.Node `yaml:"history"`
		} `yaml:"persistence"`
	}
	if err := yaml.Unmarshal(buf, &probe); err != nil {
		// The typed decode above accepted the document; a probe that
		// cannot read it has nothing to report.
		return nil //nolint:nilerr // the probe is advisory: only a present key is an error
	}
	if probe.Persistence.History.Kind == 0 {
		return nil
	}
	return fmt.Errorf("%w: persistence.history is no longer read, because the daemon stores no measurements; "+
		"move enabled, the export target (kind, endpoint, org, bucket, token_env), flush_interval, include, "+
		"exclude and disabled_centrals to north.measurements and delete the block", ErrRemovedKey)
}

// Default returns a Config populated with the compiled-in defaults.
func Default() *Config {
	cfg := &Config{}
	cfg.applyDefaults()
	return cfg
}

// Clone returns an independent deep copy of c, so a caller can layer changes
// onto a snapshot without mutating the config the running daemon holds.
// Callers that re-assemble the effective config (the reload path overlays the
// DB-tier sections onto the YAML base) need this because the overlay mutates
// its target in place. A nil argument yields [Default] rather than nil,
// keeping the result safe to dereference.
//
// The copy goes through a JSON round-trip, which cannot express non-finite
// floats. Substituting [Default] when that fails would be silent data loss of
// the worst kind — the caller writes the result back over the running config
// (`*cfg = *staged`), so one unrepresentable leaf would replace the operator's
// centrals, data directory and listen addresses with built-in defaults while
// every layer reports success. The fallback is therefore the config's own
// on-disk encoding, which represents everything the operator can write.
func Clone(c *Config) *Config {
	if c == nil {
		return Default()
	}
	if raw, err := json.Marshal(c); err == nil {
		out := &Config{}
		if err := json.Unmarshal(raw, out); err == nil {
			return out
		}
	}
	raw, err := yaml.Marshal(c)
	if err != nil {
		return Default()
	}
	out := &Config{}
	if err := yaml.Unmarshal(raw, out); err != nil {
		return Default()
	}
	return out
}

func (c *Config) applyDefaults() {
	if c.Locale == "" {
		c.Locale = "en"
	}
	if c.DataDir == "" {
		c.DataDir = defaultDataDir
	}
	c.Logging.applyDefaults()
	if c.Callback.Host == "" {
		c.Callback.Host = "0.0.0.0"
	}
	if c.Callback.Port == 0 {
		c.Callback.Port = hmenum.DefaultXMLRPCCallbackPort
	}
	if c.Callback.BinPort == 0 {
		c.Callback.BinPort = hmenum.DefaultBINRPCCallbackPort
	}
	if c.Callback.MaxConnections == 0 {
		c.Callback.MaxConnections = 64
	}
	if c.Callback.RestrictSourceIPs == nil {
		c.Callback.RestrictSourceIPs = new(true)
	}
	if c.North.REST.Listen == "" {
		c.North.REST.Listen = defaultRESTListen
	}
	// Canonicalise the MQTT topic base. The topic builder trims leading and
	// trailing slashes for every topic it declares, while the consumers that
	// concatenate the raw base do not — the retained-cleanup matchers among
	// them, which test `strings.HasPrefix(topic, topicBase+"/")`. A base the
	// operator wrote as "loom/" then publishes state on `loom/<central>/…`
	// while the matcher looks for `loom//<central>/…`, so the orphan sweep
	// collects nothing and retained topics from a previous build keep feeding
	// stale values forever. Trim before the empty-check so a base of nothing
	// but slashes falls back to the default instead of failing validation.
	// (The last will is no longer such a consumer — it goes through the
	// trimming builder — so this normalisation is what keeps the remaining
	// raw concatenations honest, not what the will depends on.)
	c.North.MQTT.TopicBase = strings.Trim(c.North.MQTT.TopicBase, "/")
	if c.North.MQTT.TopicBase == "" {
		c.North.MQTT.TopicBase = "openccu-loom"
	}
	// The two MQTT planes are not independent: every entity the discovery
	// plane declares points at state, availability and command topics that
	// only the raw plane publishes. Discovery on with the raw plane off is
	// therefore not a narrower setup but a broken one — Home Assistant shows
	// the full device tree and every entity in it stays "unavailable" forever,
	// with no error anywhere to explain it. The combination is corrected
	// rather than rejected so an existing installation that saved it keeps
	// starting; the warning names the field the operator has to look at.
	if c.North.MQTT.DiscoveryEnabled && !c.North.MQTT.RawEnabled {
		c.North.MQTT.RawEnabled = true
		slog.Warn("config: north.mqtt.discovery_enabled requires the raw topic plane; enabling north.mqtt.raw_enabled",
			slog.String("field", "north.mqtt.raw_enabled"))
	}
	// Bundles are a shape of the discovery plane, not a plane of their own.
	// Left on with discovery off the flag would read as "publish bundles"
	// while nothing publishes at all, and a setting that silently means
	// nothing is worse than one that is corrected. Same treatment as the
	// raw/discovery pair above: corrected, not rejected, and the warning
	// names the field the operator has to look at.
	if c.North.MQTT.DiscoveryBundles && !c.North.MQTT.DiscoveryEnabled {
		c.North.MQTT.DiscoveryBundles = false
		slog.Warn("config: north.mqtt.discovery_bundles needs the discovery plane; ignoring it while north.mqtt.discovery_enabled is off",
			slog.String("field", "north.mqtt.discovery_bundles"))
	}
	// Same treatment for the migration switch: it only ever affects which
	// retained discovery configs the sweep claims, so with the discovery
	// plane off it means nothing, and a setting that silently means nothing
	// is worse than one that is corrected out loud.
	if c.North.MQTT.DiscoveryRetractUnscoped && !c.North.MQTT.DiscoveryEnabled {
		c.North.MQTT.DiscoveryRetractUnscoped = false
		slog.Warn("config: north.mqtt.discovery_retract_unscoped needs the discovery plane; ignoring it while north.mqtt.discovery_enabled is off",
			slog.String("field", "north.mqtt.discovery_retract_unscoped"))
	}
	// The mount path becomes an http.ServeMux pattern verbatim (see
	// mcpMountPathPattern), and ServeMux answers a malformed pattern with a
	// panic at registration, not an error — a value that fails the class
	// would otherwise abort every subsequent boot until an operator finds
	// and edits the YAML by hand. The value is corrected rather than
	// rejected only while the adapter is enabled, mirroring the MQTT
	// raw/discovery correction above: an operator with MCP off is never
	// exposed to the value at all, so leaving a stale one alone is right.
	if c.North.MCP.Enabled && c.North.MCP.Path != "" {
		if err := c.North.MCP.ValidateMountPath(); err != nil {
			slog.Warn("config: north.mcp.path is not usable as an HTTP mount path; falling back to the default \"/mcp\"",
				slog.String("field", "north.mcp.path"),
				slog.String("value", c.North.MCP.Path),
				slog.String("reason", err.Error()))
			c.North.MCP.Path = ""
		}
	}
	if c.North.REST.WS.ReplayCapacity == 0 {
		c.North.REST.WS.ReplayCapacity = 1024
	}
	if c.North.REST.CSRFEnabled == nil {
		t := true
		c.North.REST.CSRFEnabled = &t
	}
	if c.Alarm.Enabled == nil {
		t := true
		c.Alarm.Enabled = &t
	}
	if c.Alarm.DefaultSirenSeconds == 0 {
		c.Alarm.DefaultSirenSeconds = 180
	}
	if c.Alarm.MaxAcousticPerIncidentSeconds == 0 {
		c.Alarm.MaxAcousticPerIncidentSeconds = 900
	}
	if c.Alarm.StopVerifySeconds == 0 {
		c.Alarm.StopVerifySeconds = 120
	}
	if c.Alarm.JournalRetentionDays == 0 {
		c.Alarm.JournalRetentionDays = 90
	}
	if c.Alarm.RestartLoopBreaker == 0 {
		c.Alarm.RestartLoopBreaker = 3
	}
	if c.Alarm.DuressVisibility == "" {
		// notify_only reaches a phone without leaving the report on a
		// screen an attacker could read back.
		c.Alarm.DuressVisibility = string(hmenum.DuressVisibilityNotifyOnly)
	}
	if c.AddonUpdate.CheckInterval == 0 {
		c.AddonUpdate.CheckInterval = 24 * time.Hour
	}
}

// ApplyDefaults fills any still-unset field with its compiled-in default.
// It is idempotent — a field is filled only while it holds its zero value,
// and the few normalisations (a trimmed topic base, corrected MQTT planes,
// the MCP path) give the same result a second time — so it
// is safe to call again after a config-store overlay has merged a partial
// section on top of an already-defaulted config. The config-store path
// relies on this: a stored section that omits a field (e.g. north.mqtt
// without topic_base) would otherwise leave that field at the overlay's
// zero value and fail Validate.
func (c *Config) ApplyDefaults() { c.applyDefaults() }

// CSRFIsEnabled returns the effective CSRF-enabled flag. When the config
// field has not been set explicitly the default is true (safe default for
// browser-facing deployments). Callers that need a plain bool use this
// helper instead of dereferencing the pointer directly.
func (n *NorthREST) CSRFIsEnabled() bool {
	return orDefault(n.CSRFEnabled, true)
}

// MinHubScanInterval is the floor for an operator-set hub-scan cadence.
//
// Each cycle costs the CCU a JSON-RPC call plus a ReGa script run, and the
// ReGa interpreter is single-threaded: a cadence short enough for cycles to
// overlap starves the CCU's own automations rather than delivering fresher
// data. Three seconds is this daemon's own choice; it leaves the compiled-in
// 30 s default an order of magnitude of room.
//
// Zero is not a violation — it selects the compiled-in default.
const MinHubScanInterval = 3 * time.Second

// validateCentralBehavior checks the per-central behaviour block. It is a
// function rather than inline code so [Config.Validate] stays within the
// linter's cyclomatic budget as the block grows.
func validateCentralBehavior(idx int, b *CentralBehavior) error {
	if b.SysvarScanInterval != 0 && b.SysvarScanInterval < MinHubScanInterval {
		return fmt.Errorf("config: centrals[%d].behavior.sysvar_scan_interval: %s is below the %s minimum (0 selects the default)",
			idx, b.SysvarScanInterval, MinHubScanInterval)
	}
	return nil
}

// Validate returns an error when required invariants are violated.
func (c *Config) Validate() error {
	if err := c.Logging.validate(); err != nil {
		return err
	}
	// Port 0 is not a "pick any free port" mode here: applyDefaults has
	// already rewritten a zero to the 8120/8129 default, so a zero reaching
	// Validate can only come from a layer that runs after defaulting (the
	// OPENCCU_LOOM_CALLBACK_PORT / _BIN_PORT env overlay). Left unbounded it
	// travels to the listener, which binds an ephemeral port the CCU is never
	// told about.
	if c.Callback.Port < 1 || c.Callback.Port > 65535 {
		return fmt.Errorf("config: callback.port out of range: %d", c.Callback.Port)
	}
	if c.Callback.BinPort < 1 || c.Callback.BinPort > 65535 {
		return fmt.Errorf("config: callback.bin_port out of range: %d", c.Callback.BinPort)
	}
	if c.Callback.MaxConnections < 0 {
		return fmt.Errorf("config: callback.max_connections must be >= 0: %d", c.Callback.MaxConnections)
	}
	if _, err := ParseTrustedProxies(c.North.REST.Auth.TrustedProxies); err != nil {
		return err
	}
	if err := validateOperatorSurfaces(c); err != nil {
		return err
	}
	if err := validateCentralNames(c.Centrals); err != nil {
		return err
	}
	for i := range c.Centrals {
		cc := &c.Centrals[i]
		if cc.Host == "" {
			return fmt.Errorf("config: centrals[%d].host: required", i)
		}
		if err := validateCentralHost(i, cc.Host); err != nil {
			return err
		}
		if cc.Port < 0 || cc.Port > 65535 {
			return fmt.Errorf("config: centrals[%d].port: out of range 0-65535: %d", i, cc.Port)
		}
		if err := validateCentralBehavior(i, &cc.Behavior); err != nil {
			return err
		}
		if len(cc.Interfaces) == 0 {
			return fmt.Errorf("config: centrals[%d].interfaces: required (at least one interface must be listed)", i)
		}
		for j, spec := range cc.Interfaces {
			if err := spec.Validate(j); err != nil {
				return err
			}
		}
		for iface, port := range cc.Ports {
			if port < 1 || port > 65535 {
				return fmt.Errorf("config: centrals[%d].ports[%q]: out of range 1-65535: %d", i, iface, port)
			}
		}
		if err := ValidateCentralSystem(i, cc); err != nil {
			return err
		}
	}
	if err := c.North.Measurements.validate(); err != nil {
		return err
	}
	return validateMQTT(&c.North.MQTT)
}

// liteAPITokenPattern is the shape of an occulited API token.
var liteAPITokenPattern = regexp.MustCompile(`^olt_[0-9a-f]{32}$`)

// liteInterfaces are the interfaces an openccu-lite system serves through
// its XML-RPC proxy. CUxD needs ReGaHss and does not exist there.
var liteInterfaces = map[string]bool{
	string(hmenum.InterfaceHmIPRF):         true,
	string(hmenum.InterfaceBidCosRF):       true,
	string(hmenum.InterfaceBidCosWired):    true,
	string(hmenum.InterfaceVirtualDevices): true,
}

// StoredInterfaces returns the interfaces of a stored central of the given
// system type. An openccu-lite central names radio interfaces only: the
// connection attaches each add-on interface the box reports by itself (ADR
// 0097). Earlier versions stored those as well, and the rules below refuse
// them on every save and reload, so a stored one is left out here. Every other
// system type keeps its list.
func StoredInterfaces(systemType string, specs []InterfaceSpec) []InterfaceSpec {
	if hmenum.SystemType(systemType).Normalize() != hmenum.SystemTypeOpenCCULite {
		return specs
	}
	out := make([]InterfaceSpec, 0, len(specs))
	for _, spec := range specs {
		if liteInterfaces[strings.TrimSpace(spec.Name)] {
			out = append(out, spec)
		}
	}
	return out
}

// ValidateCentralSystem checks the fields whose meaning depends on the
// central's system type. idx names the central in the error.
//
// The lite rules reject every field that would be silently ignored on the
// occulited path, because an operator who set it expects it to do
// something: the XML-RPC ports and paths are the proxy's, the credential is
// the token. For a CCU the lite-only fields are rejected for the same
// reason. The CCU rules add nothing a CCU configuration could have carried
// before the system type existed, so no existing CCU configuration fails.
//
// The write paths restore a masked token before they validate, so the mask
// never reaches this check.
func ValidateCentralSystem(idx int, cc *CentralConfig) error {
	return ValidateCentralSystemToken(idx, cc, false)
}

// ValidateCentralSystemToken is [ValidateCentralSystem] for a caller that
// knows the token is supplied by an environment variable rather than
// inline — a stored central row that names one. The token is then not
// required inline; a token that is inline must still be well formed.
func ValidateCentralSystemToken(idx int, cc *CentralConfig, tokenFromEnv bool) error {
	if !cc.SystemType.Valid() {
		return fmt.Errorf("config: centrals[%d].system_type: unknown value %q (ccu, openccu-lite or auto)", idx, cc.SystemType)
	}
	switch cc.SystemType.Normalize() {
	case hmenum.SystemTypeCCU:
		if cc.APIToken != "" {
			return fmt.Errorf("config: centrals[%d].api_token: only an openccu-lite central uses an API token", idx)
		}
		if cc.APITokenFile != "" {
			return fmt.Errorf("config: centrals[%d].api_token_file: only an openccu-lite central uses an API token", idx)
		}
		if cc.TLSFingerprint != "" {
			return fmt.Errorf("config: centrals[%d].tls_fingerprint: certificate pinning is available for openccu-lite centrals only", idx)
		}
		return nil
	case hmenum.SystemTypeOpenCCULite:
		return validateLiteCentral(idx, cc, true, tokenFromEnv)
	case hmenum.SystemTypeAuto:
		// Detection may land on either system: only the rules that hold for
		// both apply, and the token — if one is set — must be well formed.
		return validateLiteCentral(idx, cc, false, tokenFromEnv)
	}
	return nil
}

// CentralFieldGroups says which groups of a central's fields a system type
// gives a meaning to.
type CentralFieldGroups struct {
	// Account is the username and the password in any of its sources.
	Account bool
	// RPCPorts is the central-wide RPC port and the per-interface port map.
	RPCPorts bool
	// APIToken is the occulited API token in any of its sources.
	APIToken bool
	// CertificatePin is tls_fingerprint.
	CertificatePin bool
}

// CentralFieldsOf names the field groups the rules above accept for a system
// type: a CCU has an account and RPC ports, an openccu-lite central a token
// and a certificate pin, and `auto` keeps all of them open because detection
// may land on either. A writer that changes a central's system type uses it
// to leave the other system's fields behind instead of carrying them into a
// central whose rules refuse them.
func CentralFieldsOf(t hmenum.SystemType) CentralFieldGroups {
	switch t.Normalize() {
	case hmenum.SystemTypeOpenCCULite:
		return CentralFieldGroups{APIToken: true, CertificatePin: true}
	case hmenum.SystemTypeAuto:
		return CentralFieldGroups{Account: true, RPCPorts: true, APIToken: true, CertificatePin: true}
	case hmenum.SystemTypeCCU:
	}
	return CentralFieldGroups{Account: true, RPCPorts: true}
}

// validateLiteCentral applies the openccu-lite rules; strict also requires
// the token and rejects the CCU-only fields (auto keeps them open).
func validateLiteCentral(idx int, cc *CentralConfig, strict, tokenFromEnv bool) error {
	switch {
	case cc.APIToken != "" && cc.APITokenFile != "":
		return fmt.Errorf("config: centrals[%d].api_token_file: cannot be combined with api_token — one credential source per central", idx)
	case cc.APITokenFile != "" && !filepath.IsAbs(cc.APITokenFile):
		return fmt.Errorf("config: centrals[%d].api_token_file: an absolute path is required", idx)
	case cc.APIToken == "" && cc.APITokenFile == "" && strict && !tokenFromEnv:
		return fmt.Errorf("config: centrals[%d].api_token: required for an openccu-lite central (or name api_token_file)", idx)
	case cc.APIToken != "" && !liteAPITokenPattern.MatchString(cc.APIToken):
		return fmt.Errorf("config: centrals[%d].api_token: not an occulited API token (olt_ followed by 32 lower-case hex digits)", idx)
	}
	if cc.TLSFingerprint != "" {
		if !cc.TLS {
			return fmt.Errorf("config: centrals[%d].tls_fingerprint: requires tls", idx)
		}
		if cc.TLSInsecureSkipVerify {
			return fmt.Errorf("config: centrals[%d].tls_fingerprint: cannot be combined with tls_insecure_skip_verify", idx)
		}
		if !isSHA256Hex(cc.TLSFingerprint) {
			return fmt.Errorf("config: centrals[%d].tls_fingerprint: not a lower-case hex SHA-256 (64 digits)", idx)
		}
	}
	if !strict {
		return nil
	}
	if cc.Username != "" || cc.Password != "" {
		return fmt.Errorf("config: centrals[%d].username: openccu-lite authenticates with api_token, not a username and password", idx)
	}
	if cc.Port != 0 {
		return fmt.Errorf("config: centrals[%d].port: has no meaning for openccu-lite (the interfaces are reached through the system's API)", idx)
	}
	if len(cc.Ports) > 0 {
		return fmt.Errorf("config: centrals[%d].ports: has no meaning for openccu-lite (the interfaces are reached through the system's API)", idx)
	}
	for j, spec := range cc.Interfaces {
		name := strings.TrimSpace(spec.Name)
		if name == string(hmenum.InterfaceCUxD) {
			return fmt.Errorf("config: centrals[%d].interfaces[%d]: CUxD is not available on openccu-lite", idx, j)
		}
		if !liteInterfaces[name] {
			return fmt.Errorf("config: centrals[%d].interfaces[%d]: %q is not an openccu-lite interface (HmIP-RF, BidCos-RF, BidCos-Wired, VirtualDevices)", idx, j, name)
		}
		switch {
		case spec.Port != 0:
			return fmt.Errorf("config: centrals[%d].interfaces[%d].port: has no meaning for openccu-lite", idx, j)
		case spec.RemotePath != "":
			return fmt.Errorf("config: centrals[%d].interfaces[%d].remote_path: has no meaning for openccu-lite", idx, j)
		case spec.RPCType != "":
			return fmt.Errorf("config: centrals[%d].interfaces[%d].rpc_type: has no meaning for openccu-lite", idx, j)
		}
	}
	return nil
}

// isSHA256Hex reports whether s is 64 lower-case hex digits.
func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// centralHostLabel matches one DNS label. Underscores are tolerated —
// nonstandard, but common on home LANs — and hyphens must stay inside
// the label.
var centralHostLabel = regexp.MustCompile(`^[a-zA-Z0-9_]([a-zA-Z0-9_-]*[a-zA-Z0-9_])?$`)

// validateCentralNames enforces the two independent rules a central name
// has to satisfy, in that order:
//
//   - The set has to be distinguishable: every central carries a name, no
//     two centrals share one, and no two collapse onto the single escaped
//     segment the north-bound planes address them through. Two names that
//     collapse onto the same segment would share every state topic, and an
//     inbound command on that segment could not be attributed to a CCU at
//     all. Nor may two collapse onto one discovery slug
//     ([naming.DiscoverySlug], which folds case and collapses and trims
//     underscores): the slug is part of every Home Assistant device
//     identifier a central's devices carry, so `CCU` and `ccu` would share
//     their device identifiers, which the discovery publisher refuses and
//     Home Assistant would merge. That one check runs after the character
//     set below, which already refuses the names it would otherwise report
//     as a collision first.
//   - Every individual name has to be routable south-bound: it names the
//     central's route on the callback receiver, which refuses a name
//     outside its allowlist. Such a central would never receive a single
//     push event.
//
// The set-level rule runs first because an operator who trips both is
// better served by learning that two CCUs are indistinguishable — that is
// the failure that silently mixes one CCU's data into another's — before
// being told how to spell either name.
func validateCentralNames(centrals []CentralConfig) error {
	names := make(map[string]struct{}, len(centrals))
	segments := make(map[string]string, len(centrals))
	slugs := make(map[string]string, len(centrals))
	for i := range centrals {
		name := centrals[i].Name
		if name == "" {
			return fmt.Errorf("config: centrals[%d].name: required", i)
		}
		if _, dup := names[name]; dup {
			return fmt.Errorf("config: duplicate central name %q", name)
		}
		names[name] = struct{}{}
		seg := naming.TopicSafe(name)
		if other, dup := segments[seg]; dup {
			return fmt.Errorf(
				"config: centrals[%d].name %q collides with %q in the north-bound topic segment %q: rename one of them",
				i, name, other, seg,
			)
		}
		segments[seg] = name
		if reservedCentralSegment(seg) {
			return fmt.Errorf(
				"config: centrals[%d].name %q: its MQTT topic segment %q is reserved — it sits at the level of "+
					"the daemon's own `alarm`, `security`, `system` and `bridge` trees and of the topic functions "+
					"(connected, status, set, get, info, meta, maintenance); rename the central",
				i, name, seg,
			)
		}
	}
	for i := range centrals {
		if err := hmtypes.ValidateCentralName(centrals[i].Name); err != nil {
			return fmt.Errorf("config: centrals[%d].name: %w", i, err)
		}
	}
	// After the character set: the slug folds characters the set refuses
	// anyway (`Küche` and `Kueche`), and the name's own fault is the more
	// useful error there.
	for i := range centrals {
		name := centrals[i].Name
		slug := naming.DiscoverySlug(name)
		if other, dup := slugs[slug]; dup {
			return fmt.Errorf(
				"config: centrals[%d].name %q collides with %q in the Home Assistant discovery identifier %q "+
					"(case and repeated or edge underscores do not count there): the two CCUs would share their "+
					"devices' identifiers and Home Assistant would merge them; rename one of them",
				i, name, other, slug,
			)
		}
		slugs[slug] = name
	}
	return nil
}

// ValidateCentralKeySerials refuses two centrals with the same key anchor
// (ADR 0096): their hub, internal and virtual-remote keys would collide.
// Anchors compare as keys are built from them — the last ten characters,
// case-insensitive; an empty anchor is not pinned yet and never collides.
//
// It guards an operator's edit of an anchor, not a loaded configuration:
// two centrals that reach the same system pin the same serial by
// themselves, and their hub keys coincided before anchors existed, so
// refusing that state at load would stop a daemon that ran before.
func ValidateCentralKeySerials(centrals []CentralConfig) error {
	seen := make(map[string]string, len(centrals))
	for i := range centrals {
		key := routingkey.SerialSuffix(strings.TrimSpace(centrals[i].KeySerial))
		if key == "" {
			continue
		}
		if other, dup := seen[key]; dup {
			return fmt.Errorf(
				"config: centrals[%d].key_serial %q is also the key anchor of %q: the two centrals would share "+
					"their hub keys; give one of them its own anchor",
				i, centrals[i].KeySerial, other,
			)
		}
		seen[key] = centrals[i].Name
	}
	return nil
}

// reservedCentralSegments are the literal first-level items of the MQTT
// topic tree that share a level with `<central>` (ADR 0083 §Reserved
// first-level items): the daemon-level alarm, security and system trees, and
// `bridge`, the old daemon tree the migration sweep still reads.
var reservedCentralSegments = map[string]bool{
	"alarm": true, "security": true, "system": true, "bridge": true,
}

// reservedCentralSegment reports whether a central's escaped topic segment
// would collide with a literal first-level item or spell a topic function.
// A central named like a function is refused too, because the migration
// sweep tells new topics from old ones by that level: `<base>/status/…` is
// new, and a central called `status` would make its old tree look new. The
// functions are [naming.IsFunction]'s: mqtt-smarthome's and this project
// family's `ha`.
func reservedCentralSegment(seg string) bool {
	return reservedCentralSegments[seg] || naming.IsFunction(seg)
}

// validateCentralHost enforces that centrals[].host is a bare hostname
// or IP literal. The value is interpolated into every south-bound URL
// (XML-RPC / JSON-RPC endpoints, the CCU readiness probe), so a scheme,
// path, query, fragment, credentials, or an embedded port must be
// rejected at this trust boundary rather than silently reshaping those
// URLs. The TCP port has its own config field.
//
// This is the authority for what centrals[].host may contain, and it is
// deliberately permissive: underscores are accepted (see
// [centralHostLabel]) because home LANs hand them out, and no 63-octet
// label cap is enforced. The strict DNS grammar (RFC 1123 labels, no
// underscore) is not applied anywhere in the repository today. A future
// surface that adds a strict validator must not be matched to this one
// blindly: decide which grammar centrals[].host is supposed to have first,
// or the stricter surface will reject a host this validator accepts on
// purpose.
func validateCentralHost(idx int, host string) error {
	if centralHostValid(host) {
		return nil
	}
	return fmt.Errorf(
		"config: centrals[%d].host %q: must be a bare hostname or IP address (no scheme, path, port, or credentials)",
		idx, host,
	)
}

// ValidateCentralHost applies the centrals[].host rule to a host that
// arrives outside the config file: a central added or edited over REST, and
// the address the onboarding probes and pairs with. Every one of them ends
// up in a south-bound URL, so each entry point refuses what the config
// loader refuses.
func ValidateCentralHost(host string) error {
	if centralHostValid(host) {
		return nil
	}
	return fmt.Errorf("host %q: must be a bare hostname or IP address (no scheme, path, port, or credentials)", host)
}

// centralHostValid is the rule behind [validateCentralHost] and
// [ValidateCentralHost].
func centralHostValid(host string) bool {
	// IP literal, bare or bracketed (IPv6 URL form).
	candidate := host
	if strings.HasPrefix(candidate, "[") && strings.HasSuffix(candidate, "]") {
		candidate = candidate[1 : len(candidate)-1]
	}
	if net.ParseIP(candidate) != nil {
		return true
	}
	// Hostname / FQDN (trailing dot allowed).
	trimmed := strings.TrimSuffix(host, ".")
	if trimmed != "" && len(host) <= 253 {
		ok := true
		for label := range strings.SplitSeq(trimmed, ".") {
			if !centralHostLabel.MatchString(label) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// validateOperatorSurfaces groups the checks on operator-facing surface
// settings. They are collected here rather than inlined because Validate
// sits at the cyclomatic-complexity ceiling the linter enforces, and a
// grouped call keeps room for the next one.
func validateOperatorSurfaces(c *Config) error {
	if err := validatePublicURL(c.North.REST.PublicURL); err != nil {
		return err
	}
	if err := validateDuressVisibility(c.Alarm.DuressVisibility); err != nil {
		return err
	}
	if err := validateSurfaceProfiles(&c.North.UI); err != nil {
		return err
	}
	return validateFieldRanges(c)
}

// validateSurfaceProfiles rejects an unknown profile name or an
// unrecognised state.
//
// Surface *ids* are deliberately not validated here: the registry lives
// in the north-bound UI layer, and more importantly a downgrade must not
// fail to boot because a profile stored by a newer release names a view
// this binary does not have. Unknown ids are ignored at resolve time
// instead, which keeps the config forward-compatible.
func validateSurfaceProfiles(ui *NorthUI) error {
	// A typo here fails loudly rather than falling back to the default:
	// "embedded_scope: allways" would otherwise silently keep hiding
	// views on direct access, which is precisely what the operator was
	// switching off.
	switch ui.EmbeddedScope {
	case "", EmbeddedScopeInsideHA, EmbeddedScopeAlways:
	default:
		return fmt.Errorf("config: north.ui.embedded_scope: must be %q or %q: %q",
			EmbeddedScopeInsideHA, EmbeddedScopeAlways, ui.EmbeddedScope)
	}
	for profile, overrides := range ui.Profiles {
		if !slices.Contains(SurfaceProfiles(), profile) {
			return fmt.Errorf("config: north.ui.profiles: unknown profile %q (want one of %s)",
				profile, strings.Join(SurfaceProfiles(), ", "))
		}
		for id, state := range overrides {
			if state != SurfaceVisible && state != SurfaceHidden {
				return fmt.Errorf("config: north.ui.profiles.%s.%s: must be %q or %q: %q",
					profile, id, SurfaceVisible, SurfaceHidden, state)
			}
		}
	}
	return nil
}

// validateDuressVisibility rejects an unrecognised covert-trigger level.
//
// It fails loudly rather than falling back: a typo that quietly widened
// duress visibility would be discovered only by the person it endangers.
func validateDuressVisibility(raw string) error {
	if raw == "" || hmenum.DuressVisibility(raw).Valid() {
		return nil
	}
	return fmt.Errorf("config: alarm.duress_visibility must be hidden, notify_only or full: %q", raw)
}

// validatePublicURL checks north.rest.public_url when set. Empty is
// valid (feature off). When present it must be an absolute http/https
// URL with a host — the value is handed to a browser as the "Open
// Config UI" target, so a relative or schemeless string would not be
// reachable from the public side.
func validatePublicURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("config: north.rest.public_url: invalid URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("config: north.rest.public_url: scheme must be http or https, got %q", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("config: north.rest.public_url: missing host in %q", raw)
	}
	return nil
}

// MQTTTLSScheme reports whether a broker_url scheme selects TLS: the
// spellings go-mqtt dials as TLS.
func MQTTTLSScheme(scheme string) bool {
	switch scheme {
	case "tls", "ssl", "mqtts":
		return true
	}
	return false
}

// validateMQTTTLS checks tls_ca_file and tls_insecure_skip_verify against
// the parsed broker_url. Both refine a TLS connection, so on a plaintext
// scheme they are refused, as centrals[].tls_fingerprint is without tls —
// an operator who set one expects the connection to be encrypted. The CA
// bundle is loaded through the same go-mqtt constructor the daemon dials
// with, so validation and the connection cannot disagree about a file.
func validateMQTTTLS(m *NorthMQTT, u *url.URL) error {
	if m.TLSCAFile == "" && !m.TLSInsecureSkipVerify {
		return nil
	}
	key := "tls_ca_file"
	if m.TLSCAFile == "" {
		key = "tls_insecure_skip_verify"
	}
	if !MQTTTLSScheme(u.Scheme) {
		return fmt.Errorf("config: mqtt.%s: requires a TLS broker_url (tls://, ssl:// or mqtts://), got scheme %q", key, u.Scheme)
	}
	if m.TLSCAFile == "" {
		return nil
	}
	if m.TLSInsecureSkipVerify {
		return errors.New("config: mqtt.tls_ca_file: cannot be combined with tls_insecure_skip_verify — verify against the CA or not at all")
	}
	if !filepath.IsAbs(m.TLSCAFile) {
		return fmt.Errorf("config: mqtt.tls_ca_file: an absolute path is required, got %q", m.TLSCAFile)
	}
	if _, err := gomqtt.NewClientTLSConfigWithCA(u.Hostname(), m.TLSCAFile, false); err != nil {
		return fmt.Errorf("config: mqtt.tls_ca_file: %w", err)
	}
	return nil
}

// DefaultMQTTBirthTopic is the birth topic Home Assistant uses unless its
// MQTT integration's options name another: derived from its constant
// default discovery prefix, not from the configured one.
const DefaultMQTTBirthTopic = "homeassistant/status"

// EffectiveBirthTopic returns BirthTopic, or [DefaultMQTTBirthTopic] when it
// is empty.
func (m NorthMQTT) EffectiveBirthTopic() string {
	if m.BirthTopic != "" {
		return m.BirthTopic
	}
	return DefaultMQTTBirthTopic
}

// validateMQTTBirthTopic refuses a birth topic the daemon could not
// subscribe to as one topic: a wildcard would hear every message below it
// as a birth, and MQTT forbids a NUL, invalid UTF-8 and more than 65 535
// bytes in any topic. Leading or trailing whitespace is refused rather than
// trimmed: it is part of an MQTT topic, so a trimmed topic would be another
// one than the operator typed. A topic inside the daemon's own tree is
// refused too: the daemon publishes `online` there itself, retained, so it
// would hear its own message as Home Assistant's birth. Empty means the
// default.
func validateMQTTBirthTopic(topic, topicBase string) error {
	t := topic
	base := strings.Trim(topicBase, "/")
	switch {
	case t == "":
		return nil
	case strings.TrimSpace(t) != t:
		return fmt.Errorf("config: mqtt.birth_topic %q: leading or trailing whitespace is part of an MQTT topic; remove it", topic)
	case base != "" && (t == base || strings.HasPrefix(t, base+"/")):
		return fmt.Errorf("config: mqtt.birth_topic %q: inside the daemon's own topic tree %q, where it publishes its own retained online", topic, base+"/")
	case strings.ContainsAny(t, "+#"):
		return fmt.Errorf("config: mqtt.birth_topic %q: a topic name, not a filter — no `+` or `#`", topic)
	case !utf8.ValidString(t) || strings.ContainsRune(t, 0):
		return errors.New("config: mqtt.birth_topic: must be valid UTF-8 without NUL characters")
	case len(t) > 65535:
		return errors.New("config: mqtt.birth_topic: longer than the 65 535 bytes MQTT allows in a topic")
	}
	return nil
}

// BrokerURLParseError is [urlParseError] for mqtt.broker_url.
func BrokerURLParseError(raw string, err error) error {
	return urlParseError("mqtt.broker_url", raw, err)
}

// urlParseError reports that the URL of field does not parse without the
// URL: [url.Parse]'s error quotes it whole, password included. The parser's
// own reason is kept only when the URL carries no `@`, because the reason
// can quote the part of the userinfo it stumbled on (`invalid URL escape
// "%zz"`).
func urlParseError(field, raw string, err error) error {
	if strings.Contains(raw, "@") {
		return fmt.Errorf("config: %s: not a valid URL (user information redacted)", field)
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		err = uerr.Err
	}
	return fmt.Errorf("config: %s: not a valid URL: %w", field, err)
}

const (
	brokerURLPath       = "north.mqtt.broker_url"
	webhookURLPath      = "north.webhook.url"
	measurementsURLPath = "north.measurements.endpoint"
	tracingURLPath      = "north.rest.tracing.otlp_endpoint"

	urlLoginMask        = "***"
	redactedUserInfo    = urlLoginMask + "@"
	maskedURLPath       = "/" + urlLoginMask
	unparsableURLPrefix = "<unparsable "
)

// LoginURLPaths lists the config fields that hold a URL whose login is
// withheld. Such a field is no secret as a whole: every answer that shows the
// configuration shows it as [RedactURL] returns it.
func LoginURLPaths() []string {
	return []string{brokerURLPath, webhookURLPath, measurementsURLPath, tracingURLPath}
}

// SecretAddressPaths maps each secret that belongs to a configured address to
// the field that holds the address. Such a secret is only good for that
// address: whoever changes the address without knowing the secret must not get
// it sent there. The other secrets of a section are checked by the daemon
// itself and go nowhere.
func SecretAddressPaths() map[string]string {
	return map[string]string{ //nolint:gosec // field paths, no credentials
		"north.mqtt.password":                brokerURLPath,
		"north.webhook.secret":               webhookURLPath,
		"north.rest.auth.oidc.client_secret": "north.rest.auth.oidc.issuer",
	}
}

// StringAt returns the string value of the field at path, "" when there is
// none.
func (c *Config) StringAt(path string) string {
	tree, err := configTree(c)
	if err != nil {
		return ""
	}
	s, _ := valueAtPath(tree, path).(string)
	return s
}

// RedactBrokerURL is [RedactURL] for the broker URL.
func RedactBrokerURL(rawURL string) string { return RedactURL(brokerURLPath, rawURL) }

// RedactURL returns the URL of the config field at path without its user name
// and password, for every answer that shows the configuration.
//
// The userinfo is split off as [url.Parse] splits it, at the LAST `@` before
// the host, so a password with an `@` in it (`user:p@ss@broker`) is masked
// whole rather than cut at its own `@`. A URL without a scheme
// (`user:pass@host:1883`) parses with the user name as its scheme and the
// rest as an opaque part; everything up to its last `@` is masked. A URL
// with an `@` that does not parse is replaced whole by a placeholder that
// names the field: there is no telling which part of it is the secret.
//
// A receiver may know its sender by the webhook URL alone, so of that one only
// scheme and host are shown. The addresses of the measurements and tracing
// receivers are treated so when they have a query, where some services take a
// key; a mere path is shown.
func RedactURL(path, rawURL string) string {
	if URLIsRedacted(rawURL) {
		return rawURL
	}
	out := redactURLLogin(path, rawURL)
	if path == brokerURLPath || path != webhookURLPath && !strings.ContainsAny(out, "?#") {
		return out
	}
	u, err := url.Parse(out)
	if err != nil || u.Host == "" || u.Path+u.RawQuery+u.Fragment == "" || out == u.Scheme+"://"+u.Host+"/" {
		return out
	}
	head, behind, _ := strings.Cut(out, "//")
	if end := strings.IndexAny(behind, "/?#"); end >= 0 {
		behind = behind[:end]
	}
	return head + "//" + behind + maskedURLPath
}

func redactURLLogin(path, rawURL string) string {
	if !strings.Contains(rawURL, "@") {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return unparsableURLPrefix + path[strings.LastIndex(path, ".")+1:] + ">"
	}
	if u.User == nil {
		if u.Host == "" {
			return redactedUserInfo + rawURL[strings.LastIndex(rawURL, "@")+1:]
		}
		return rawURL // the `@` stands behind the host
	}
	u.User = nil
	scheme, rest, _ := strings.Cut(u.String(), "//")
	return scheme + "//" + redactedUserInfo + rest
}

// URLIsRedacted reports whether rawURL came out of [RedactURL] with something
// withheld. Such a value names no endpoint and is not stored. An `@` behind
// the host does not count: `https://***@host/hook?to=a@b` is a masked URL.
func URLIsRedacted(rawURL string) bool {
	if strings.HasPrefix(rawURL, unparsableURLPrefix) || strings.HasSuffix(rawURL, maskedURLPath) {
		return true
	}
	before, rest, found := strings.Cut(rawURL, redactedUserInfo)
	if !found || strings.Contains(before, "@") {
		return false
	}
	if before == "" {
		return !strings.Contains(rest, "@")
	}
	if scheme, behind, ok := strings.Cut(before, "//"); !ok || behind != "" || strings.ContainsAny(scheme, "/?#") {
		return false
	}
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		rest = rest[:end]
	}
	return !strings.Contains(rest, "@")
}

// URLOrigin returns scheme and host of rawURL for a log line. The path and
// the query of a URL can hold a token as well as its userinfo can.
func URLOrigin(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return unparsableURLPrefix + "url>"
	}
	return u.Scheme + "://" + u.Host
}

// ValidateURLsForSave refuses a section with a URL of [LoginURLPaths] that
// still carries the mask [RedactURL] puts in place of its login: storing it
// would replace the login with the mask. It runs on the save and on the
// import of the section, not on a load. For the broker URL see
// [NorthMQTT.ValidateForSave] too.
func (c *Config) ValidateURLsForSave(section string) error {
	tree, err := configTree(c)
	if err != nil {
		return err
	}
	for _, path := range LoginURLPaths() {
		if !strings.HasPrefix(path, section+".") {
			continue
		}
		rawURL, _ := valueAtPath(tree, path).(string)
		switch {
		case path == brokerURLPath:
			if URLIsRedacted(rawURL) {
				return ErrMQTTBrokerURLCredentials
			}
		case urlCarriesMask(rawURL):
			return fmt.Errorf("config: %s: *** stands for a part of the stored URL that is not shown "+
				"and cannot be used in another one; enter the whole URL again (https://user:password@host/...)", path)
		}
	}
	return nil
}

// MinTokenLength is the least length of a token somebody chooses for the
// daemon to accept. Wrong tokens are not counted, so it has to be long enough
// that guessing leads nowhere.
const MinTokenLength = 16

// ShortTokens names the settings that hold a token shorter than
// [MinTokenLength], without the tokens.
func (c *Config) ShortTokens() []string {
	var out []string
	if t := c.North.Webhook.Inbound.Token; t != "" && len(t) < MinTokenLength {
		out = append(out, "north.webhook.inbound.token")
	}
	for t := range c.North.REST.Auth.Tokens {
		if len(t) < MinTokenLength {
			return append(out, "north.rest.auth.tokens")
		}
	}
	return out
}

// ValidateTokensForSave refuses a token that is too short and that prev, the
// configuration in effect, does not hold. One that is in use stays in use:
// refusing it would keep every other setting of its section from being saved.
func (c *Config) ValidateTokensForSave(prev *Config) error {
	short := func(path string) error {
		return fmt.Errorf("config: %s: a token needs at least %d characters", path, MinTokenLength)
	}
	if t := c.North.Webhook.Inbound.Token; t != "" && len(t) < MinTokenLength && t != prev.North.Webhook.Inbound.Token {
		return short("north.webhook.inbound.token")
	}
	for t := range c.North.REST.Auth.Tokens {
		if _, known := prev.North.REST.Auth.Tokens[t]; len(t) < MinTokenLength && !known {
			return short("north.rest.auth.tokens")
		}
	}
	return nil
}

// urlCarriesMask reports whether rawURL holds the mask of a withheld login,
// also where only a user name or a password was typed next to it.
func urlCarriesMask(rawURL string) bool {
	if URLIsRedacted(rawURL) {
		return true
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.User == nil {
		return false
	}
	password, _ := u.User.Password()
	return u.User.Username() == urlLoginMask || password == urlLoginMask
}

// ErrMQTTBrokerURLCredentials is returned by [NorthMQTT.ValidateForSave] for
// a broker_url with user information.
var ErrMQTTBrokerURLCredentials = errors.New("config: mqtt.broker_url: must not carry a user name or password " +
	"(user:password@host); set mqtt.username and mqtt.password instead")

// BrokerURLHasCredentials reports whether BrokerURL carries user
// information (`user:password@host`), which the MQTT client refuses at
// connect. A URL without a scheme (`user:pass@host:1883`) parses with the
// user name as its scheme and no userinfo, so an `@` in the opaque part
// counts as credentials too, and so does the mask [RedactBrokerURL] leaves in
// their place. A URL that does not parse reports false; [Config.Validate]
// refuses it on its own.
func (m NorthMQTT) BrokerURLHasCredentials() bool {
	if URLIsRedacted(m.BrokerURL) {
		return true
	}
	u, err := url.Parse(m.BrokerURL)
	if err != nil {
		return false
	}
	return u.User != nil || strings.Contains(u.Opaque, "@")
}

// ValidateForSave holds the checks that refuse a north.mqtt section an
// operator is saving but must not stop a daemon from starting with one it
// already has; [Config.Validate] runs on both paths, this one on the save
// of the section alone.
//
// A broker_url with credentials is the one such check: the MQTT client
// refuses it at connect, so on save it is refused with the fields to use
// instead, while a daemon that loads it keeps running with the MQTT bridge
// off and an error in the log (see the MQTT supervisor), because the CCU
// side, the REST API and the UI do not depend on the broker and are where
// the operator fixes it. A save of another section is not refused for it.
func (m NorthMQTT) ValidateForSave() error {
	if m.Enabled && m.BrokerURLHasCredentials() {
		return ErrMQTTBrokerURLCredentials
	}
	return nil
}

// validateMQTT enforces MQTT-block invariants when MQTT is enabled.
//
// Required when enabled:
//   - mqtt.broker_url — must be non-empty and parse as a valid URL whose
//     scheme is one of tcp, mqtt, tls, ssl, mqtts (empty scheme is also
//     accepted for bare host:port shorthand).
//
// Checked when set (see [validateMQTTTLS]):
//   - mqtt.tls_ca_file / mqtt.tls_insecure_skip_verify — a TLS scheme,
//     not both, and a loadable absolute CA bundle.
//
// Optional but range-checked:
//   - mqtt.topic_base — must be non-empty. applyDefaults fills an empty
//     one, an explicit empty string in YAML included, so this is reachable
//     only for a value that was emptied after the defaults ran.
//
// Username/password are intentionally not required: anonymous brokers
// are common in development environments. When both are supplied the
// values are passed through as-is; the broker rejects bad credentials.
func validateMQTT(m *NorthMQTT) error {
	if !m.Enabled {
		return nil
	}
	if m.BrokerURL == "" {
		return errors.New("config: mqtt.broker_url: required when mqtt.enabled is true")
	}
	u, err := url.Parse(m.BrokerURL)
	if err != nil {
		return BrokerURLParseError(m.BrokerURL, err)
	}
	switch u.Scheme {
	case "tcp", "mqtt", "tls", "ssl", "mqtts", "":
		// all accepted
	default:
		// `user:pass@host` parses with `user` as its scheme, so the scheme of
		// a URL that carries an `@` is not quoted.
		if strings.Contains(m.BrokerURL, "@") {
			return errors.New("config: mqtt.broker_url: unsupported scheme (use tcp, mqtt, tls, ssl or mqtts; " +
				"a user name or password belongs in mqtt.username and mqtt.password)")
		}
		return fmt.Errorf("config: mqtt.broker_url: unsupported scheme %q (use tcp, mqtt, tls, ssl or mqtts)", u.Scheme)
	}
	if u.Hostname() == "" {
		if u.User != nil {
			return errors.New("config: mqtt.broker_url: host must not be empty, and the URL carries a user " +
				"name or password, which belongs in mqtt.username and mqtt.password")
		}
		return errors.New("config: mqtt.broker_url: host must not be empty")
	}
	if err := validateMQTTTLS(m, u); err != nil {
		return err
	}
	if err := validateMQTTBirthTopic(m.BirthTopic, m.TopicBase); err != nil {
		return err
	}
	if m.TopicBase == "" {
		return errors.New("config: mqtt.topic_base: required")
	}
	return nil
}
