// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	clientpkg "github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// wiredBusOps is a wired interface process whose search finds one device.
// The search answers once release is closed; found then tells the CCU's inbox
// about the device.
type wiredBusOps struct {
	*testBackendOps

	searches atomic.Int32
	release  chan struct{}
	found    atomic.Bool
}

func (o *wiredBusOps) SearchDevices(ctx context.Context) (int, error) {
	o.searches.Add(1)
	select {
	case <-o.release:
		o.found.Store(true)
		return 1, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// awaitTrue polls cond for a few seconds.
func awaitTrue(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// TestSearchButtonPressReachesTheInbox drives the search button through the
// daemon's own subscriber builder and hub publisher: the topic the button
// declares is pressed, the wired interface is searched once however often the
// button is pressed meanwhile, and the device it found arrives on the retained
// inbox topic and leaves one entry in the change log.
func TestSearchButtonPressReachesTheInbox(t *testing.T) {
	t.Parallel()
	const (
		base        = "openccu-loom"
		centralName = "ccu-01"
		commandItem = base + "/set/" + centralName + "/hub/device_search/BidCos-Wired"
		inboxTopic  = base + "/status/" + centralName + "/hub/inbox"
	)
	ctx := t.Context()

	unit, err := central.New(central.Config{Name: centralName})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	unit.SetSystemInformation(central.SystemInfo{Serial: "3014F711A0001F0123456789"})
	wireID := hmtypes.NewWireInterfaceID(centralName, hmenum.InterfaceBidCosWired)
	if err := unit.Clients.Register(&coordinators.ClientEntry{
		InterfaceID: wireID.String(), Interface: hmenum.InterfaceBidCosWired,
	}); err != nil {
		t.Fatalf("Clients.Register: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("registry.Register: %v", err)
	}
	ops := &wiredBusOps{testBackendOps: &testBackendOps{}, release: make(chan struct{})}
	writer := clientpkg.NewValueWriter()
	writer.Register(centralName, wireID, ops)
	unit.Hub.SetRefreshHooks(coordinators.RefreshHooks{Inbox: func(context.Context) error {
		if ops.found.Load() {
			unit.HubModel.Inbox.Replace([]hub.InboxDevice{{Address: "HMW0000001", Interface: "BidCos-Wired"}})
		}
		return nil
	}})

	broker := mqtt.NewNoopClient()
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base: base, CentralName: centralName, RawEnabled: true, HADiscoveryEnabled: true,
	}, broker)
	publisher := adapter.NewHubMQTTPublisher(reg, mqtt.NewWiring(bridge, nil), nil)
	unit.MarkSouthboundReady()
	publisher.Start(ctx)
	t.Cleanup(publisher.Stop)
	changes := audit.NewBuffer(10)
	teardown, err := makeMQTTSubscriberBuilder(ctx, reg, writer, nil, nil, nil, nil, nil, changes, supervisorLogger())(ctx, broker, bridge)
	if err != nil {
		t.Fatalf("subscriber builder: %v", err)
	}
	teardown = sync.OnceFunc(teardown)
	t.Cleanup(teardown)
	last := func(topic string) string {
		payload := ""
		for _, m := range broker.Published() {
			if m.Topic == topic {
				payload = string(m.Payload)
			}
		}
		return payload
	}

	publisher.Flush()
	if cfg := last("homeassistant/button/ccu-01_central/device_search_bidcos-wired/config"); !strings.Contains(cfg, `"`+commandItem+`"`) {
		t.Fatalf("the button does not declare %s: %q", commandItem, cfg)
	}
	press := func() {
		t.Helper()
		if !broker.DeliverInbound(base+"/set/+/hub/device_search/+", commandItem, []byte("PRESS")) {
			t.Fatal("the daemon does not subscribe to the button's command topic")
		}
	}
	press()
	awaitTrue(t, "searchDevices on the wired interface", func() bool { return ops.searches.Load() == 1 })
	for range 20 {
		press()
	}
	if strings.Contains(last(inboxTopic), "HMW0000001") {
		t.Fatal("the device is in the inbox before the search found it")
	}
	// The teardown drains the presses, so all of them met the running scan. It
	// is also what a broker swap does: the scan outlives the command plane it
	// was started on.
	teardown()
	if n := ops.searches.Load(); n != 1 {
		t.Errorf("%d searches for one press and 20 during its scan, want 1", n)
	}
	close(ops.release)
	awaitTrue(t, "the found device on the inbox topic", func() bool {
		publisher.Flush()
		return strings.Contains(last(inboxTopic), "HMW0000001")
	})
	// Whoever reads the change log sees that the search came over MQTT.
	entries := changes.List(10)
	if len(entries) != 1 || entries[0].Action != audit.ActionDeviceSearch || entries[0].Central != centralName ||
		!strings.Contains(strings.ToLower(entries[0].Note), "mqtt") {
		t.Errorf("change log = %+v, want one %s entry of %s that names MQTT", entries, audit.ActionDeviceSearch, centralName)
	}
}
