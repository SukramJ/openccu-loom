// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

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

// TestTheLegacyXRetractionSparesASysvarThatOwnsX pins that the move of a
// sysvar without Latin letters off the shared `x` object id never deletes a
// sysvar that legitimately publishes on `x` — one named `x`, `X!` or `温 x` —
// whichever of the two the model lists first.
//
// Falsifiability: a central with the non-Latin sysvar alone retracts `x`
// once; drop the owner check from sysvarDiscoveryItem and the two-sysvar
// cases retract it too, deleting the live `x` entity on every boot.
func TestTheLegacyXRetractionSparesASysvarThatOwnsX(t *testing.T) {
	t.Parallel()
	// The model lists sysvars by name, so the order is set by the names: an
	// ASCII owner sorts before the Cyrillic name, and `温 x` (which slugs to
	// `x` as well) after it.
	for name, order := range map[string][]string{
		"owner first":    {"x", "Температура"},
		"moved first":    {"Температура", "温 x"},
		"owner spelt X!": {"X!", "Температура"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			msgs := publishSysvars(t, false, order...)
			if n := emptyRetainedOn(msgs, legacySysvarTopic); n != 0 {
				t.Errorf("%s retracted %d time(s) although a live sysvar owns it", legacySysvarTopic, n)
			}
		})
	}
	t.Run("no owner", func(t *testing.T) {
		t.Parallel()
		if n := emptyRetainedOn(publishSysvars(t, false, "Температура"), legacySysvarTopic); n != 1 {
			t.Errorf("%s retracted %d time(s), want once for the moved sysvar", legacySysvarTopic, n)
		}
	})
}

// TestTheLegacyXTombstoneSparesASysvarThatOwnsX is the device-document form:
// the document never carries a removal entry for `x` while a sysvar owns
// the key, in either order; with no owner it does.
func TestTheLegacyXTombstoneSparesASysvarThatOwnsX(t *testing.T) {
	t.Parallel()
	tombstoned := func(msgs []mqtt.Publication) bool {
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
			if x, ok := doc.Components["x"]; ok && len(x) == 1 {
				return true
			}
		}
		return false
	}
	for name, order := range map[string][]string{
		"owner first": {"x", "Температура"},
		"moved first": {"Температура", "温 x"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if tombstoned(publishSysvars(t, true, order...)) {
				t.Error("a document removed the key x although a live sysvar owns it")
			}
		})
	}
	t.Run("no owner", func(t *testing.T) {
		t.Parallel()
		if !tombstoned(publishSysvars(t, true, "Температура")) {
			t.Error("no document removed the legacy key x for the moved sysvar")
		}
	})
}
