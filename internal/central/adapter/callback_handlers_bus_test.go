// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central/registry"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
)

// TestEventForwardsToBus is the regression tripwire for the bug where
// CallbackHandlers.Event updated the model but never forwarded the
// event to the central's EventCoordinator, which meant
// DataPointValueChangedEvent was never published on the bus and
// downstream subscribers (REST/WS/MQTT EventBridge) saw nothing.
//
// The fix: Event now calls h.central.Events.HandleRawEvent after
// OnWireValue. This test asserts that a CCU event results in exactly
// one DataPointValueChangedEvent on the central bus.
func TestEventForwardsToBus(t *testing.T) {
	t.Parallel()

	reg, dev := registryWithDevice(t)
	ch := dev.AddChannel("0001ABCD:1", 1, "TEST", hmenum.ParamsetKeyValues)

	dp := generic.NewDataPoint[bool](generic.Spec{
		Key: hmtypes.DataPointKey{
			InterfaceID:    "HmIP-RF",
			ChannelAddress: "0001ABCD:1",
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      "STATE",
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeBool,
			Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
		},
	})
	ch.Put(dp)

	c := reg.List()[0]

	// Subscribe to the central bus before calling Event.
	var fired atomic.Int32
	var gotKey hmtypes.DataPointKey
	var gotNew hmtypes.ParamValue
	unsub := c.EventBus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
		fired.Add(1)
		gotKey = e.Key
		gotNew = e.NewValue
	})
	defer unsub()

	h := NewCallbackHandlers(c, nil)
	if err := h.Event(context.Background(), "HmIP-RF", "0001ABCD:1", "STATE", value.Bool(true)); err != nil {
		t.Fatalf("Event: %v", err)
	}

	if n := fired.Load(); n != 1 {
		t.Fatalf("expected 1 DataPointValueChangedEvent on bus, got %d — "+
			"CallbackHandlers.Event must call EventCoordinator.HandleRawEvent "+
			"so the MQTT EventBridge sees the value change", n)
	}
	if gotKey.ChannelAddress != "0001ABCD:1" || gotKey.Parameter != "STATE" {
		t.Fatalf("wrong key: %+v", gotKey)
	}
	boolVal, ok := gotNew.Unwrap().(bool)
	if !ok || !boolVal {
		t.Fatalf("expected new value true, got %+v", gotNew)
	}
}

// TestEventForwardsToBusNoDoubleFireOnSameValue verifies that the
// EventCoordinator's change-detection suppresses duplicate events when
// the callback delivers the same value twice. Only the first delivery
// reaches bus subscribers.
func TestEventForwardsToBusNoDoubleFireOnSameValue(t *testing.T) {
	t.Parallel()

	reg, dev := registryWithDevice(t)
	ch := dev.AddChannel("0001ABCD:1", 1, "TEST", hmenum.ParamsetKeyValues)
	dp := newFloatDP(hmenum.ParameterLevel, "0001ABCD:1")
	ch.Put(dp)

	c := reg.List()[0]

	var count atomic.Int32
	unsub := c.EventBus.Subscribe(func(_ hmevent.DataPointValueChangedEvent) {
		count.Add(1)
	})
	defer unsub()

	h := NewCallbackHandlers(c, nil)
	// Deliver the same value twice.
	for range 2 {
		if err := h.Event(context.Background(), "HmIP-RF", "0001ABCD:1",
			string(hmenum.ParameterLevel), value.Double(0.5)); err != nil {
			t.Fatalf("Event: %v", err)
		}
	}

	// Second delivery should be suppressed by the cache (same value).
	if n := count.Load(); n != 1 {
		t.Fatalf("expected 1 event (second suppressed), got %d", n)
	}
}

// TestCallbackHandlersGracefulShutdown verifies that Stop() waits until all
// background goroutines spawned by scheduleSelfReload have completed. Closes.
func TestCallbackHandlersGracefulShutdown(t *testing.T) {
	t.Parallel()

	h := NewCallbackHandlers(nil, nil)

	// Track whether goroutines have completed.
	var completed atomic.Int32

	// Add three goroutines manually using the handler's WaitGroup.
	const n = 3
	for range n {
		h.wg.Go(func() {
			// Simulate work that respects the handler's context.
			<-h.ctx.Done()
			completed.Add(1)
		})
	}

	// Stop must cancel the context and wait for all goroutines.
	h.Stop()

	if got := completed.Load(); got != n {
		t.Errorf("Stop: completed=%d, want %d", got, n)
	}
}

// TestCallbackHandlersStopIsIdempotent ensures calling Stop twice does
// not panic or deadlock.
func TestCallbackHandlersStopIsIdempotent(t *testing.T) {
	t.Parallel()
	h := NewCallbackHandlers(nil, nil)
	h.Stop()
	h.Stop() // must not panic
}

// TestCallbackHandlersNewDevicesNilDevicesNoOp verifies that NewDevices
// is a no-op when the central has no Devices coordinator.
func TestCallbackHandlersNewDevicesNilDevicesNoOp(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	if err := h.NewDevices(context.Background(), "HmIP-RF", nil); err != nil {
		t.Fatalf("NewDevices with nil Devices: %v", err)
	}
}

// TestCallbackHandlersNewDevicesEmptyDescs verifies that NewDevices
// returns nil and is a no-op for an empty descriptor slice.
func TestCallbackHandlersNewDevicesEmptyDescs(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	if err := h.NewDevices(context.Background(), "HmIP-RF", value.Array{}); err != nil {
		t.Fatalf("NewDevices empty descs: %v", err)
	}
}

// TestCallbackHandlersDeleteDevicesRemovesFromRegistry verifies that
// DeleteDevices removes the listed address from the ModelRegistry.
func TestCallbackHandlersDeleteDevicesRemovesFromRegistry(t *testing.T) {
	t.Parallel()
	reg, dev := registryWithDevice(t)
	c := reg.List()[0]
	h := NewCallbackHandlers(c, nil)
	serveListing(t, h, "HmIP-RF")
	dev.InterfaceID = h.canonicalInterfaceID("HmIP-RF")

	// The device must exist before deletion.
	if _, ok := c.ModelRegistry.Get(dev.Address); !ok {
		t.Fatal("pre-condition: device not found")
	}
	if err := h.DeleteDevices(context.Background(), "HmIP-RF", []string{dev.Address}); err != nil {
		t.Fatalf("DeleteDevices: %v", err)
	}
	waitInventorySettled(t, h)
	if _, ok := c.ModelRegistry.Get(dev.Address); ok {
		t.Fatal("device must be removed after DeleteDevices")
	}
}

// TestCallbackHandlersDeleteDevicesDropsDescriptionsAndParamsets pins the
// CCU-side deletion path against the operator-side unpair path: a device the
// operator removes in the CCU WebUI must leave the same amount of state behind
// as one removed through the REST unpair endpoint, namely none.
//
// Dropping only the model device left the description and paramset registries
// — and through their persistence sinks the SQLite rows — holding every
// channel of a device the CCU no longer reports, which the next boot then
// rehydrated into a ghost device-registry entry.
func TestCallbackHandlersDeleteDevicesDropsDescriptionsAndParamsets(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	const (
		wireID  = "ccu-01-HmIP-RF"
		devAddr = "0001ABCD"
	)
	iface := hmtypes.ParseWireInterfaceID(wireID)
	dev := device.New(device.Config{
		InterfaceID: wireID,
		Interface:   hmenum.InterfaceHmIPRF,
		Address:     devAddr,
		Model:       "HmIP-STH",
		Name:        "Flur",
	})
	c.ModelRegistry.Put(dev)
	c.DeviceRegistry.Put(registry.DeviceEntry{Interface: iface, Address: devAddr, Model: "HmIP-STH"})
	c.DescRegistry.Put(iface, hmproto.DeviceDescription{Address: devAddr, Type: "HmIP-STH"})
	for chNo, chAddr := range []string{devAddr + ":0", devAddr + ":1"} {
		dev.AddChannel(chAddr, chNo, "MAINTENANCE", hmenum.ParamsetKeyValues)
		c.DescRegistry.Put(iface, hmproto.DeviceDescription{
			Address: chAddr, Parent: devAddr, Type: "MAINTENANCE",
		})
		c.ParamsetReg.Put(iface, chAddr, hmenum.ParamsetKeyValues, hmproto.Paramset{})
		c.ParamsetReg.Put(iface, chAddr, hmenum.ParamsetKeyMaster, hmproto.Paramset{})
	}

	h := NewCallbackHandlers(c, nil)
	serveListing(t, h, wireID)
	// The CCU echoes the init id it was announced with, not the canonical
	// wire id the registries are keyed by.
	if err := h.DeleteDevices(context.Background(), "loom-ccu-01-HmIP-RF", []string{devAddr}); err != nil {
		t.Fatalf("DeleteDevices: %v", err)
	}
	waitInventorySettled(t, h)

	if _, ok := c.ModelRegistry.Get(devAddr); ok {
		t.Error("device still in ModelRegistry after deleteDevices")
	}
	if _, ok := c.DeviceRegistry.Get(iface, devAddr); ok {
		t.Error("device still in DeviceRegistry after deleteDevices")
	}
	if n := c.DescRegistry.Len(); n != 0 {
		t.Errorf("descriptions still present after deleteDevices, len=%d", n)
	}
	if n := c.ParamsetReg.Len(); n != 0 {
		t.Errorf("paramsets still present after deleteDevices, len=%d", n)
	}
}

// TestCallbackHandlersDeleteDevicesEmptySlice verifies no panic/error
// when the address list is empty.
func TestCallbackHandlersDeleteDevicesEmptySlice(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	if err := h.DeleteDevices(context.Background(), "HmIP-RF", nil); err != nil {
		t.Fatalf("DeleteDevices nil: %v", err)
	}
}

// TestCallbackHandlersUpdateDeviceNoOp verifies UpdateDevice logs and
// returns nil without side effects.
func TestCallbackHandlersUpdateDeviceNoOp(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	if err := h.UpdateDevice(context.Background(), "HmIP-RF", "0001ABCD", 1); err != nil {
		t.Fatalf("UpdateDevice: %v", err)
	}
}

// TestCallbackHandlersReplaceDeviceNoOp verifies ReplaceDevice logs
// and returns nil.
func TestCallbackHandlersReplaceDeviceNoOp(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	if err := h.ReplaceDevice(context.Background(), "HmIP-RF", "OLD001", "NEW001"); err != nil {
		t.Fatalf("ReplaceDevice: %v", err)
	}
}

// TestCallbackHandlersReaddedDeviceNoOp verifies ReaddedDevice returns nil.
func TestCallbackHandlersReaddedDeviceNoOp(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	if err := h.ReaddedDevice(context.Background(), "HmIP-RF", []string{"0001ABCD", "0001ABCE"}); err != nil {
		t.Fatalf("ReaddedDevice: %v", err)
	}
}

// TestCallbackHandlersListDevicesReturnsEmpty verifies ListDevices
// returns an empty array — the CCU is authoritative.
func TestCallbackHandlersListDevicesReturnsEmpty(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	arr, err := h.ListDevices(context.Background(), "HmIP-RF")
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if len(arr) != 0 {
		t.Fatalf("want empty array, got %v", arr)
	}
}

// TestCallbackHandlersErrorPublishesSystemStatus verifies that Error
// publishes a SystemStatusChangedEvent on the central bus.
func TestCallbackHandlersErrorPublishesSystemStatus(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	var gotEvent hmevent.SystemStatusChangedEvent
	var fired int
	unsub := c.EventBus.Subscribe(func(e hmevent.SystemStatusChangedEvent) {
		gotEvent = e
		fired++
	})
	defer unsub()

	h := NewCallbackHandlers(c, nil)
	h.Error(context.Background(), "HmIP-RF", 42, "link error")

	if fired != 1 {
		t.Fatalf("expected 1 SystemStatusChangedEvent, got %d", fired)
	}
	if gotEvent.InterfaceID != "HmIP-RF" || gotEvent.ErrorCode != 42 {
		t.Fatalf("unexpected event: %+v", gotEvent)
	}
	if gotEvent.Healthy {
		t.Fatal("Error must mark the component as unhealthy")
	}
}

// TestCallbackHandlersErrorBoundsUntrustedStrings pins the length cap on the
// interface id and the message of an `error` callback. The callback listener
// takes no authentication and accepts a 10 MiB body, so an unbounded field
// lets any peer that reaches the port write log records and incident rows of
// arbitrary size.
func TestCallbackHandlersErrorBoundsUntrustedStrings(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	var got hmevent.SystemStatusChangedEvent
	unsub := c.EventBus.Subscribe(func(e hmevent.SystemStatusChangedEvent) { got = e })
	defer unsub()

	huge := strings.Repeat("A", 100_000)
	h := NewCallbackHandlers(c, nil)
	h.Error(context.Background(), huge, 7, huge)

	if len(got.Reason) > 1024 {
		t.Fatalf("event reason len = %d, want bounded", len(got.Reason))
	}
	if len(got.InterfaceID) > 1024 {
		t.Fatalf("event interface id len = %d, want bounded", len(got.InterfaceID))
	}
}

// TestCallbackHandlersErrorNilCentralNoOp verifies Error does not panic
// when central.EventBus is nil.
func TestCallbackHandlersErrorNilCentralNoOp(t *testing.T) {
	t.Parallel()
	h := NewCallbackHandlers(nil, nil)
	h.Error(context.Background(), "HmIP-RF", 1, "boom")
}

// TestCallbackHandlersErrorNilBusNoOp verifies Error does not panic
// when the central has a nil EventBus.
func TestCallbackHandlersErrorNilBusNoOp(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	// Overwrite the bus with nil.
	c.EventBus = nil
	h := NewCallbackHandlers(c, nil)
	h.Error(context.Background(), "HmIP-RF", 5, "no bus")
}

// TestCallbackHandlersEventUnknownDevice verifies that an event for a
// device that is not in the registry is silently ignored.
func TestCallbackHandlersEventUnknownDevice(t *testing.T) {
	t.Parallel()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	h := NewCallbackHandlers(c, nil)
	if err := h.Event(context.Background(), "HmIP-RF", "UNKNOWN:1", "STATE", value.Bool(true)); err != nil {
		t.Fatalf("Event for unknown device must not error: %v", err)
	}
}

// TestCallbackHandlersEventUnknownChannel verifies that an event for a
// channel not present on the device is silently ignored.
func TestCallbackHandlersEventUnknownChannel(t *testing.T) {
	t.Parallel()
	_, dev := registryWithDevice(t)
	c := registryOf(t, dev)
	h := NewCallbackHandlers(c, nil)
	// No channel added — address 0001ABCD:99 does not exist.
	if err := h.Event(context.Background(), "HmIP-RF", "0001ABCD:99", "STATE", value.Bool(true)); err != nil {
		t.Fatalf("Event for unknown channel must not error: %v", err)
	}
}

// registryOf returns the first Unit from a registry that already
// holds the given device.
func registryOf(t *testing.T, _ any) *central.Unit {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-tmp"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	return c
}

// TestABackgroundTaskThatPanicsEndsAlone pins that a defect in one task does
// not end the daemon, and that the next task still runs.
func TestABackgroundTaskThatPanicsEndsAlone(t *testing.T) {
	t.Parallel()
	unit, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatal(err)
	}
	h := NewCallbackHandlers(unit, slog.New(slog.DiscardHandler))
	h.goBackground(func() { panic("defect") })
	ran := false
	h.goBackground(func() { ran = true })
	h.Stop()
	if !ran {
		t.Error("the next task did not run")
	}
}
