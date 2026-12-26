// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"encoding/json"
	"testing"

	hadiscovery "sukramj.dev/go-hamqtt/discovery"

	"github.com/SukramJ/openccu-loom/internal/build"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// securityDiscoveryBody unmarshals a [DiscoveryItem]'s payload for
// field-by-field assertions, mirroring alarmDiscoveryBody in
// alarm_discovery_test.go.
func securityDiscoveryBody(t *testing.T, item DiscoveryItem) map[string]any {
	t.Helper()
	if !item.OK {
		t.Fatalf("BuildSecurityDiscovery returned OK=false")
	}
	var body map[string]any
	if err := json.Unmarshal(item.Payload, &body); err != nil {
		t.Fatalf("unmarshal discovery payload: %v (raw=%s)", err, item.Payload)
	}
	return body
}

// securityTestTr is a translation stand-in that always returns the
// English fallback — the discovery shape under test does not depend on
// which locale resolved the label.
func securityTestTr(_, fallback string) string { return fallback }

// TestSecuritySystemEntities_CommonShape covers the fields every entity
// from [securitySystemEntities] carries regardless of its component:
// OK=true, the shared "security" node, a unique_id of
// `loom_security_<key>` mirrored into default_entity_id as
// `<component>.loom_security_<key>`, the two-source availability list
// in "all" mode, and the `openccu-loom_security` device block carrying
// model + sw_version.
func TestSecuritySystemEntities_CommonShape(t *testing.T) {
	t.Parallel()
	for _, e := range securitySystemEntities(securityTestTr) {
		t.Run(e.key, func(t *testing.T) {
			t.Parallel()
			item := BuildSecurityDiscovery("gh", "Security & Safety", "", e)
			if !item.OK {
				t.Fatalf("BuildSecurityDiscovery(%q) returned OK=false", e.key)
			}
			if item.NodeID != securityDiscoveryNodeID {
				t.Errorf("NodeID = %q, want %q", item.NodeID, securityDiscoveryNodeID)
			}
			body := securityDiscoveryBody(t, item)

			// The base is "gh", a non-default one, so the daemon-level id carries
			// its scope: two daemons on one broker would otherwise declare the
			// same `loom_security_<key>` and Home Assistant would keep only the
			// first. On the default base the id is unchanged — pinned by
			// [TestSecurityIdentityIsUnchangedOnTheDefaultBase].
			wantUnique := "gh_loom_security_" + e.key
			if got := body["unique_id"]; got != wantUnique {
				t.Errorf("unique_id = %v, want %v", got, wantUnique)
			}
			wantDefaultEntityID := string(e.component) + "." + wantUnique
			if got := body["default_entity_id"]; got != wantDefaultEntityID {
				t.Errorf("default_entity_id = %v, want %v", got, wantDefaultEntityID)
			}
			if _, has := body["object_id"]; has {
				t.Errorf("discovery payload must not carry the removed object_id key; got %v", body["object_id"])
			}

			avail, ok := body["availability"].([]any)
			if !ok || len(avail) != 2 {
				t.Fatalf("availability = %v, want a 2-element list", body["availability"])
			}
			// `connected` ≥ 2, then the plane's boolean `online` item.
			wantAvail := []struct{ topic, on, off, tmpl string }{
				{"gh/connected", "online", "offline", hadiscovery.ConnectedTemplate(hadiscovery.ConnectedOperational)},
				{"gh/status/security/online", "true", "false", hadiscovery.StatusBoolValueTemplate},
			}
			for i, entry := range avail {
				m, ok := entry.(map[string]any)
				if !ok {
					t.Fatalf("availability[%d] not an object: %v", i, entry)
				}
				w := wantAvail[i]
				if m["topic"] != w.topic || m["payload_available"] != w.on ||
					m["payload_not_available"] != w.off || m["value_template"] != w.tmpl {
					t.Errorf("availability[%d] = %v, want topic %s, payloads %s/%s, template %s",
						i, m, w.topic, w.on, w.off, w.tmpl)
				}
			}
			if got, want := body["availability_mode"], "all"; got != want {
				t.Errorf("availability_mode = %v, want %v", got, want)
			}

			device, ok := body["device"].(map[string]any)
			if !ok {
				t.Fatalf("device block missing/not an object: %v", body["device"])
			}
			if got, want := device["model"], "Security & Safety"; got != want {
				t.Errorf("device.model = %v, want %v", got, want)
			}
			if got := device["sw_version"]; got != build.Version {
				t.Errorf("device.sw_version = %v, want %v", got, build.Version)
			}
		})
	}
}

// TestSecuritySystemEntities_EventEntitiesShape locks the structural
// difference of the two event entities ("event", "fault"): they carry
// the announced event_types vocabulary and nothing else the switch in
// BuildSecurityDiscovery reserves for non-event entities.
//
// The value_template must rebuild the JSON document the consumer parses
// whole (to read `event_type`) out of the status object: the verb from
// `val`, the report from `hm`. A template extracting a scalar would break
// that parse outright. A device_class on an
// event entity is likewise wrong: the consumer's event-entity
// vocabulary only defines doorbell/button/motion device classes, none
// of which describes a security event.
func TestSecuritySystemEntities_EventEntitiesShape(t *testing.T) {
	t.Parallel()
	for _, e := range securitySystemEntities(securityTestTr) {
		if !e.event {
			continue
		}
		t.Run(e.key, func(t *testing.T) {
			t.Parallel()
			item := BuildSecurityDiscovery("gh", "Security & Safety", "", e)
			body := securityDiscoveryBody(t, item)

			types, ok := body["event_types"].([]any)
			if !ok {
				t.Fatalf("event_types missing or not a list: %v", body["event_types"])
			}
			if len(types) != len(securityEventTypes) {
				t.Fatalf("event_types = %v, want %v", types, securityEventTypes)
			}
			for i, want := range securityEventTypes {
				if types[i] != want {
					t.Errorf("event_types[%d] = %v, want %v", i, types[i], want)
				}
			}

			if got := body["value_template"]; got != eventValueTemplate {
				t.Errorf("event entity %q value_template = %v, want %v", e.key, got, eventValueTemplate)
			}
			for _, forbidden := range []string{"device_class", "json_attributes_topic"} {
				if got, has := body[forbidden]; has {
					t.Errorf("event entity %q must not carry %q; got %v", e.key, forbidden, got)
				}
			}
		})
	}
}

// TestSecuritySystemEntities_BinarySensorShape covers the binary
// sensors that double their state topic as their attribute source
// ("alarm", "problem"): the status object's boolean `val` is read
// lower-cased against the `true`/`false` payloads (ADR 0083: ON/OFF became
// booleans), and json_attributes_topic equals state_topic so the same
// publish serves both roles, its `hm` facets as the attributes.
func TestSecuritySystemEntities_BinarySensorShape(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"alarm", "problem"} {
		var (
			target securityEntity
			found  bool
		)
		for _, e := range securitySystemEntities(securityTestTr) {
			if e.key == key {
				target, found = e, true
				break
			}
		}
		if !found {
			t.Fatalf("no system entity with key %q", key)
		}
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			item := BuildSecurityDiscovery("gh", "Security & Safety", "", target)
			body := securityDiscoveryBody(t, item)

			if got, want := body["payload_on"], "true"; got != want {
				t.Errorf("payload_on = %v, want %v", got, want)
			}
			if got, want := body["payload_off"], "false"; got != want {
				t.Errorf("payload_off = %v, want %v", got, want)
			}
			if got, want := body["value_template"], hadiscovery.StatusBoolValueTemplate; got != want {
				t.Fatalf("value_template = %v, want %v", got, want)
			}
			if got, want := body["json_attributes_template"], "{{ value_json.hm | tojson }}"; got != want {
				t.Errorf("json_attributes_template = %v, want %v", got, want)
			}
			jat, ok := body["json_attributes_topic"].(string)
			if !ok || jat != body["state_topic"] {
				t.Errorf("json_attributes_topic = %v, want it to equal state_topic %v", body["json_attributes_topic"], body["state_topic"])
			}
		})
	}
}

// TestSecurityClassEntity_DeviceClassAndDiagnosticMapping locks the
// class-to-device_class table and the hazard/diagnostic split: hazard
// classes (smoke, water, gas, co, intrusion, panic) carry no
// entity_category, while the three fault classes (tamper, battery,
// technical) carry entity_category=diagnostic. If this drifts from
// [hmenum.SecurityClass.Hazard]/[hmenum.SecurityClass.Diagnostic] a
// hazard would silently start showing up as a collapsed diagnostic
// entity in the consumer's UI, or vice versa.
func TestSecurityClassEntity_DeviceClassAndDiagnosticMapping(t *testing.T) {
	t.Parallel()
	cases := []struct {
		class      hmenum.SecurityClass
		wantDevCls string
		diagnostic bool
	}{
		{hmenum.SecurityClassSmoke, "smoke", false},
		{hmenum.SecurityClassWater, "moisture", false},
		{hmenum.SecurityClassGas, "gas", false},
		{hmenum.SecurityClassCO, "carbon_monoxide", false},
		{hmenum.SecurityClassTamper, "tamper", true},
		{hmenum.SecurityClassBattery, "battery", true},
		{hmenum.SecurityClassTechnical, "problem", true},
		{hmenum.SecurityClassIntrusion, "safety", false},
		{hmenum.SecurityClassPanic, "safety", false},
	}
	if len(cases) != len(hmenum.SecurityClasses()) {
		t.Fatalf("test table covers %d classes, hmenum.SecurityClasses() has %d — keep them in sync",
			len(cases), len(hmenum.SecurityClasses()))
	}
	for _, c := range cases {
		t.Run(string(c.class), func(t *testing.T) {
			t.Parallel()
			e := securityClassEntity("gh", c.class, securityTestTr)
			item := BuildSecurityDiscovery("gh", "Security & Safety", "", e)
			body := securityDiscoveryBody(t, item)

			if got := body["device_class"]; got != c.wantDevCls {
				t.Errorf("device_class = %v, want %v", got, c.wantDevCls)
			}
			gotCat, hasCat := body["entity_category"]
			if hasCat != c.diagnostic {
				t.Errorf("entity_category present = %v, want %v (class %s)", hasCat, c.diagnostic, c.class)
			}
			if c.diagnostic && gotCat != "diagnostic" {
				t.Errorf("entity_category = %v, want diagnostic", gotCat)
			}
		})
	}
}

// TestSecurityDeviceBlock_DistinctFromAlarmDeviceBlock guards the two
// planes' device blocks against sharing an identifier. Two publishers
// writing different blocks under one identifier set make the HA card
// name flap between "OpenCCU-Loom Alarm" and "Security & Safety" every
// time the other plane republishes its own device block.
func TestSecurityDeviceBlock_DistinctFromAlarmDeviceBlock(t *testing.T) {
	t.Parallel()
	secBlock := securityDeviceBlock("Security & Safety", "")
	alBlock := alarmDeviceBlock()

	secIDs := secBlock.Identifiers
	if len(secIDs) != 1 {
		t.Fatalf("security identifiers = %v, want a one-element slice", secIDs)
	}
	alIDs := alBlock.Identifiers
	if len(alIDs) != 1 {
		t.Fatalf("alarm identifiers = %v, want a one-element slice", alIDs)
	}
	if secIDs[0] == alIDs[0] {
		t.Fatalf("security and alarm device blocks share identifier %q", secIDs[0])
	}
	if secIDs[0] != "openccu-loom_security" {
		t.Errorf("security identifier = %q, want openccu-loom_security", secIDs[0])
	}
	if alIDs[0] != "openccu-loom_alarm" {
		t.Errorf("alarm identifier = %q, want openccu-loom_alarm", alIDs[0])
	}
}

// TestBuildSecurityDiscovery_EmptyKeyRejected guards against publishing
// a discovery config with no topic/unique-id segment.
func TestBuildSecurityDiscovery_EmptyKeyRejected(t *testing.T) {
	t.Parallel()
	item := BuildSecurityDiscovery("gh", "Security & Safety", "", securityEntity{})
	if item.OK {
		t.Fatalf("expected OK=false for an empty key, got %+v", item)
	}
}
