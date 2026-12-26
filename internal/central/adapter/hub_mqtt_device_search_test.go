// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

const (
	searchButtonConfig = "homeassistant/button/ccu-01_central/device_search_bidcos-wired/config"
	oldSensorConfig    = "homeassistant/sensor/ccu-01_central/install_mode_bidcos-wired/config"
	oldButtonConfig    = "homeassistant/button/ccu-01_central/install_mode_bidcos-wired_button/config"
	oldCountdown       = "openccu-loom/status/ccu-01/hub/install_mode/BidCos-Wired"
)

// deviceSearchFixture is a central with the given interfaces, wired to a
// fresh bridge and flushed.
func deviceSearchFixture(t *testing.T, cfg mqtt.BridgeConfig, ifaces ...hmenum.Interface) (*central.Unit, *mqtt.NoopClient, *HubMQTTPublisher) {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	c.SetSystemInformation(central.SystemInfo{Model: "HomeMatic Central", Serial: "3014F711A0001F0123456789"})
	for _, iface := range ifaces {
		if err := c.Clients.Register(&coordinators.ClientEntry{
			InterfaceID: WireInterfaceID("ccu-01", iface), Interface: iface,
		}); err != nil {
			t.Fatalf("register %s: %v", iface, err)
		}
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	cfg.Base, cfg.CentralName = "openccu-loom", "ccu-01"
	pub := mqtt.NewNoopClient()
	publisher := NewHubMQTTPublisher(reg, mqtt.NewWiring(mqtt.NewBridge(cfg, pub), nil), nil)
	c.MarkSouthboundReady()
	publisher.Start(context.Background())
	t.Cleanup(publisher.Stop)
	publisher.Flush()
	return c, pub, publisher
}

// lastPayloads returns the last payload per topic; an emptied topic maps to "".
func lastPayloads(pub *mqtt.NoopClient) map[string]string {
	out := map[string]string{}
	for _, m := range pub.Published() {
		out[m.Topic] = string(m.Payload)
	}
	return out
}

// installModeTopics lists the published topics that carry install mode.
func installModeTopics(pub *mqtt.NoopClient) []string {
	var out []string
	for _, topic := range publishedTopics(pub) {
		if strings.Contains(topic, "install_mode") {
			out = append(out, topic)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// TestTheWiredBusGetsASearchButtonAndLosesItsPairingEntities pins both halves
// for a daemon that was updated while it was off, so nothing in this process
// ever published the old entities: the button is declared, and exactly the
// three topics of the exact interface are emptied.
func TestTheWiredBusGetsASearchButtonAndLosesItsPairingEntities(t *testing.T) {
	t.Parallel()
	_, pub, _ := deviceSearchFixture(t, mqtt.BridgeConfig{RawEnabled: true, HADiscoveryEnabled: true},
		hmenum.InterfaceHmIPRF, hmenum.InterfaceBidCosRF, hmenum.InterfaceBidCosWired)
	last := lastPayloads(pub)
	if !strings.Contains(last[searchButtonConfig], `"openccu-loom/set/ccu-01/hub/device_search/BidCos-Wired"`) {
		t.Errorf("the search button is not declared with its command topic: %q", last[searchButtonConfig])
	}
	for _, topic := range []string{oldSensorConfig, oldButtonConfig, oldCountdown} {
		if payload, published := last[topic]; !published || payload != "" {
			t.Errorf("%s: published=%v payload=%q, want it emptied", topic, published, payload)
		}
	}
	// No install-mode data points are registered here, so every other
	// install-mode topic would be one this clearing touched.
	if got, want := installModeTopics(pub), []string{oldButtonConfig, oldSensorConfig, oldCountdown}; !slices.Equal(got, want) {
		t.Errorf("install-mode topics touched: %v, want exactly %v", got, want)
	}
}

// TestACentralWithoutAWiredBusIsLeftAlone pins that nothing is declared or
// cleared for a central that has no such interface.
func TestACentralWithoutAWiredBusIsLeftAlone(t *testing.T) {
	t.Parallel()
	_, pub, _ := deviceSearchFixture(t, mqtt.BridgeConfig{RawEnabled: true, HADiscoveryEnabled: true},
		hmenum.InterfaceHmIPRF, hmenum.InterfaceBidCosRF)
	if got := installModeTopics(pub); len(got) != 0 {
		t.Errorf("install-mode topics touched: %v", got)
	}
	if containsTopic(pub, "device_search") {
		t.Error("a search button was declared without a bus to search")
	}
}

// TestTheRetiredPairingEntitiesFollowThePlaneSwitches pins that a plane that
// is switched off is not written to, as its publish side was not.
func TestTheRetiredPairingEntitiesFollowThePlaneSwitches(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cfg  mqtt.BridgeConfig
		want []string
	}{
		"discovery off": {mqtt.BridgeConfig{RawEnabled: true}, []string{oldCountdown}},
		"raw plane off": {mqtt.BridgeConfig{HADiscoveryEnabled: true}, []string{oldButtonConfig, oldSensorConfig}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, pub, _ := deviceSearchFixture(t, tc.cfg, hmenum.InterfaceBidCosWired)
			if got := installModeTopics(pub); !slices.Equal(got, tc.want) {
				t.Errorf("install-mode topics touched: %v, want %v", got, tc.want)
			}
		})
	}
}

// TestTheRetiredPairingEntitiesLeaveTheDeviceDocument pins the bundle form:
// the central's document names both old keys with their platform only, which
// is how Home Assistant removes a component, and carries the button.
func TestTheRetiredPairingEntitiesLeaveTheDeviceDocument(t *testing.T) {
	t.Parallel()
	_, pub, _ := deviceSearchFixture(t, mqtt.BridgeConfig{RawEnabled: true, HADiscoveryEnabled: true, HADiscoveryBundles: true},
		hmenum.InterfaceBidCosWired)
	last := lastPayloads(pub)
	for _, topic := range []string{oldSensorConfig, oldButtonConfig} {
		// The configs a daemon left that published one topic per entity.
		if payload, published := last[topic]; !published || payload != "" {
			t.Errorf("%s: published=%v payload=%q, want it emptied", topic, published, payload)
		}
	}
	docs := bundleDocs(t, pub.Published())
	removed := map[string]bool{}
	buttonLive := false
	for _, d := range docs {
		for key, body := range d.components {
			switch key {
			case "install_mode_bidcos-wired", "install_mode_bidcos-wired_button":
				if len(body) != 1 {
					t.Errorf("%s: %s is declared (%v), want a platform-only removal", d.topic, key, body)
				}
				removed[key] = true
			case "device_search_bidcos-wired":
				buttonLive = len(body) > 1
			}
		}
	}
	if len(removed) != 2 || !buttonLive {
		t.Errorf("removed %v, search button declared %v; want both old keys removed and the button declared", removed, buttonLive)
	}
}

// TestTheSearchButtonGoesWithItsInterface pins the two ways it goes: the
// central is removed, or a restart drops the interface. A restart that keeps
// the interface keeps the button.
func TestTheSearchButtonGoesWithItsInterface(t *testing.T) {
	t.Parallel()
	cfg := mqtt.BridgeConfig{RawEnabled: true, HADiscoveryEnabled: true}
	ifaces := []hmenum.Interface{hmenum.InterfaceBidCosRF, hmenum.InterfaceBidCosWired}

	t.Run("central removed", func(t *testing.T) {
		t.Parallel()
		c, pub, publisher := deviceSearchFixture(t, cfg, ifaces...)
		publisher.RetractCentral(c, ifaces)
		publisher.Flush()
		if last := lastPayloads(pub)[searchButtonConfig]; last != "" {
			t.Errorf("the button outlived its central: %q", last)
		}
	})
	for name, dropped := range map[string]bool{"interface dropped": true, "interface kept": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, pub, publisher := deviceSearchFixture(t, cfg, ifaces...)
			publisher.HoldCentral(c, ifaces, map[hmenum.Interface]bool{hmenum.InterfaceBidCosWired: dropped})
			publisher.Flush()
			if lastPayloads(pub)[searchButtonConfig] == "" {
				t.Fatal("the hold retracted the button instead of holding it")
			}
			c.BeginModelTeardown()
			if dropped {
				c.Clients.Remove(WireInterfaceID("ccu-01", hmenum.InterfaceBidCosWired))
			}
			c.MarkSouthboundReady()
			publisher.Start(context.Background())
			publisher.Flush()
			if gone := lastPayloads(pub)[searchButtonConfig] == ""; gone != dropped {
				t.Errorf("button gone = %v, want %v", gone, dropped)
			}
		})
	}
}
