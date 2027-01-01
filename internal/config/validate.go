// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	basicdef "thingfabric.dev/go-fabric/cluster/spec/basicinformation"
	"thingfabric.dev/go-fabric/cluster/specserver"
	"thingfabric.dev/go-fabric/schema"
	mattersetup "thingfabric.dev/go-fabric/secure/setup"
	"thingfabric.dev/go-fabric/secure/spake2"
	"thingfabric.dev/go-fabric/surface"

	"github.com/SukramJ/openccu-loom/internal/i18n"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// validateFieldRanges range-checks the config leaves whose out-of-range
// values are otherwise absorbed silently by a defaulting helper at the
// point of use.
//
// A silent fallback is worse than a rejection here because the operator
// gets no signal at all: the SPA answers 200, the schema promises the
// field takes effect, and the daemon then runs on a value the operator
// never chose. Every check below names the field and the accepted range
// so the SPA can render the reason verbatim in its save toast.
func validateFieldRanges(c *Config) error {
	if err := validateLocale(c.Locale); err != nil {
		return err
	}
	if err := validateCallbackPortRange(c.Callback.PortRange); err != nil {
		return err
	}
	if err := validateWebhook(&c.North.Webhook); err != nil {
		return err
	}
	if err := validateMCP(&c.North.MCP); err != nil {
		return err
	}
	if err := validateMatter(&c.North.Matter); err != nil {
		return err
	}
	if err := validateRESTLimits(&c.North.REST); err != nil {
		return err
	}
	if err := validateHAIngressRole(c.North.REST.Auth.HAIngress.Role); err != nil {
		return err
	}
	if err := validateAlarmSeconds(&c.Alarm); err != nil {
		return err
	}
	if err := validateFiniteFloats(c); err != nil {
		return err
	}
	return validateNonNegativeDurations(c)
}

// validateLocale rejects a locale the daemon has no catalogue for. An
// unknown tag is not harmless: every lookup falls through to English, so
// a typo produces a daemon that silently ignores the operator's language
// choice on every north-bound surface at once.
func validateLocale(locale string) error {
	if locale == "" {
		// applyDefaults fills "en"; an empty value is "unset", not wrong.
		return nil
	}
	available := i18n.AvailableLocales()
	if slices.Contains(available, locale) {
		return nil
	}
	return fmt.Errorf("config: locale %q has no translation catalogue (available: %s)",
		locale, strings.Join(available, ", "))
}

// validateCallbackPortRange parses callback.port_range so a malformed
// range is refused at the save that introduces it. It used to be parsed
// only at bind time inside the daemon's callback bring-up, which meant a
// nonsense value was accepted by the config surface and only surfaced as
// a boot failure much later.
func validateCallbackPortRange(raw string) error {
	if raw == "" {
		return nil
	}
	if _, _, err := ParsePortRange(raw); err != nil {
		return fmt.Errorf("config: callback.port_range: %w", err)
	}
	return nil
}

// validateWebhook checks the outbound webhook block.
//
// URL is validated whenever it is set — not only while the bridge is
// enabled — so an operator who prepares the endpoint before flipping the
// toggle learns about a typo at the save rather than at the next boot. No
// error quotes the URL: it can carry a login or a token, and the daemon logs
// the error at boot.
func validateWebhook(w *NorthWebhook) error {
	if w.URL != "" {
		u, err := url.Parse(w.URL)
		switch {
		case err != nil:
			return urlParseError(webhookURLPath, w.URL, err)
		case u.Scheme != "http" && u.Scheme != "https":
			return errors.New("config: north.webhook.url: scheme must be http or https")
		case u.Host == "":
			return errors.New("config: north.webhook.url: missing host")
		}
	}
	if w.TimeoutMs < 0 {
		return fmt.Errorf("config: north.webhook.timeout_ms must be >= 0 (0 selects the default): %d", w.TimeoutMs)
	}
	return nil
}

// validateMCP checks the Model Context Protocol mount path. The value
// becomes an [net/http.ServeMux] pattern verbatim, which is why the rules
// live on the config type itself — see [NorthMCP.ValidateMountPath].
//
// The check only runs while the adapter is enabled: while disabled the path
// is never handed to ServeMux (see mountMCP), so a stale or legacy-format
// value left over in an unused section must not abort startup. Without this
// gate, upgrading past a release that tightened the mount-path rules could
// fail every subsequent boot for an operator who never turned MCP on.
func validateMCP(m *NorthMCP) error {
	if !m.Enabled || m.Path == "" {
		return nil
	}
	return m.ValidateMountPath()
}

// validateMatter checks the bridge's bind address and the commissioning
// parameters a commissioner verifies against the spec.
//
// The passcode check calls [mattersetup.IsValidSetupPIN] rather than
// re-deriving the legal set, because that helper mirrors chip's
// src/setup_payload/SetupPayload.cpp:83 IsValidSetupPIN — the same authority the
// PASE builder consults at boot. Without the check here the two ends
// disagreed: a save of a trivial code such as 12345678 answered 200 and
// the REST setup endpoint minted a QR and a manual code from it, while
// the boot path refused to build the PASE adapter and left one warning
// behind. The bridge then advertises, reports itself enabled, and no
// commissioner can pair with it.
func validateMatter(m *NorthMatter) error {
	if err := validateHostPort("north.matter.listen", m.Listen); err != nil {
		return err
	}
	if err := validateMatterNodeLabel(m.NodeLabel); err != nil {
		return err
	}
	// The bounds are the owning packages' own declarations, not copies:
	// the config field is a uint16, so an over-wide discriminator is
	// representable here and would be truncated on the wire —
	// commissioners then browse an mDNS subtype nobody advertises — and
	// an iteration count outside the PBKDF window is rejected by a
	// certified commissioner during PASE, which reaches the operator as
	// a pairing that aborts for no stated reason.
	if m.Discriminator > mattersetup.MaxDiscriminator {
		return fmt.Errorf("config: north.matter.discriminator: out of range 0-%d (12-bit): %d",
			mattersetup.MaxDiscriminator, m.Discriminator)
	}
	if it := m.Commissioning.Iterations; it != 0 &&
		(it < spake2.IterationsMin || it > spake2.IterationsMax) {
		return fmt.Errorf("config: north.matter.commissioning.iterations: out of range %d-%d (0 selects the default): %d",
			spake2.IterationsMin, spake2.IterationsMax, it)
	}
	if pc := m.Commissioning.Passcode; pc != 0 && !mattersetup.IsValidSetupPIN(pc) {
		return fmt.Errorf(
			"config: north.matter.commissioning.passcode: %d is not a usable Matter setup code — it must be in 1-99999998 and must not be a trivially guessable code such as 11111111 or 12345678 (0 disables PASE)", pc,
		)
	}
	// The consumer maps any unrecognised word to "off", so a typo such as
	// "incomming" would leave the bridge UDP-only while the operator
	// believes TCP is served. Empty is what an unset key means and selects
	// the default.
	if m.TCP != "" && !slices.Contains(MatterTCPModes, m.TCP) {
		return fmt.Errorf("config: north.matter.tcp must be one of %s (empty selects %q), got %q",
			strings.Join(MatterTCPModes, "|"), MatterTCPOff, m.TCP)
	}
	// go-fabric's node.Config.Validate refuses an empty or a repeated
	// interface name and the bridge would stay down at start; the validator
	// names the field instead. A name the host does not have is not refused
	// here either — the node's mDNS diagnosis reports it.
	for i, name := range m.MDNSInterfaces {
		switch {
		case strings.TrimSpace(name) == "":
			return fmt.Errorf("config: north.matter.mdns_interfaces[%d] is empty", i)
		case slices.Contains(m.MDNSInterfaces[:i], name):
			return fmt.Errorf("config: north.matter.mdns_interfaces names %q twice", name)
		}
	}
	// go-fabric's node refuses policies it does not know, which would
	// leave the bridge down at start; the validator names the field
	// instead. The level and the profile are checked together because a
	// profile may carry a level of its own.
	if err := (surface.Policies{Version: interfaces.MatterVersion, Level: schema.Level(m.SpecLevel)}).Validate(); err != nil {
		return fmt.Errorf("config: north.matter.spec_level: %w", err)
	}
	if m.ControllerProfile != "" {
		if err := (surface.Policies{Version: interfaces.MatterVersion, Level: schema.Level(m.SpecLevel), Profiles: []string{m.ControllerProfile}}).Validate(); err != nil {
			return fmt.Errorf("config: north.matter.controller_profile: %w", err)
		}
	}
	return nil
}

// validateHostPort checks a "host:port" listen address. An empty value
// selects the subsystem's own default and is left alone.
func validateHostPort(field, addr string) error {
	if addr == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("config: %s: expected \"host:port\", got %q: %w", field, addr, err)
	}
	if host != "" && net.ParseIP(host) == nil && strings.ContainsAny(host, "/ ") {
		return fmt.Errorf("config: %s: invalid host in %q", field, addr)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("config: %s: non-numeric port in %q", field, addr)
	}
	if n < 0 || n > 65535 {
		return fmt.Errorf("config: %s: port out of range 0-65535 in %q", field, addr)
	}
	return nil
}

// validateRESTLimits range-checks the REST capacity knobs. All three
// treat zero as "use the default" (applyDefaults rewrites a zero
// replay_capacity to 1024), so only a negative value is wrong —
// and a negative one is silently clamped at the point of use, which
// leaves the operator with a limiter or replay buffer they did not
// configure and no way to tell.
func validateRESTLimits(r *NorthREST) error {
	rps := r.RateLimit.RequestsPerSecond
	switch {
	case math.IsNaN(rps) || math.IsInf(rps, 0):
		return fmt.Errorf("config: north.rest.rate_limit.requests_per_second must be a finite number: %v", rps)
	case rps < 0:
		return fmt.Errorf("config: north.rest.rate_limit.requests_per_second must be >= 0 (0 selects the default): %v", rps)
	}
	if r.RateLimit.Burst < 0 {
		return fmt.Errorf("config: north.rest.rate_limit.burst must be >= 0 (0 selects the default): %d", r.RateLimit.Burst)
	}
	if r.WS.ReplayCapacity < 0 {
		return fmt.Errorf("config: north.rest.ws.replay_capacity must be >= 0 (0 uses the default 1024): %d", r.WS.ReplayCapacity)
	}
	return nil
}

// validateHAIngressRole rejects a north.rest.auth.ha_ingress.role value
// outside the documented "admin"|"operator"|"viewer" enum (empty selects
// the "admin" default).
//
// The consumer (ingressRole in cmd/openccu-loom/ingress_auth_wiring.go)
// treats any unrecognised string as "admin" — a fail-OPEN default chosen so
// a typo does not lock an operator out, but it means "Viewer" (capitalised),
// "read-only", or any other near-miss silently grants full admin over every
// HA-Ingress-proxied request instead of the restricted role the operator
// typed. There is no schema enum on this free-text field (SchemaField
// carries no options), so the SectionEditor cannot catch it client-side —
// this is the only gate.
func validateHAIngressRole(role string) error {
	switch role {
	case "", "admin", "operator", "viewer":
		return nil
	default:
		return fmt.Errorf(
			"config: north.rest.auth.ha_ingress.role must be one of admin|operator|viewer (empty selects \"admin\"), got %q", role,
		)
	}
}

// validateAlarmSeconds rejects a negative value on the three acoustic
// knobs of the alarm engine. They are plain second counts rather than
// [time.Duration] leaves, so validateNonNegativeDurations does not see
// them, and [Config.applyDefaults] rewrites only the zero.
//
// A negative one is absorbed downstream: the alarm output manager
// replaces any non-positive value with its own copy of the same three
// numbers, so `default_siren_seconds: -1` produces a three-minute siren
// the operator never asked for instead of a startup error. Rejecting it
// here is what keeps that fallback out of reach of an operator-typed
// value.
func validateAlarmSeconds(a *AlarmConfig) error {
	for _, f := range []struct {
		field string
		value int
	}{
		{"alarm.default_siren_seconds", a.DefaultSirenSeconds},
		{"alarm.max_acoustic_per_incident_seconds", a.MaxAcousticPerIncidentSeconds},
		{"alarm.stop_verify_seconds", a.StopVerifySeconds},
	} {
		if f.value < 0 {
			return fmt.Errorf("config: %s must be >= 0 (0 selects the default): %d", f.field, f.value)
		}
	}
	return nil
}

// durationType is the reflect type every duration leaf carries.
var durationType = reflect.TypeFor[time.Duration]()

// durationsWhereNegativeIsMeaningful lists the duration leaves for which a
// negative value is a documented instruction rather than a mistake. Each
// entry is the field path with slice indices stripped.
//
// centrals[].check_connection_interval: a negative value leaves a CCU's
// keep-alive at its default cadence, exactly like zero. It once switched a
// background connection-check job off, so configurations carry it, and
// rejecting it now would stop such a configuration from loading.
var durationsWhereNegativeIsMeaningful = map[string]struct{}{
	"centrals.check_connection_interval": {},
}

// sliceIndex matches the "[7]" a walked slice element contributes to its
// path, so an exemption can be declared once for every element.
var sliceIndex = regexp.MustCompile(`\[\d+\]`)

// negativeIsMeaningful reports whether a negative value at path is a
// documented sentinel rather than an error.
func negativeIsMeaningful(path string) bool {
	_, ok := durationsWhereNegativeIsMeaningful[sliceIndex.ReplaceAllString(path, "")]
	return ok
}

// validateNonNegativeDurations rejects a negative value on any
// time.Duration leaf anywhere in the config.
//
// It is reflective rather than a hand-written list because the list is
// the part that rots: every duration knob treats zero as "use the
// default" and a negative one as an interval, a retention window or a
// timeout that has already elapsed — a scheduler job that fires without
// pause, a retention purge that deletes everything it sees. A new knob
// added next release is covered without anybody remembering to extend a
// table.
func validateNonNegativeDurations(c *Config) error {
	var negative []string
	walkLeaves(reflect.ValueOf(c), "", func(path string, v reflect.Value) {
		if v.Type() != durationType {
			return
		}
		d := time.Duration(v.Int())
		if d < 0 && !negativeIsMeaningful(path) {
			negative = append(negative, fmt.Sprintf("%s (%s)", path, d))
		}
	})
	if len(negative) == 0 {
		return nil
	}
	return fmt.Errorf("config: duration fields must not be negative (0 selects the default): %s",
		strings.Join(negative, ", "))
}

// validateFiniteFloats rejects NaN and ±Inf on any float leaf anywhere in
// the config.
//
// YAML spells all three (`.nan`, `.inf`, `-.inf`) and they survive parsing
// and every range check — but JSON cannot encode them. The daemon deep-copies
// the config through a JSON round-trip whenever it re-assembles the effective
// config (the DB-tier overlay does this on every boot and every section save),
// so a single non-finite leaf would make the copy fail. Rejecting the value at
// the boundary that ingests it keeps that failure impossible instead of
// discovering it several layers away from the field that caused it.
//
// The check is reflective for the same reason the duration check is: a
// hand-written list of float leaves is the part that rots.
func validateFiniteFloats(c *Config) error {
	var bad []string
	walkLeaves(reflect.ValueOf(c), "", func(path string, v reflect.Value) {
		switch v.Kind() { //nolint:exhaustive // only float leaves are of interest here
		case reflect.Float32, reflect.Float64:
			if f := v.Float(); math.IsNaN(f) || math.IsInf(f, 0) {
				bad = append(bad, fmt.Sprintf("%s (%v)", path, f))
			}
		}
	})
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("config: numeric fields must be finite (no .nan / .inf): %s",
		strings.Join(bad, ", "))
}

// walkLeaves visits every scalar leaf under rv, building the dotted config
// path from the yaml tags so a rejection names the field the operator typed.
// Maps are left opaque: they carry credential and override tables, never
// numeric knobs.
func walkLeaves(rv reflect.Value, prefix string, visit func(path string, v reflect.Value)) {
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Struct:
		rt := rv.Type()
		for i := range rt.NumField() {
			f := rt.Field(i)
			if !f.IsExported() {
				continue
			}
			tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if tag == "-" {
				continue
			}
			if tag == "" {
				tag = f.Name
			}
			path := tag
			if f.Anonymous {
				path = prefix
			} else if prefix != "" {
				path = prefix + "." + tag
			}
			walkLeaves(rv.Field(i), path, visit)
		}
	case reflect.Slice, reflect.Array:
		for i := range rv.Len() {
			walkLeaves(rv.Index(i), fmt.Sprintf("%s[%d]", prefix, i), visit)
		}
	default:
		visit(prefix, rv)
	}
}

// validateMatterNodeLabel holds north.matter.node_label to the constraint
// of BasicInformation.NodeLabel in go-fabric's generated definition, the
// check the node facade runs at build: a label beyond it fails the node's
// start, so the save is refused here instead of leaving the bridge down
// after the next restart. Empty selects the default and is not checked.
func validateMatterNodeLabel(label string) error {
	if label == "" {
		return nil
	}
	def := basicdef.Definition(interfaces.MatterProfile())
	inst, err := specserver.NewElements(def, specserver.Selection{})
	if err != nil {
		return fmt.Errorf("config: north.matter.node_label: the BasicInformation definition: %w", err)
	}
	if _, err := inst.CheckValue(basicdef.AttrNodeLabel, label, nil); err != nil {
		return fmt.Errorf("config: north.matter.node_label (constraint %q): %w",
			def.Attribute(basicdef.AttrNodeLabel).Constraint.Text, err)
	}
	return nil
}
