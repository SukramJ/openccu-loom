// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"context"
	"strings"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

const liteSwitchChannel = "VCU0000321:1" // the fake's HM-LC-Sw1-Pl on BidCos-RF

// waitFor polls cond until it holds or the deadline passes.
func waitFor(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestLiteStreamEventReachesDataPoint pins the event path of a lite
// central: a value an interface process reports reaches the data point and
// is published on the central's bus, exactly as an XML-RPC callback is.
func TestLiteStreamEventReachesDataPoint(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)

	published := make(chan hmevent.DataPointValueChangedEvent, 16)
	unsub := unit.EventBus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
		if e.Key.ChannelAddress == liteSwitchChannel && e.Key.Parameter == string(hmenum.ParameterState) {
			published <- e
		}
	})
	t.Cleanup(unsub)

	dev, ok := unit.ModelRegistry.Get("VCU0000321")
	if !ok {
		t.Fatal("the fake's switch is not in the model")
	}
	before, _ := dev.Channel(liteSwitchChannel).Parameter(hmenum.ParameterState).RawValue()
	next := before != true
	if err := fake.V().InterfaceRPC("BidCos-RF").SimulateDeviceEvent(liteSwitchChannel, "STATE", next); err != nil {
		t.Fatalf("SimulateDeviceEvent: %v", err)
	}
	select {
	case <-published:
	case <-time.After(10 * time.Second):
		t.Fatal("the device event never reached the central's bus")
	}
	if got, observed := dev.Channel(liteSwitchChannel).Parameter(hmenum.ParameterState).RawValue(); !observed || got != next {
		t.Errorf("STATE = %v (observed %v), want %v", got, observed, next)
	}
}

// TestLiteStreamEventCarriesTheBoxsTime pins that a lite central stamps a
// value with the time the box reports for its event (the stream's ts),
// through the real lite connection: the data point's last_changed_at and the
// bus event (the WebSocket push's modified_at) carry that one time. A time
// decoded from the stream carries no monotonic clock reading, which is what
// tells it apart from a stamp the daemon took itself.
func TestLiteStreamEventCarriesTheBoxsTime(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)

	published := make(chan hmevent.DataPointValueChangedEvent, 16)
	unsub := unit.EventBus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
		if e.Key.ChannelAddress == liteSwitchChannel && e.Key.Parameter == string(hmenum.ParameterState) {
			published <- e
		}
	})
	t.Cleanup(unsub)

	dev, ok := unit.ModelRegistry.Get("VCU0000321")
	if !ok {
		t.Fatal("the fake's switch is not in the model")
	}
	dp := dev.Channel(liteSwitchChannel).Parameter(hmenum.ParameterState)
	before, _ := dp.RawValue()
	if err := fake.V().InterfaceRPC("BidCos-RF").SimulateDeviceEvent(liteSwitchChannel, "STATE", before != true); err != nil {
		t.Fatalf("SimulateDeviceEvent: %v", err)
	}
	var e hmevent.DataPointValueChangedEvent
	select {
	case e = <-published:
	case <-time.After(10 * time.Second):
		t.Fatal("the device event never reached the central's bus")
	}
	at := dp.ModifiedAt()
	if strings.Contains(at.String(), " m=") {
		t.Errorf("last_changed_at %v was taken by the daemon, not read from the box's event", at)
	}
	if !e.Timestamp().Equal(at) {
		t.Errorf("value-changed event carries %v, data point %v: the push and REST disagree", e.Timestamp(), at)
	}
}

// TestLiteQuietInterfaceStaysConnected pins that a quiet interface stays
// connected on the stream's heartbeat alone: a lite interface with no device
// events must neither be reported lost nor read as dead, or recovery would
// loop on a box that is fine.
func TestLiteQuietInterfaceStaysConnected(t *testing.T) {
	fake := startFake(t, litefake.Options{HeartbeatInterval: 100 * time.Millisecond})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	entry, ok := unit.Clients.Get(adapter.WireInterfaceID("box", hmenum.InterfaceHmIPRF))
	if !ok || entry.Client == nil {
		t.Fatal("no HmIP-RF client registered")
	}
	lost := make(chan hmevent.ConnectionLostEvent, 4)
	t.Cleanup(unit.EventBus.Subscribe(func(e hmevent.ConnectionLostEvent) { lost <- e }))
	select {
	case e := <-lost:
		t.Fatalf("quiet interface reported lost: %+v", e)
	case <-time.After(2 * time.Second):
	}
	if got := entry.Client.ClientState(); got != hmenum.ClientStateConnected {
		t.Errorf("state = %v, want connected", got)
	}
	if !entry.Client.IsCallbackAlive() {
		t.Error("quiet interface reads as dead")
	}
}

// TestLiteInterfaceDownForcesUnavailable pins that an interface the box
// reports down makes its devices unavailable — the same connection loss a
// CCU outage publishes — and that they come back once it is up again.
func TestLiteInterfaceDownForcesUnavailable(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	closer := adapter.WireDeviceAvailability(unit)
	t.Cleanup(closer)
	waitLiteReady(t, unit)
	dev, ok := unit.ModelRegistry.Get("VCU0000321")
	if !ok {
		t.Fatal("the fake's BidCos-RF switch is not in the model")
	}
	if err := fake.SetInterfaceDown("BidCos-RF", true); err != nil {
		t.Fatalf("SetInterfaceDown: %v", err)
	}
	waitFor(t, 15*time.Second, "the BidCos-RF devices to turn unavailable", func() bool {
		return !dev.AvailabilityInfo().IsReachable
	})
	if err := fake.SetInterfaceDown("BidCos-RF", false); err != nil {
		t.Fatalf("SetInterfaceDown: %v", err)
	}
	waitFor(t, 60*time.Second, "the BidCos-RF devices to recover", func() bool {
		return dev.AvailabilityInfo().IsReachable
	})
}

// TestLiteResyncTriggersReseed pins that a window in which the stream may
// have missed events is reseeded: after a dropped stream whose resume
// position the box no longer holds, the central reads its values again
// through the current generation's pipeline.
func TestLiteResyncTriggersReseed(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	stateReads := func() int {
		n := 0
		for _, c := range fake.Calls() {
			if c.Path == "/api/rpc/v1/state" {
				n++
			}
		}
		return n
	}
	// The seed of the bring-up happens before the ready latch; let the
	// stream settle, then take the baseline.
	time.Sleep(300 * time.Millisecond)
	base := stateReads()
	fake.ForceGap()
	fake.DropStreams()
	waitFor(t, 20*time.Second, "a reseed after the resync", func() bool { return stateReads() > base })
}

// TestLiteHotplugFetchesDescriptionsForUnknownAddresses pins hot-plug on a
// lite central: the stream announces only the new device's address, and
// the central reads the descriptions through the proxy and materialises
// the device.
//
// The new-device hold is switched off: this pin is about the fetch path,
// and with the hold on (the default) the fetched descriptions are parked
// rather than built. The hold on a lite central is covered end to end in
// tests/e2e/device_onboarding_test.go.
func TestLiteHotplugFetchesDescriptionsForUnknownAddresses(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentralWith(t, fake, litefake.DefaultToken,
		config.CentralBehavior{DelayNewDeviceCreation: new(false)})
	waitLiteReady(t, unit)
	before := len(unit.ModelRegistry.List())
	if err := fake.V().InterfaceRPC("HmIP-RF").AddDevices(context.Background(), []string{"HmIP-PS"}); err != nil {
		t.Fatalf("AddDevices: %v", err)
	}
	waitFor(t, 20*time.Second, "the hot-plugged device in the model", func() bool {
		for _, d := range unit.ModelRegistry.List() {
			if strings.EqualFold(d.Model, "HmIP-PS") {
				return true
			}
		}
		return false
	})
	if after := len(unit.ModelRegistry.List()); after <= before {
		t.Errorf("model grew from %d to %d devices", before, after)
	}
}

// liteListDevicesCalls counts the listDevices calls the daemon has sent
// through the box's XML-RPC proxy.
func liteListDevicesCalls(fake *litefake.Fake) int {
	n := 0
	calls := fake.Calls()
	for i := range calls {
		for _, m := range calls[i].RPCMethods {
			if m == "listDevices" {
				n++
			}
		}
	}
	return n
}

// settledListDevicesCalls returns the listDevices count once it has stood
// still for a second. A lite central is ready before its bring-up has
// gone quiet: the reconciliation that covers the gap between the first
// inventory and the stream's hello reads the device list once more, and a
// test that counted from readiness would take that read for its own
// cause's.
func settledListDevicesCalls(t *testing.T, fake *litefake.Fake) int {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	last, since := liteListDevicesCalls(fake), time.Now()
	for time.Since(since) < time.Second {
		if time.Now().After(deadline) {
			t.Fatalf("the listDevices calls never settled; last count %d", last)
		}
		time.Sleep(50 * time.Millisecond)
		if n := liteListDevicesCalls(fake); n != last {
			last, since = n, time.Now()
		}
	}
	return last
}

// TestLiteStreamPassesTheUpdateDeviceHint pins that an updateDevice
// message is handled by the hint the interface sent, as an XML-RPC
// callback is: a link change (hint 1) reads nothing back, a description
// change (hint 0) re-reads the interface's device list.
func TestLiteStreamPassesTheUpdateDeviceHint(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)

	published := make(chan struct{}, 16)
	unsub := unit.EventBus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
		if e.Key.ChannelAddress == liteSwitchChannel && e.Key.Parameter == string(hmenum.ParameterState) {
			published <- struct{}{}
		}
	})
	t.Cleanup(unsub)
	dev, ok := unit.ModelRegistry.Get("VCU0000321")
	if !ok {
		t.Fatal("the fake's switch is not in the model")
	}
	rpc := fake.V().InterfaceRPC("BidCos-RF")
	before := settledListDevicesCalls(t, fake)

	// The stream is ordered: once the value event that follows the hint-1
	// message has arrived, that message has been handled.
	rpc.UpdateDevice(t.Context(), "VCU0000321", 1)
	state, _ := dev.Channel(liteSwitchChannel).Parameter(hmenum.ParameterState).RawValue()
	if err := rpc.SimulateDeviceEvent(liteSwitchChannel, "STATE", state != true); err != nil {
		t.Fatalf("SimulateDeviceEvent: %v", err)
	}
	select {
	case <-published:
	case <-time.After(10 * time.Second):
		t.Fatal("the device event never reached the central's bus")
	}
	time.Sleep(300 * time.Millisecond) // a refresh would run in the background
	if got := liteListDevicesCalls(fake); got != before {
		t.Fatalf("listDevices calls after a link-change hint = %d, want %d: the hint was not passed on", got, before)
	}

	rpc.UpdateDevice(t.Context(), "VCU0000321", 0)
	waitFor(t, 10*time.Second, "the device list re-read after a description-change hint", func() bool {
		return liteListDevicesCalls(fake) > before
	})
}

// TestLiteStreamFirmwareMessageRefreshesDescriptions pins the consumer of
// the box's firmware message: a device whose firmware update state moved
// has its interface's device descriptions read again, where the firmware
// fields live. A burst of messages is one refresh and at most one more,
// not one per message.
func TestLiteStreamFirmwareMessageRefreshesDescriptions(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	before := settledListDevicesCalls(t, fake)

	const burst = 20
	for range burst {
		fake.PublishFirmware("BidCos-RF", "VCU0000321", "DELIVER_FIRMWARE_IMAGE")
	}
	waitFor(t, 10*time.Second, "the device list re-read after a firmware message", func() bool {
		return liteListDevicesCalls(fake) > before
	})
	time.Sleep(time.Second) // let a trailing refresh finish
	if got := liteListDevicesCalls(fake) - before; got >= burst {
		t.Errorf("listDevices calls for %d firmware messages = %d: the refreshes are not coalesced", burst, got)
	}
}

// TestLiteFirmwareMessageWhileTheInterfaceRecoversIsRefreshedOnceItIsUp
// pins the firmware message a rebooting box sends before its interface is
// back: the refresh it asks for cannot run while the interface client is
// not connected, and must run again once the client is connected, because
// the read-back after a recovery announces only devices the central does
// not know yet.
//
// The recovery itself reads the device list, so the refresh is told apart
// by the control run: one outage without a firmware message sets how many
// reads a recovery costs, and the outage with one must cost more.
func TestLiteFirmwareMessageWhileTheInterfaceRecoversIsRefreshedOnceItIsUp(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	entry, ok := unit.Clients.Get(adapter.WireInterfaceID(unit.Name(), hmenum.InterfaceBidCosRF))
	if !ok || entry.Client == nil {
		t.Fatal("no BidCos-RF interface client")
	}
	client := entry.Client

	// outage takes the interface down, optionally has the box send a
	// firmware message meanwhile, brings it back and returns how many
	// device-list reads the recovery caused once they stopped.
	outage := func(firmware bool) int {
		t.Helper()
		before := settledListDevicesCalls(t, fake)
		if err := fake.SetInterfaceDown("BidCos-RF", true); err != nil {
			t.Fatalf("SetInterfaceDown: %v", err)
		}
		waitFor(t, 15*time.Second, "the BidCos-RF client to leave connected", func() bool {
			return !client.IsConnected()
		})
		if firmware {
			fake.PublishFirmware("BidCos-RF", "VCU0000321", "DELIVER_FIRMWARE_IMAGE")
			time.Sleep(500 * time.Millisecond) // the refresh has failed by now
		}
		if err := fake.SetInterfaceDown("BidCos-RF", false); err != nil {
			t.Fatalf("SetInterfaceDown: %v", err)
		}
		waitFor(t, 60*time.Second, "the BidCos-RF client to be connected again", func() bool {
			return client.IsConnected()
		})
		return settledListDevicesCalls(t, fake) - before
	}

	control := outage(false)
	withFirmware := outage(true)
	if withFirmware <= control {
		t.Errorf("an outage with a firmware message read the device list %d times, one without %d: the refresh did not run once the interface was up",
			withFirmware, control)
	}
}

// TestLiteReconnectPrunesADeviceRemovedWhileTheStreamWasDown pins the
// read-back after a stream gap: a device the box dropped while no stream
// was attached sends no deleteDevices the central could have seen, so the
// central deletes it from the listing it reads once the stream is back.
//
// The gap is built from the box's own knobs: the token is revoked so the
// stream ends and cannot reattach, the device is removed (its
// deleteDevices lands on a ring nobody reads), the ring is emptied so the
// resume answers a gap, and only then does the token come back. A second
// device is added first, because an interface that lists nothing is read
// as not loaded yet and prunes nothing.
func TestLiteReconnectPrunesADeviceRemovedWhileTheStreamWasDown(t *testing.T) {
	fake := startFake(t, litefake.Options{HeartbeatInterval: 100 * time.Millisecond})
	unit := startLiteCentralWith(t, fake, litefake.DefaultToken,
		config.CentralBehavior{DelayNewDeviceCreation: new(false)})
	waitLiteReady(t, unit)
	rpc := fake.V().InterfaceRPC("HmIP-RF")
	var gone string
	for _, d := range unit.ModelRegistry.List() {
		if d.Interface == hmenum.InterfaceHmIPRF {
			gone = d.Address
		}
	}
	if gone == "" {
		t.Fatal("no HmIP-RF device in the model")
	}
	if err := rpc.AddDevices(t.Context(), []string{"HmIP-PS"}); err != nil {
		t.Fatalf("AddDevices: %v", err)
	}
	waitFor(t, 20*time.Second, "the added device in the model", func() bool {
		for _, d := range unit.ModelRegistry.List() {
			if strings.EqualFold(d.Model, "HmIP-PS") {
				return true
			}
		}
		return false
	})
	time.Sleep(300 * time.Millisecond) // let the stream settle

	fake.SetTokens(map[string][]string{})
	waitFor(t, 10*time.Second, "the stream to end", func() bool { return fake.OpenStreams() == 0 })
	rpc.DeleteDevice(t.Context(), gone, 0)
	fake.ForceGap()
	if _, ok := unit.ModelRegistry.Get(gone); !ok {
		t.Fatal("the central dropped the device while the stream was down: the gap is not silent")
	}
	fake.SetTokens(map[string][]string{litefake.DefaultToken: {"*"}})

	waitFor(t, 30*time.Second, "the removed device to leave the central", func() bool {
		_, ok := unit.ModelRegistry.Get(gone)
		return !ok
	})
}
