// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"errors"
	"math"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// minimalCentralYAML is a single-line YAML fragment for a valid central.
const minimalCentralYAML = `
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces: [HmIP-RF]
`

func TestDefaults(t *testing.T) {
	c := Default()
	if c.Locale != "en" || c.Logging.Level != "info" {
		t.Fatalf("defaults: %+v", c)
	}
	if c.Callback.Port != 8120 || c.Callback.BinPort != 8129 {
		t.Fatalf("callback: %+v", c.Callback)
	}
}

// TestDefaults_CallbackMaxConnections verifies applyDefaults sets
// Callback.MaxConnections to the secure default (64) when left at its
// zero value, and leaves an operator-supplied non-zero value untouched
// — the same idempotent zero-value-guard pattern as every other
// Callback default.
func TestDefaults_CallbackMaxConnections(t *testing.T) {
	c := Default()
	if c.Callback.MaxConnections != 64 {
		t.Fatalf("Callback.MaxConnections = %d, want 64", c.Callback.MaxConnections)
	}
}

func TestDefaults_CallbackMaxConnectionsExplicitValueUntouched(t *testing.T) {
	c := &Config{Callback: CallbackConfig{MaxConnections: 8}}
	c.applyDefaults()
	if c.Callback.MaxConnections != 8 {
		t.Fatalf("Callback.MaxConnections = %d, want 8 (explicit value must survive applyDefaults)", c.Callback.MaxConnections)
	}
}

func TestParseValidYAML(t *testing.T) {
	buf := []byte(`
locale: de
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces: [HmIP-RF]
`)
	c, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if c.Locale != "de" || len(c.Centrals) != 1 || c.Centrals[0].Name != "ccu-01" {
		t.Fatalf("parsed: %+v", c)
	}
}

func TestParseDuplicateCentralRejected(t *testing.T) {
	buf := []byte(`
centrals:
  - name: a
    host: h1
    interfaces: [HmIP-RF]
  - name: a
    host: h2
    interfaces: [HmIP-RF]
`)
	if _, err := Parse(buf); err == nil {
		t.Fatal("duplicate central name must fail")
	}
}

// TestParseCollidingCentralTopicSegmentRejected: north-bound planes
// address a central through one escaped topic segment, so two names
// that collapse onto the same segment share every state topic and make
// every inbound command ambiguous.
//
// The second half pins that the set-level rule keeps its own voice: a
// name is also rejected on its own for being unroutable south-bound, and
// the two rejections have to read differently or an operator cannot tell
// which rule they tripped.
func TestParseCollidingCentralTopicSegmentRejected(t *testing.T) {
	buf := []byte(`
centrals:
  - name: Wohn Zimmer
    host: h1
    interfaces: [HmIP-RF]
  - name: Wohn+Zimmer
    host: h2
    interfaces: [HmIP-RF]
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("two central names that escape to the same topic segment must be rejected")
	}
	if !strings.Contains(err.Error(), "topic segment") {
		t.Errorf("the collision rejection must name the topic segment, got: %v", err)
	}

	single := []byte(`
centrals:
  - name: Wohn Zimmer
    host: h1
    interfaces: [HmIP-RF]
`)
	_, err = Parse(single)
	if err == nil {
		t.Fatal("a central name outside the callback-URL allowlist must be rejected on its own")
	}
	if !strings.Contains(err.Error(), "MQTT topics") {
		t.Errorf("the unroutable-name rejection must say what the name is part of, got: %v", err)
	}
	if strings.Contains(err.Error(), "topic segment") {
		t.Errorf("the two central-name rules must not share one message, got: %v", err)
	}
}

func TestParseInvalidLogLevel(t *testing.T) {
	buf := []byte(`logging: {level: lol, format: json}`)
	if _, err := Parse(buf); err == nil || !strings.Contains(err.Error(), "logging.level") {
		t.Fatalf("err=%v", err)
	}
}

func TestParseInvalidLogFormat(t *testing.T) {
	t.Parallel()
	buf := []byte(`logging: {level: info, format: rainbow}`)
	if _, err := Parse(buf); err == nil || !strings.Contains(err.Error(), "logging.format") {
		t.Fatalf("err=%v", err)
	}
}

func TestParseLogFormatTextColorAccepted(t *testing.T) {
	t.Parallel()
	buf := []byte(minimalCentralYAML + `
logging:
  level: info
  format: text-color
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("text-color must validate: %v", err)
	}
	if cfg.Logging.Format != "text-color" {
		t.Fatalf("format = %q, want text-color", cfg.Logging.Format)
	}
}

func TestLoadEmptyPath(t *testing.T) {
	if _, err := Load(""); !errors.Is(err, ErrNoConfig) {
		t.Fatalf("err=%v", err)
	}
}

// ---------------------------------------------------------------------------
// CCU / central validation
// ---------------------------------------------------------------------------

func TestCentralInterfacesRequired(t *testing.T) {
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error: interfaces required")
	}
	if !strings.Contains(err.Error(), "interfaces") {
		t.Fatalf("error should mention 'interfaces', got: %v", err)
	}
}

func TestCentralHostRequired(t *testing.T) {
	buf := []byte(`
centrals:
  - name: ccu-01
    interfaces: [HmIP-RF]
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error: host required")
	}
	if !strings.Contains(err.Error(), "host") {
		t.Fatalf("error should mention 'host', got: %v", err)
	}
}

func TestCentralNameRequired(t *testing.T) {
	buf := []byte(`
centrals:
  - host: 192.168.1.10
    interfaces: [HmIP-RF]
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error: name required")
	}
	if !strings.Contains(err.Error(), "name") {
		t.Fatalf("error should mention 'name', got: %v", err)
	}
}

func TestCentralPortOutOfRange(t *testing.T) {
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces: [HmIP-RF]
    port: 99999
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error: port out of range")
	}
	if !strings.Contains(err.Error(), "port") {
		t.Fatalf("error should mention 'port', got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// MQTT validation
// ---------------------------------------------------------------------------

func TestMQTTDisabledNoValidation(t *testing.T) {
	// When mqtt.enabled is false the broker_url is not required.
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: false
`)
	if _, err := Parse(buf); err != nil {
		t.Fatalf("disabled MQTT should not require broker_url: %v", err)
	}
}

func TestMQTTEnabledBrokerURLRequired(t *testing.T) {
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error: broker_url required")
	}
	if !strings.Contains(err.Error(), "broker_url") {
		t.Fatalf("error should mention 'broker_url', got: %v", err)
	}
}

func TestMQTTEnabledValidTCPURL(t *testing.T) {
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp://192.168.1.5:1883
`)
	if _, err := Parse(buf); err != nil {
		t.Fatalf("valid tcp broker_url should be accepted: %v", err)
	}
}

func TestMQTTEnabledValidTLSURL(t *testing.T) {
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tls://mqtt.example.com:8883
`)
	if _, err := Parse(buf); err != nil {
		t.Fatalf("valid tls broker_url should be accepted: %v", err)
	}
}

func TestMQTTUnsupportedSchemeRejected(t *testing.T) {
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: ws://192.168.1.5:9001
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error: unsupported scheme")
	}
	if !strings.Contains(err.Error(), "scheme") {
		t.Fatalf("error should mention 'scheme', got: %v", err)
	}
}

// TestMQTTBrokerURLWithUserInfoLoadsButIsNotSaveable pins where a broker
// URL with user information is refused: on save
// ([NorthMQTT.ValidateForSave]), with the fields to use and without the
// password, and not on load — a daemon that loads one keeps running with
// the MQTT bridge off.
func TestMQTTBrokerURLWithUserInfoLoadsButIsNotSaveable(t *testing.T) {
	for _, url := range []string{"mqtt://loom:hunter2@broker.example:1883", "tcp://loom@broker.example:1883"} {
		buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: ` + url + `
`)
		cfg, err := Parse(buf)
		if err != nil {
			t.Fatalf("%s refused on load: %v", url, err)
		}
		if !cfg.North.MQTT.BrokerURLHasCredentials() {
			t.Errorf("%s: credentials not detected", url)
		}
		err = cfg.North.MQTT.ValidateForSave()
		if err == nil {
			t.Fatalf("%s accepted for save", url)
		}
		if !strings.Contains(err.Error(), "mqtt.username") || strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("error must name the credential fields and not echo the password: %v", err)
		}
	}
	// Without a scheme the user name parses as the scheme and nothing as
	// userinfo; the `@` still marks credentials.
	if err := (NorthMQTT{Enabled: true, BrokerURL: "user:pass@host:1883"}).ValidateForSave(); err == nil {
		t.Error("a scheme-less URL with credentials accepted for save")
	}
	if err := (NorthMQTT{Enabled: true, BrokerURL: "tcp://broker.example:1883"}).ValidateForSave(); err != nil {
		t.Errorf("a URL without credentials refused for save: %v", err)
	}
}

// TestMQTTBrokerURLErrorsDoNotCarryTheSecret: url.Parse quotes the whole
// URL in its error, password included, and its reason can quote the part of
// the userinfo it stumbled on. Neither may reach the error a save or a load
// reports. A URL with credentials but no host names both problems.
func TestMQTTBrokerURLErrorsDoNotCarryTheSecret(t *testing.T) {
	t.Parallel()
	err := validateMQTT(&NorthMQTT{Enabled: true, BrokerURL: "mqtt://u:p%zz@broker.example", TopicBase: "loom"})
	if err == nil {
		t.Fatal("an unparsable broker_url was accepted")
	}
	if msg := err.Error(); strings.Contains(msg, "p%zz") || strings.Contains(msg, "u:") || strings.Contains(msg, "broker.example") {
		t.Errorf("the error carries the URL: %v", err)
	}
	// Without a scheme, url.Parse reads the user name as the scheme; the
	// error must not quote it.
	err = validateMQTT(&NorthMQTT{Enabled: true, BrokerURL: "loomuser:secret@broker.example:1883", TopicBase: "loom"})
	if err == nil || strings.Contains(err.Error(), "loomuser") || strings.Contains(err.Error(), "secret") {
		t.Errorf("a scheme-less URL with credentials: the error quotes them or is missing: %v", err)
	}
	err = validateMQTT(&NorthMQTT{Enabled: true, BrokerURL: "mqtt://u:pw@", TopicBase: "loom"})
	if err == nil || !strings.Contains(err.Error(), "host") || !strings.Contains(err.Error(), "mqtt.username") {
		t.Errorf("credentials without a host: want both problems named, got %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "pw") {
		t.Errorf("the error carries the password: %v", err)
	}
}

// TestMQTTBirthTopic pins north.mqtt.birth_topic: empty means Home
// Assistant's default, a topic name is taken as written, and a filter is
// refused — a wildcard would hear every message below it as a birth.
func TestMQTTBirthTopic(t *testing.T) {
	t.Parallel()
	if got := (NorthMQTT{}).EffectiveBirthTopic(); got != "homeassistant/status" {
		t.Errorf("default birth topic = %q, want homeassistant/status", got)
	}
	if got := (NorthMQTT{BirthTopic: "ha-main/status"}).EffectiveBirthTopic(); got != "ha-main/status" {
		t.Errorf("configured birth topic = %q, want ha-main/status", got)
	}
	for _, ok := range []string{"", "ha-main/status", "homeassistant/status", "openccu-loom-ha/status"} {
		if err := validateMQTTBirthTopic(ok, "openccu-loom"); err != nil {
			t.Errorf("birth topic %q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"ha/+/status", "ha/#", "ha/\x00", string([]byte{0xff}),
		// Whitespace is part of a topic; trimming it would subscribe another one.
		" homeassistant/status", "homeassistant/status ",
		// The daemon's own tree, where it publishes its own retained online.
		"openccu-loom/status", "openccu-loom", "openccu-loom/connected",
	} {
		if err := validateMQTTBirthTopic(bad, "openccu-loom"); err == nil {
			t.Errorf("birth topic %q accepted", bad)
		}
	}
	if got := (NorthMQTT{BirthTopic: " ha/status"}).EffectiveBirthTopic(); got != " ha/status" {
		t.Errorf("the effective birth topic was trimmed to %q", got)
	}
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp://broker.example:1883
    birth_topic: "ha/#"
`)
	if _, err := Parse(buf); err == nil || !strings.Contains(err.Error(), "birth_topic") {
		t.Errorf("a wildcard birth topic passed the config validation: %v", err)
	}
}

// TestMQTTPayloadFormatKeyIsOrphaned pins the removal of the dead
// north.mqtt.payload_format knob: no production code ever read it (only the
// validator round-tripped it), so the field is gone from NorthMQTT and the
// key is now an unrecognised leaf. yaml.Unmarshal ignores unknown keys, so a
// config file left over from before the removal — any value, not just the
// two the validator used to accept — must still parse cleanly instead of
// erroring the way it did while the field, and its validation branch, existed.
func TestMQTTPayloadFormatKeyIsOrphaned(t *testing.T) {
	for _, pf := range []string{"", "bare", "json", "xml"} {
		buf := minimalCentralYAML + "\nnorth:\n  mqtt:\n    enabled: true\n    broker_url: tcp://192.168.1.5:1883\n    payload_format: " + pf + "\n"
		if _, err := Parse([]byte(buf)); err != nil {
			t.Fatalf("orphaned payload_format key %q should be silently ignored: %v", pf, err)
		}
	}
}

func TestMQTTAnonymousNoBrokerCredentials(t *testing.T) {
	// Anonymous brokers: username + password are not required.
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp://192.168.1.5:1883
`)
	if _, err := Parse(buf); err != nil {
		t.Fatalf("anonymous MQTT (no username/password) should be accepted: %v", err)
	}
}

func TestMQTTTopicBaseDefaultApplied(t *testing.T) {
	// When topic_base is absent (or set to "") applyDefaults fills "openccu-loom";
	// validation must accept that and not return an error.
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp://192.168.1.5:1883
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("expected no error with default topic_base: %v", err)
	}
	if cfg.North.MQTT.TopicBase != "openccu-loom" {
		t.Fatalf("expected default topic_base 'openccu-loom', got: %q", cfg.North.MQTT.TopicBase)
	}
}

func TestMQTTTopicBaseCustomAccepted(t *testing.T) {
	// A non-empty operator-supplied topic_base must be preserved and pass validation.
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp://192.168.1.5:1883
    topic_base: home/hm
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("custom topic_base should be accepted: %v", err)
	}
	if cfg.North.MQTT.TopicBase != "home/hm" {
		t.Fatalf("expected topic_base 'home/hm', got: %q", cfg.North.MQTT.TopicBase)
	}
}

func TestMQTTTopicBaseSlashesTrimmed(t *testing.T) {
	// A base written with slashes has to arrive canonical: the topic builder
	// trims them for every declared topic, while consumers that concatenate
	// the raw base (last will, retained-cleanup subscribe filters) do not, so
	// an untrimmed base publishes the offline signal and the retain sweep onto
	// topics nothing declares.
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp://192.168.1.5:1883
    topic_base: /loom/
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("slash-bearing topic_base should be accepted: %v", err)
	}
	if cfg.North.MQTT.TopicBase != "loom" {
		t.Fatalf("expected canonical topic_base 'loom', got: %q", cfg.North.MQTT.TopicBase)
	}
}

func TestMQTTTopicBaseOnlySlashesFallsBackToDefault(t *testing.T) {
	// Trimming a base of nothing but slashes leaves an empty string, which the
	// validator rejects; the default has to fill it as if it were unset.
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp://192.168.1.5:1883
    topic_base: "/"
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("slash-only topic_base should fall back to the default: %v", err)
	}
	if cfg.North.MQTT.TopicBase != "openccu-loom" {
		t.Fatalf("expected default topic_base 'openccu-loom', got: %q", cfg.North.MQTT.TopicBase)
	}
}

func TestMQTTBrokerURLMissingHost(t *testing.T) {
	// Scheme present but no host (e.g. "tcp:///").
	buf := []byte(minimalCentralYAML + `
north:
  mqtt:
    enabled: true
    broker_url: tcp:///path-only
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error: broker_url host required")
	}
}

// ---------------------------------------------------------------------------
// InterfaceSpec — YAML unmarshalling + validation
// ---------------------------------------------------------------------------

// TestInterfaceSpecShortForm verifies that a plain YAML string is decoded
// as an InterfaceSpec with only Name set.
func TestInterfaceSpecShortForm(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces: [HmIP-RF, BidCos-RF]
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	specs := cfg.Centrals[0].Interfaces
	if len(specs) != 2 {
		t.Fatalf("expected 2 interfaces, got %d", len(specs))
	}
	if specs[0].Name != "HmIP-RF" {
		t.Errorf("interfaces[0].Name: want HmIP-RF, got %q", specs[0].Name)
	}
	if specs[0].Port != 0 || specs[0].RPCType != "" || specs[0].RemotePath != "" {
		t.Errorf("interfaces[0] overrides should be zero, got %+v", specs[0])
	}
	if specs[1].Name != "BidCos-RF" {
		t.Errorf("interfaces[1].Name: want BidCos-RF, got %q", specs[1].Name)
	}
}

// TestInterfaceSpecLongForm verifies that a YAML mapping is decoded
// with all fields populated.
func TestInterfaceSpecLongForm(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces:
      - name: HmIP-RF
        port: 12345
        remote_path: /rpc
        rpc_type: xmlrpc
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	spec := cfg.Centrals[0].Interfaces[0]
	if spec.Name != "HmIP-RF" {
		t.Errorf("Name: want HmIP-RF, got %q", spec.Name)
	}
	if spec.Port != 12345 {
		t.Errorf("Port: want 12345, got %d", spec.Port)
	}
	if spec.RemotePath != "/rpc" {
		t.Errorf("RemotePath: want /rpc, got %q", spec.RemotePath)
	}
	if spec.RPCType != "xmlrpc" {
		t.Errorf("RPCType: want xmlrpc, got %q", spec.RPCType)
	}
}

// TestInterfaceSpecMixedForm verifies that a list mixing strings and
// mappings is accepted without error.
func TestInterfaceSpecMixedForm(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces:
      - HmIP-RF
      - name: BidCos-RF
        port: 22000
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	specs := cfg.Centrals[0].Interfaces
	if len(specs) != 2 {
		t.Fatalf("expected 2 interfaces, got %d", len(specs))
	}
	if specs[0].Name != "HmIP-RF" || specs[0].Port != 0 {
		t.Errorf("short-form entry: %+v", specs[0])
	}
	if specs[1].Name != "BidCos-RF" || specs[1].Port != 22000 {
		t.Errorf("long-form entry: %+v", specs[1])
	}
}

// TestInterfaceSpecEmptyNameFails verifies that an interface spec with an
// empty name is rejected by Validate().
func TestInterfaceSpecEmptyNameFails(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces:
      - name: ""
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error for empty interface name")
	}
	if !strings.Contains(err.Error(), "name") {
		t.Errorf("error should mention 'name', got: %v", err)
	}
}

// TestHmIPWiredRejectedAsInterfaceName locks in the §D guard: the CCU
// has no separate HmIP-Wired service. Configuring "HmIP-Wired" as an
// interface would build a duplicate XML-RPC client against the shared
// HmIP-RF port. The validator rejects it with a message that points
// the operator at the ProductGroup-based classification path.
func TestHmIPWiredRejectedAsInterfaceName(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces:
      - name: HmIP-Wired
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error for HmIP-Wired interface name")
	}
	for _, want := range []string{"HmIP-Wired", "HmIP-RF", "HMIPW"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %q, got: %v", want, err)
		}
	}
}

// TestInterfaceSpecPortOutOfRange verifies that a port value outside
// 1-65535 is rejected.
func TestInterfaceSpecPortOutOfRange(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces:
      - name: HmIP-RF
        port: 99999
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error for port out of range")
	}
	if !strings.Contains(err.Error(), "port") {
		t.Errorf("error should mention 'port', got: %v", err)
	}
}

// TestInterfaceSpecInvalidRPCType verifies that an unrecognised rpc_type
// string is rejected.
func TestInterfaceSpecInvalidRPCType(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces:
      - name: HmIP-RF
        rpc_type: grpc
`)
	_, err := Parse(buf)
	if err == nil {
		t.Fatal("expected error for invalid rpc_type")
	}
	if !strings.Contains(err.Error(), "rpc_type") {
		t.Errorf("error should mention 'rpc_type', got: %v", err)
	}
}

// TestInterfaceSpecRPCTypeContradictingDerivedTransport pins that a
// syntactically valid rpc_type which the daemon cannot honour is rejected
// at config load. The transport is derived from the interface — CUxD is
// BIN-RPC, everything else XML-RPC — and no per-interface knob overrides
// that. Accepting a contradicting value left the operator believing the
// daemon spoke a protocol it never selected.
func TestInterfaceSpecRPCTypeContradictingDerivedTransport(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		spec InterfaceSpec
		ok   bool
	}{
		{name: "binrpc on an XML-RPC interface", spec: InterfaceSpec{Name: "BidCos-RF", RPCType: "binrpc"}},
		{name: "xmlrpc on CUxD", spec: InterfaceSpec{Name: "CUxD", RPCType: "xmlrpc"}},
		{name: "xmlrpc agrees with the derived transport", spec: InterfaceSpec{Name: "BidCos-RF", RPCType: "xmlrpc"}, ok: true},
		{name: "binrpc agrees with the derived transport", spec: InterfaceSpec{Name: "CUxD", RPCType: "binrpc"}, ok: true},
		{name: "unset derives silently", spec: InterfaceSpec{Name: "CUxD"}, ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.spec.Validate(0)
			if tc.ok {
				if err != nil {
					t.Fatalf("Validate: unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected rpc_type to be rejected")
			}
			if !strings.Contains(err.Error(), "rpc_type") {
				t.Errorf("error should mention 'rpc_type', got: %v", err)
			}
		})
	}
}

// TestInterfaceSpecRemotePathValidation pins that a remote_path which the
// XML-RPC endpoint composer cannot use — or which would re-point the call
// off the configured host — fails at config load instead of at the first
// RPC. POSTing to the bare "/" crashes the CCU's putParamset handler, a
// path without a leading slash would silently glue itself onto the port,
// and a value carrying a scheme, an authority, a query, a fragment or a dot
// segment addresses a different endpoint than the operator named.
func TestInterfaceSpecRemotePathValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		path string
		ok   bool
	}{
		{name: "unset", path: "", ok: true},
		{name: "absolute path", path: "/rpc", ok: true},
		{name: "nested absolute path", path: "/proxy/ccu/RPC2", ok: true},
		{name: "missing leading slash", path: "rpc"},
		{name: "bare root", path: "/"},
		{name: "protocol-relative authority", path: "//evil.example/RPC2"},
		{name: "dot segments", path: "/../../RPC2"},
		{name: "query string", path: "/RPC2?x=1"},
		{name: "fragment", path: "/RPC2#frag"},
		{name: "absolute URL", path: "http://evil.example/RPC2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := InterfaceSpec{Name: "HmIP-RF", RemotePath: tc.path}.Validate(0)
			if tc.ok {
				if err != nil {
					t.Fatalf("Validate: unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected remote_path to be rejected")
			}
			if !strings.Contains(err.Error(), "remote_path") {
				t.Errorf("error should mention 'remote_path', got: %v", err)
			}
		})
	}
}

// TestInterfaceSpecMultiCCUValidate verifies that two centrals can each
// list different interface sets, and that duplicate interface names within
// one central are valid (same name, different overrides is allowed by
// the spec — the backend dispatching layer deduplicates).
func TestInterfaceSpecMultiCCUValidate(t *testing.T) {
	t.Parallel()
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces: [HmIP-RF, BidCos-RF]
  - name: ccu-02
    host: 192.168.1.20
    interfaces: [HmIP-RF, VirtualDevices]
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(cfg.Centrals) != 2 {
		t.Fatalf("expected 2 centrals, got %d", len(cfg.Centrals))
	}
	if len(cfg.Centrals[0].Interfaces) != 2 {
		t.Errorf("ccu-01 interfaces count: want 2, got %d", len(cfg.Centrals[0].Interfaces))
	}
	if len(cfg.Centrals[1].Interfaces) != 2 {
		t.Errorf("ccu-02 interfaces count: want 2, got %d", len(cfg.Centrals[1].Interfaces))
	}
}

// TestInterfaceSpecYAMLRoundtrip verifies that marshalling an InterfaceSpec
// back to YAML and re-parsing it produces the same value.
func TestInterfaceSpecYAMLRoundtrip(t *testing.T) {
	t.Parallel()
	original := InterfaceSpec{
		Name:       "BidCos-RF",
		Port:       12345,
		RemotePath: "/rpc2",
		RPCType:    "xmlrpc",
	}
	data, err := yaml.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded InterfaceSpec
	if err := yaml.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded != original {
		t.Errorf("roundtrip mismatch: got %+v, want %+v", decoded, original)
	}
}

// TestInterfaceSpecBackwardsCompatShortList verifies that the
// backwards-compatible shorthand `interfaces: [HmIP-RF]` (previously
// parsed as []string) still works after the migration to []InterfaceSpec.
func TestInterfaceSpecBackwardsCompatShortList(t *testing.T) {
	t.Parallel()
	// This is the exact YAML that pre-existed in config_test.go
	// (minimalCentralYAML). It must parse without error.
	buf := []byte(`
centrals:
  - name: ccu-01
    host: 192.168.1.10
    interfaces: [HmIP-RF]
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("backwards-compat short list failed: %v", err)
	}
	if len(cfg.Centrals[0].Interfaces) != 1 {
		t.Fatalf("expected 1 interface, got %d", len(cfg.Centrals[0].Interfaces))
	}
	if cfg.Centrals[0].Interfaces[0].Name != "HmIP-RF" {
		t.Errorf("Name: want HmIP-RF, got %q", cfg.Centrals[0].Interfaces[0].Name)
	}
}

// mDNS discovery defaults to enabled (opt-out) per ADR-0021.
func TestMDNSDefaultsToEnabled(t *testing.T) {
	t.Parallel()
	cfg, err := Parse([]byte(minimalCentralYAML))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !cfg.North.Discovery.MDNS.IsEnabled() {
		t.Fatalf("mDNS default should be enabled; got disabled")
	}
}

func TestMDNSExplicitOptOut(t *testing.T) {
	t.Parallel()
	buf := []byte(minimalCentralYAML + `
north:
  discovery:
    mdns:
      enabled: false
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.North.Discovery.MDNS.IsEnabled() {
		t.Fatalf("expected mDNS disabled after explicit opt-out")
	}
}

func TestWSReplayCapacity_DefaultsTo1024(t *testing.T) {
	t.Parallel()
	cfg, err := Parse([]byte(minimalCentralYAML))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := cfg.North.REST.WS.ReplayCapacity; got != 1024 {
		t.Fatalf("ReplayCapacity default = %d, want 1024", got)
	}
}

func TestWSReplayCapacity_Override(t *testing.T) {
	t.Parallel()
	buf := []byte(minimalCentralYAML + `
north:
  rest:
    ws:
      replay_capacity: 4096
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := cfg.North.REST.WS.ReplayCapacity; got != 4096 {
		t.Fatalf("ReplayCapacity = %d, want 4096", got)
	}
}

// TestRetainCleanupWindowDefault verifies that zero / unset falls back to
// the 2 s default and that the result satisfies the clamping bounds.
func TestRetainCleanupWindowDefault(t *testing.T) {
	t.Parallel()
	m := NorthMQTT{}
	got := m.EffectiveRetainCleanupWindow()
	const want = 2000 * 1e6 // 2 s in nanoseconds
	if int64(got) != want {
		t.Fatalf("default window = %v, want 2s", got)
	}
}

// TestRetainCleanupWindowClampLow verifies that values below 500 ms are raised
// to 500 ms.
func TestRetainCleanupWindowClampLow(t *testing.T) {
	t.Parallel()
	m := NorthMQTT{RetainCleanupWindowMs: 100}
	got := m.EffectiveRetainCleanupWindow()
	const want = 500 * 1e6 // 500 ms in nanoseconds
	if int64(got) != want {
		t.Fatalf("clamped low window = %v, want 500ms", got)
	}
}

// TestRetainCleanupWindowClampHigh verifies that values above 30 000 ms are
// lowered to 30 000 ms.
func TestRetainCleanupWindowClampHigh(t *testing.T) {
	t.Parallel()
	m := NorthMQTT{RetainCleanupWindowMs: 999999}
	got := m.EffectiveRetainCleanupWindow()
	const want = 30000 * 1e6 // 30 s in nanoseconds
	if int64(got) != want {
		t.Fatalf("clamped high window = %v, want 30s", got)
	}
}

// TestRetainCleanupWindowCustom verifies that a valid in-range value is
// preserved unchanged.
func TestRetainCleanupWindowCustom(t *testing.T) {
	t.Parallel()
	m := NorthMQTT{RetainCleanupWindowMs: 5000}
	got := m.EffectiveRetainCleanupWindow()
	const want = 5000 * 1e6 // 5 s in nanoseconds
	if int64(got) != want {
		t.Fatalf("custom window = %v, want 5s", got)
	}
}

func TestMDNSInstanceNameOverride(t *testing.T) {
	t.Parallel()
	buf := []byte(minimalCentralYAML + `
north:
  discovery:
    mdns:
      instance_name: my-hm
`)
	cfg, err := Parse(buf)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := cfg.North.Discovery.MDNS.InstanceName; got != "my-hm" {
		t.Fatalf("instance_name = %q, want my-hm", got)
	}
	if !cfg.North.Discovery.MDNS.IsEnabled() {
		t.Fatalf("override without enabled key must still default-on")
	}
}

func TestAuthSchemeGateAccessors(t *testing.T) {
	t.Parallel()
	var a AuthConfig
	if !a.BasicAuthEnabled() || !a.BearerAuthEnabled() {
		t.Fatal("unset flags must default to enabled")
	}
	off, on := false, true
	a.BasicEnabled, a.BearerEnabled = &off, &off
	if a.BasicAuthEnabled() || a.BearerAuthEnabled() {
		t.Fatal("explicit false must disable the scheme")
	}
	a.BasicEnabled, a.BearerEnabled = &on, &on
	if !a.BasicAuthEnabled() || !a.BearerAuthEnabled() {
		t.Fatal("explicit true must keep the scheme enabled")
	}
}

func TestAuthSchemeGatesFromYAML(t *testing.T) {
	t.Parallel()
	cfg, err := Parse([]byte(minimalCentralYAML + `
north:
  rest:
    auth:
      basic_enabled: false
      bearer_enabled: false
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.North.REST.Auth.BasicAuthEnabled() || cfg.North.REST.Auth.BearerAuthEnabled() {
		t.Fatal("yaml false must disable both schemes")
	}
	cfg, err = Parse([]byte(minimalCentralYAML))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !cfg.North.REST.Auth.BasicAuthEnabled() || !cfg.North.REST.Auth.BearerAuthEnabled() {
		t.Fatal("absent keys must stay enabled (default-on)")
	}
}

// TestOrDefault verifies the shared nil-pointer-to-default helper backing
// the many tri-state `*T` config getters (IsEnabled, BasicAuthEnabled,
// the CentralBehavior toggles, ...).
func TestOrDefault(t *testing.T) {
	t.Parallel()
	if got := orDefault[bool](nil, true); got != true {
		t.Errorf("nil pointer: got %v, want default true", got)
	}
	if got := orDefault[bool](nil, false); got != false {
		t.Errorf("nil pointer: got %v, want default false", got)
	}
	v := false
	if got := orDefault(&v, true); got != false {
		t.Errorf("explicit false must win over default true, got %v", got)
	}
}

// TestCloneKeepsOperatorValuesWhenJSONCannotEncodeThem pins the failure mode
// that made a deep copy destructive: Clone used to answer Default() whenever
// the JSON round-trip failed, and callers write the result straight back over
// the running config. One non-finite float — which JSON cannot encode at all —
// therefore replaced the operator's centrals, data directory and listen
// addresses with built-in defaults, with every layer reporting success.
func TestCloneKeepsOperatorValuesWhenJSONCannotEncodeThem(t *testing.T) {
	t.Parallel()

	src := Default()
	src.DataDir = "/var/lib/loom"
	src.North.REST.Listen = ":9119"
	src.Centrals = []CentralConfig{{Name: "ccu1", Host: "192.0.2.10"}}
	src.North.REST.RateLimit.RequestsPerSecond = math.NaN()

	got := Clone(src)
	if got.DataDir != src.DataDir {
		t.Errorf("data_dir: got %q, want %q", got.DataDir, src.DataDir)
	}
	if got.North.REST.Listen != src.North.REST.Listen {
		t.Errorf("north.rest.listen: got %q, want %q", got.North.REST.Listen, src.North.REST.Listen)
	}
	if len(got.Centrals) != 1 || got.Centrals[0].Name != "ccu1" {
		t.Errorf("centrals: got %+v, want the operator's single ccu1", got.Centrals)
	}
	if !math.IsNaN(got.North.REST.RateLimit.RequestsPerSecond) {
		t.Errorf("north.rest.rate_limit.requests_per_second: got %v, want NaN preserved", got.North.REST.RateLimit.RequestsPerSecond)
	}
}

// TestCloneIsIndependentOfItsSource pins the property every caller relies on:
// the copy shares no backing array with the source, so layering changes onto a
// snapshot cannot reach back into the config the running daemon holds.
func TestCloneIsIndependentOfItsSource(t *testing.T) {
	t.Parallel()

	src := Default()
	src.Centrals = []CentralConfig{{Name: "ccu1", Host: "192.0.2.10"}}
	src.North.REST.CORS = []string{"https://a.example"}

	got := Clone(src)
	got.Centrals[0].Host = "192.0.2.99"
	got.North.REST.CORS[0] = "https://b.example"

	if src.Centrals[0].Host != "192.0.2.10" {
		t.Errorf("mutating the clone changed the source central host: %q", src.Centrals[0].Host)
	}
	if src.North.REST.CORS[0] != "https://a.example" {
		t.Errorf("mutating the clone changed the source CORS list: %q", src.North.REST.CORS[0])
	}
}

// TestMQTTDiscoveryImpliesTheRawPlane pins the coupling between the two MQTT
// planes. Every entity the discovery plane declares points at state,
// availability and command topics that only the raw plane publishes, so
// discovery-without-raw produces a full Home Assistant device tree in which
// every entity stays "unavailable" forever and nothing reports an error.
func TestMQTTDiscoveryImpliesTheRawPlane(t *testing.T) {
	t.Parallel()

	t.Run("discovery_alone_enables_the_raw_plane", func(t *testing.T) {
		t.Parallel()
		cfg := &Config{}
		cfg.North.MQTT.Enabled = true
		cfg.North.MQTT.DiscoveryEnabled = true
		cfg.ApplyDefaults()
		if !cfg.North.MQTT.RawEnabled {
			t.Error("discovery_enabled without raw_enabled must not survive defaulting")
		}
	})

	t.Run("raw_alone_stays_untouched", func(t *testing.T) {
		t.Parallel()
		cfg := &Config{}
		cfg.North.MQTT.Enabled = true
		cfg.North.MQTT.RawEnabled = true
		cfg.ApplyDefaults()
		if cfg.North.MQTT.DiscoveryEnabled {
			t.Error("the raw plane must not switch the discovery plane on")
		}
	})

	t.Run("both_off_stays_off", func(t *testing.T) {
		t.Parallel()
		cfg := &Config{}
		cfg.ApplyDefaults()
		if cfg.North.MQTT.RawEnabled || cfg.North.MQTT.DiscoveryEnabled {
			t.Error("neither plane may be enabled by defaulting alone")
		}
	})
}

// TestDiscoveryBundlesNeedsTheDiscoveryPlane: left on with discovery off the
// flag would read as "publish bundles" while nothing publishes at all. A
// setting that silently means nothing is worse than one that is corrected.
func TestDiscoveryBundlesNeedsTheDiscoveryPlane(t *testing.T) {
	t.Parallel()

	cfg := Default()
	cfg.North.MQTT.DiscoveryEnabled = false
	cfg.North.MQTT.DiscoveryBundles = true
	cfg.applyDefaults()

	if cfg.North.MQTT.DiscoveryBundles {
		t.Error("discovery_bundles survived with the discovery plane off")
	}

	on := Default()
	on.North.MQTT.DiscoveryEnabled = true
	on.North.MQTT.DiscoveryBundles = true
	on.applyDefaults()
	if !on.North.MQTT.DiscoveryBundles {
		t.Error("discovery_bundles was cleared although the discovery plane is on")
	}
}

// TestCentralNameReservedTopicSegmentIsRefused pins ADR 0083's reserved-name
// guard: a central whose topic-safe name sits at the level of the daemon's
// own MQTT trees (`alarm`, `security`, `system`, `bridge`) or spells a topic
// function is refused at config validation, with an error naming the
// segment. Near misses keep working.
func TestCentralNameReservedTopicSegmentIsRefused(t *testing.T) {
	t.Parallel()
	reserved := []string{
		"alarm", "security", "system", "bridge",
		"connected", "status", "set", "get", "info", "meta", "maintenance",
		// This project family's own function (ADR 0083, amendment item 7).
		"ha",
	}
	for _, name := range reserved {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := validateCentralNames([]CentralConfig{{Name: "ccu-01"}, {Name: name}})
			if err == nil {
				t.Fatalf("central %q accepted; its topic segment collides with a reserved item", name)
			}
			if !strings.Contains(err.Error(), "reserved") || !strings.Contains(err.Error(), name) {
				t.Fatalf("error does not name the reserved segment: %v", err)
			}
		})
	}
	for _, name := range []string{"Alarm", "alarms", "status-ccu", "Settings", "ccu-01"} {
		if err := validateCentralNames([]CentralConfig{{Name: name}}); err != nil {
			t.Errorf("central %q refused: %v", name, err)
		}
	}
}

// TestCentralNamesThatShareADiscoverySlugAreRefused: two names the
// topic-segment check tells apart can still collapse onto one discovery slug
// — case and repeated or edge underscores do not count there — and so onto
// one Home Assistant device identifier. The error names both centrals.
func TestCentralNamesThatShareADiscoverySlugAreRefused(t *testing.T) {
	t.Parallel()
	for _, pair := range [][2]string{{"CCU", "ccu"}, {"ccu_a", "ccu__a"}, {"ccu", "_ccu_"}} {
		err := validateCentralNames([]CentralConfig{{Name: pair[0]}, {Name: pair[1]}})
		if err == nil {
			t.Fatalf("%q and %q accepted; they share the discovery slug", pair[0], pair[1])
		}
		if !strings.Contains(err.Error(), pair[0]) || !strings.Contains(err.Error(), pair[1]) ||
			!strings.Contains(err.Error(), "discovery") {
			t.Fatalf("error does not name both centrals and the discovery identifier: %v", err)
		}
	}
	if err := validateCentralNames([]CentralConfig{{Name: "ccu-a"}, {Name: "ccu_a"}, {Name: "ccu-b"}}); err != nil {
		t.Errorf("distinct slugs refused: %v", err)
	}
	// A name outside the character set is refused for its spelling, not
	// reported as the slug collision it would also be.
	err := validateCentralNames([]CentralConfig{{Name: "Kueche"}, {Name: "Küche"}})
	if err == nil || strings.Contains(err.Error(), "discovery") || !strings.Contains(err.Error(), "only letters") {
		t.Errorf("Kueche and Küche: want the character-set error, got %v", err)
	}
}

// TestNorthMQTTMaintenanceDefaults pins the maintenance switch's defaults:
// enabled unless set false, stats every 60 s unless set, 0 meaning off.
func TestNorthMQTTMaintenanceDefaults(t *testing.T) {
	t.Parallel()
	var m NorthMQTTMaintenance
	if !m.IsEnabled() {
		t.Error("maintenance is off by default; the convention recommends on")
	}
	if got := m.EffectiveStatsIntervalSeconds(); got != DefaultMaintenanceStatsIntervalSeconds {
		t.Errorf("default stats interval = %d, want %d", got, DefaultMaintenanceStatsIntervalSeconds)
	}
	off, zero, neg, ten := false, 0, -5, 10
	m = NorthMQTTMaintenance{Enabled: &off, StatsIntervalSeconds: &zero}
	if m.IsEnabled() {
		t.Error("enabled: false is ignored")
	}
	if got := m.EffectiveStatsIntervalSeconds(); got != 0 {
		t.Errorf("stats interval 0 = %d, want 0 (off)", got)
	}
	if got := (NorthMQTTMaintenance{StatsIntervalSeconds: &neg}).EffectiveStatsIntervalSeconds(); got != 0 {
		t.Errorf("negative stats interval = %d, want 0 (off)", got)
	}
	if got := (NorthMQTTMaintenance{StatsIntervalSeconds: &ten}).EffectiveStatsIntervalSeconds(); got != 10 {
		t.Errorf("stats interval 10 = %d, want 10", got)
	}
}

// TestNorthMQTTMaintenanceParsesFromYAML pins the YAML keys the docs name.
func TestNorthMQTTMaintenanceParsesFromYAML(t *testing.T) {
	t.Parallel()
	var n NorthMQTT
	if err := yaml.Unmarshal([]byte("maintenance:\n  enabled: false\n  stats_interval_seconds: 0\n"), &n); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if n.Maintenance.IsEnabled() || n.Maintenance.EffectiveStatsIntervalSeconds() != 0 {
		t.Fatalf("north.mqtt.maintenance not read: %+v", n.Maintenance)
	}
}

// TestValidateCentralKeySerialsRefusesASharedAnchor pins that two centrals
// cannot share a key anchor (ADR 0096): anchors compare as keys are built
// from them, by their last ten characters and without case; an empty anchor
// is not pinned yet and collides with nothing.
func TestValidateCentralKeySerialsRefusesASharedAnchor(t *testing.T) {
	t.Parallel()
	ok := []CentralConfig{{Name: "a", KeySerial: "OLDCCU0001"}, {Name: "b", KeySerial: "OLDCCU0002"}, {Name: "c"}, {Name: "d"}}
	if err := ValidateCentralKeySerials(ok); err != nil {
		t.Errorf("distinct and empty anchors: %v", err)
	}
	dup := []CentralConfig{{Name: "a", KeySerial: "3014F711A0OLDCCU0001"}, {Name: "b", KeySerial: "oldccu0001"}}
	if err := ValidateCentralKeySerials(dup); err == nil {
		t.Error("two centrals with the same anchor: want an error")
	}
}
