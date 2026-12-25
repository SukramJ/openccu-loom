// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// TestBuildLastSeenDiscoveryDeclaresADisabledDiagnosticTimestamp pins the
// entity Home Assistant gets for a device's "last seen" time: a timestamp
// sensor in the diagnostic category, disabled by default, reading `val` of
// the device's own last_seen item under the device-level identity.
func TestBuildLastSeenDiscoveryDeclaresADisabledDiagnosticTimestamp(t *testing.T) {
	t.Parallel()
	topics := NewTopicBuilder("openccu-loom")
	d := NewDefaultDiscoveryBuilder(topics, "ccu-01")

	item := d.BuildLastSeenDiscovery("ccu-01", LastSeenEvent{
		Interface: "HmIP-RF", DeviceAddress: "0001ABCD", DeviceName: "Flur", Model: "HmIP-STH",
	})
	if !item.OK {
		t.Fatal("BuildLastSeenDiscovery declined a valid device")
	}
	if item.Component != string(HAComponentSensor) {
		t.Fatalf("component = %q, want sensor", item.Component)
	}
	var body map[string]any
	if err := json.Unmarshal(item.Payload, &body); err != nil {
		t.Fatalf("payload: %v", err)
	}
	want := map[string]any{
		"device_class":       "timestamp",
		"entity_category":    "diagnostic",
		"enabled_by_default": false,
		"state_topic":        topics.DeviceLastSeen("ccu-01", "HmIP-RF", "0001ABCD"),
		"value_template":     "{{ value_json.val }}",
		"unique_id":          item.ObjectID,
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %#v, want %#v", k, body[k], v)
		}
	}
	if _, ok := body["command_topic"]; ok {
		t.Error("command_topic declared on a read-only sensor")
	}
	if item.ObjectID == "" || item.NodeID == "" {
		t.Fatalf("identity = %q/%q, want both set", item.NodeID, item.ObjectID)
	}
}

// TestPublishDeviceLastSeenWritesTheTimeAsRFC3339 pins the item's payload:
// `val` is the time in RFC 3339 UTC, which the timestamp sensor parses, and
// `ts` is the same instant, retained. A zero time publishes nothing.
func TestPublishDeviceLastSeenWritesTheTimeAsRFC3339(t *testing.T) {
	t.Parallel()
	client := NewNoopClient()
	b := NewBridge(BridgeConfig{Base: "openccu-loom", CentralName: "ccu-01", RawEnabled: true}, client)
	at := time.Date(2030, 5, 1, 10, 0, 0, 123_000_000, time.FixedZone("CEST", 2*3600))

	if err := b.PublishDeviceLastSeen(context.Background(), "ccu-01", "HmIP-RF", "0001ABCD", time.Time{}); err != nil {
		t.Fatalf("zero time: %v", err)
	}
	if n := len(client.Published()); n != 0 {
		t.Fatalf("a zero time published %d messages, want none", n)
	}

	if err := b.PublishDeviceLastSeen(context.Background(), "ccu-01", "HmIP-RF", "0001ABCD", at); err != nil {
		t.Fatalf("publish: %v", err)
	}
	pubs := client.Published()
	if len(pubs) != 1 {
		t.Fatalf("published %d messages, want 1", len(pubs))
	}
	p := pubs[0]
	if want := NewTopicBuilder("openccu-loom").DeviceLastSeen("ccu-01", "HmIP-RF", "0001ABCD"); p.Topic != want || !p.Retain {
		t.Fatalf("topic/retain = %q/%v, want %q/true", p.Topic, p.Retain, want)
	}
	var body struct {
		Val string `json:"val"`
		TS  int64  `json:"ts"`
	}
	if err := json.Unmarshal(p.Payload, &body); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if body.Val != "2030-05-01T08:00:00.123Z" || body.TS != at.UnixMilli() {
		t.Fatalf("val/ts = %q/%d, want 2030-05-01T08:00:00.123Z/%d", body.Val, body.TS, at.UnixMilli())
	}
}

// TestLastSeenIntervalDefaultsToSixtySeconds pins the fallback of an unset
// or non-positive interval.
func TestLastSeenIntervalDefaultsToSixtySeconds(t *testing.T) {
	t.Parallel()
	for _, cfg := range []time.Duration{0, -time.Second} {
		b := NewBridge(BridgeConfig{LastSeenInterval: cfg}, NewNoopClient())
		if got := b.LastSeenInterval(); got != 60*time.Second {
			t.Errorf("LastSeenInterval(%v) = %v, want 60s", cfg, got)
		}
	}
	if got := NewBridge(BridgeConfig{LastSeenInterval: 5 * time.Second}, NewNoopClient()).LastSeenInterval(); got != 5*time.Second {
		t.Errorf("LastSeenInterval(5s) = %v", got)
	}
}
