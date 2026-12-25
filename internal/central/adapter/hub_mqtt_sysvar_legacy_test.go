// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// publishSysvars wires a central whose hub model holds the named float
// sysvars, put in the given order, through the hub publisher, and returns
// what reached the broker.
func publishSysvars(t *testing.T, bundles bool, names ...string) []mqtt.Publication {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	pub := mqtt.NewNoopClient()
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base: "openccu-loom", CentralName: "ccu-01",
		RawEnabled: true, HADiscoveryEnabled: true, HADiscoveryBundles: bundles,
	}, pub)
	publisher := NewHubMQTTPublisher(reg, mqtt.NewWiring(bridge, nil), nil)
	c.SetSystemInformation(central.SystemInfo{Model: "HomeMatic Central", Serial: "3014F711A0001F0123456789"})
	for i, name := range names {
		c.HubModel.PutSysvar(&hub.Sysvar{Name: name, Vid: 4700 + i, ValueType: hmenum.HubValueTypeFloat})
	}
	c.MarkSouthboundReady()
	publisher.Start(context.Background())
	t.Cleanup(publisher.Stop)
	publisher.Flush()
	return pub.Published()
}

const legacySysvarTopic = "homeassistant/sensor/ccu-01_sysvars/x/config"

func emptyRetainedOn(msgs []mqtt.Publication, topic string) int {
	n := 0
	for _, m := range msgs {
		if m.Topic == topic && m.Retain && len(m.Payload) == 0 {
			n++
		}
	}
	return n
}

// TestTheContestedLegacyXIsClearedOnceBeforeEitherPublish pins the
// per-entity form of a central that has both a sysvar owning `x` (named `x`,
// `X!` or `温 x`) and one that moved off `x`. Home Assistant's entity on
// `x` may hold either's unique_id, so `x` is cleared exactly once, before
// the owner's config and before the moved sysvar's new config go out,
// whichever the model lists first. An owner alone is never cleared; a moved
// sysvar alone clears `x` once.
//
// The model lists sysvars by name: an ASCII owner sorts before the Cyrillic
// name, `温 x` after it, so both orders are covered.
//
// Falsifiability: without the owner's mark (sysvarDiscoveryItem), the
// owner-first cases publish the owner on `x` and the bridge then skips the
// moved sysvar's clearing — no retraction at all, and the entity Home
// Assistant holds on `x` keeps whichever unique_id it had.
func TestTheContestedLegacyXIsClearedOnceBeforeEitherPublish(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		order []string
		want  int
	}{
		"owner first":    {[]string{"x", "Температура"}, 1},
		"moved first":    {[]string{"Температура", "温 x"}, 1},
		"owner spelt X!": {[]string{"X!", "Температура"}, 1},
		"owner alone":    {[]string{"x"}, 0},
		"moved alone":    {[]string{"Температура"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			msgs := publishSysvars(t, false, tc.order...)
			if n := emptyRetainedOn(msgs, legacySysvarTopic); n != tc.want {
				t.Fatalf("%s cleared %d time(s), want %d", legacySysvarTopic, n, tc.want)
			}
			if tc.want == 0 {
				return
			}
			cleared := false
			for _, m := range msgs {
				if m.Topic == legacySysvarTopic && len(m.Payload) == 0 {
					cleared = true
					continue
				}
				if len(m.Payload) > 0 && strings.Contains(m.Topic, "/ccu-01_sysvars/x") && !cleared {
					t.Fatalf("%s was published before %s was cleared", m.Topic, legacySysvarTopic)
				}
			}
		})
	}
}

// TestTheContestedLegacyXIsRemovedByADocumentOfItsOwn is the device-document
// form: in the contested case some document removes the key `x` before any
// document carries `x` or the moved key live, in either order; an owner
// alone is never removed.
func TestTheContestedLegacyXIsRemovedByADocumentOfItsOwn(t *testing.T) {
	t.Parallel()
	type docState struct{ removesX, liveX, liveMoved bool }
	read := func(msgs []mqtt.Publication) []docState {
		var out []docState
		for _, m := range msgs {
			if !strings.HasPrefix(m.Topic, "homeassistant/device/") || len(m.Payload) == 0 {
				continue
			}
			var doc struct {
				Components map[string]map[string]any `json:"components"`
			}
			if err := json.Unmarshal(m.Payload, &doc); err != nil {
				continue
			}
			var st docState
			for k, c := range doc.Components {
				switch {
				case k == "x" && len(c) == 1:
					st.removesX = true
				case k == "x":
					st.liveX = true
				case strings.HasPrefix(k, "x_"):
					st.liveMoved = true
				}
			}
			out = append(out, st)
		}
		return out
	}
	for name, tc := range map[string]struct {
		order   []string
		removal bool
	}{
		"owner first": {[]string{"x", "Температура"}, true},
		"moved first": {[]string{"Температура", "温 x"}, true},
		"owner alone": {[]string{"x"}, false},
		"moved alone": {[]string{"Температура"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			docs := read(publishSysvars(t, true, tc.order...))
			removed := false
			for _, d := range docs {
				if d.removesX {
					removed = true
				}
				if (d.liveX || d.liveMoved) && !removed && tc.removal {
					t.Fatalf("a document carried x or the moved key live before any document removed x: %+v", docs)
				}
			}
			if removed != tc.removal {
				t.Errorf("x removed = %v, want %v (%+v)", removed, tc.removal, docs)
			}
		})
	}
}
