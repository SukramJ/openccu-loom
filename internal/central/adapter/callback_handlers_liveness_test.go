// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"strings"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// connectedClient builds an InterfaceClient in the CONNECTED state.
func connectedClient(t *testing.T, centralName, iface string) *client.InterfaceClient {
	t.Helper()
	ic, err := client.New(client.Config{
		Supervision: testSupervision{},
		CentralName: centralName,
		Interface:   hmenum.Interface(iface),
		Caller: client.CallerFunc(func(_ context.Context, _ string, _ []any) (any, error) {
			return nil, nil
		}),
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	ic.SetState(hmenum.ClientStateConnected)
	return ic
}

// TestEventStampsCallbackLiveness pins that CallbackHandlers.Event refreshes
// the InterfaceClient's last-callback timestamp for every inbound event, the
// value the client's state payload reports as its last callback.
//
// Mirrors the reference event-coordinator data_point_event flow, which calls
// set_last_event_seen_for_interface for every inbound callback.
func TestEventStampsCallbackLiveness(t *testing.T) {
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
	ic := connectedClient(t, "ccu-01", "HmIP-RF")
	if err := c.Clients.Register(&coordinators.ClientEntry{
		InterfaceID: "HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
		Client:      ic,
	}); err != nil {
		t.Fatalf("register client: %v", err)
	}

	// Precondition: no callback observed yet.
	if !ic.LastCallbackAt().IsZero() {
		t.Fatalf("precondition: LastCallbackAt should be zero before any event")
	}

	h := NewCallbackHandlers(c, nil)
	before := time.Now()
	if err := h.Event(context.Background(), "HmIP-RF", "0001ABCD:1", "STATE", value.Bool(true)); err != nil {
		t.Fatalf("Event: %v", err)
	}

	last := ic.LastCallbackAt()
	if last.IsZero() {
		t.Fatal("CallbackHandlers.Event must stamp the client's callback-liveness " +
			"timestamp (NotifyCallback) for every inbound event")
	}
	if last.Before(before) {
		t.Fatalf("LastCallbackAt %v is older than the event time %v", last, before)
	}
}

// TestEventStampsCallbackLivenessForUnmirroredDevice verifies that an event
// for a device the daemon does not mirror still refreshes the liveness
// timestamp. The CCU emits callbacks on pseudo/unmirrored addresses; the
// stamp runs before the device-existence guard so they count too.
func TestEventStampsCallbackLivenessForUnmirroredDevice(t *testing.T) {
	t.Parallel()

	c := newTestCentralNamed(t, "ccu-01")
	ic := connectedClient(t, "ccu-01", "HmIP-RF")
	if err := c.Clients.Register(&coordinators.ClientEntry{
		InterfaceID: "HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
		Client:      ic,
	}); err != nil {
		t.Fatalf("register client: %v", err)
	}

	h := NewCallbackHandlers(c, nil)
	if err := h.Event(context.Background(), "HmIP-RF", "UNKNOWN:1", "STATE", value.Bool(true)); err != nil {
		t.Fatalf("Event for unmirrored device must not error: %v", err)
	}
	if ic.LastCallbackAt().IsZero() {
		t.Fatal("liveness must be stamped before the device-existence guard")
	}
}

// TestEventForUnregisteredInterfaceLeavesNoEventClock pins that a callback
// naming an interface this central never registered creates no
// per-interface state.
//
// The XML-RPC callback listener takes no authentication and its source-IP
// allow-list is off by default, and the event clocks are only reset when the
// central is torn down: any host on the LAN could otherwise post events with
// fresh (and multi-megabyte) interface_ids on an unmirrored address and grow
// the daemon's live heap until it is killed.
func TestEventForUnregisteredInterfaceLeavesNoEventClock(t *testing.T) {
	t.Parallel()

	c := newTestCentralNamed(t, "ccu-01")
	ic := connectedClient(t, "ccu-01", "HmIP-RF")
	if err := c.Clients.Register(&coordinators.ClientEntry{
		InterfaceID: "HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
		Client:      ic,
	}); err != nil {
		t.Fatalf("register client: %v", err)
	}

	h := NewCallbackHandlers(c, nil)
	fabricated := strings.Repeat("A", 4096)
	if err := h.Event(context.Background(), fabricated, "CENTRAL", "UNREACH",
		value.Bool(true)); err != nil {
		t.Fatalf("Event for an unregistered interface must not error: %v", err)
	}
	if _, observed := c.Events.LastEventMonotonicForInterface(fabricated); observed {
		t.Fatal("an event naming an interface no client registered under must not create " +
			"an event-clock entry — the map is only cleared on teardown, so every " +
			"fabricated id is retained for the lifetime of the daemon")
	}
}

// TestNoteAliveStampsOnlyRegisteredClients pins the heartbeat seam an event
// source without per-event traffic relies on: NoteAlive keeps a quiet
// interface's callback liveness fresh, and it never stamps an interface the
// central did not bring up (an unregistered id reports false and creates no
// client state).
func TestNoteAliveStampsOnlyRegisteredClients(t *testing.T) {
	t.Parallel()

	reg, _ := registryWithDevice(t)
	c := reg.List()[0]
	ic := connectedClient(t, "ccu-01", "HmIP-RF")
	if err := c.Clients.Register(&coordinators.ClientEntry{
		InterfaceID: "HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
		Client:      ic,
	}); err != nil {
		t.Fatalf("register client: %v", err)
	}
	h := NewCallbackHandlers(c, nil)

	if h.NoteAlive("BidCos-RF") {
		t.Error("NoteAlive reported an interface the central never registered")
	}
	if !ic.LastCallbackAt().IsZero() {
		t.Fatal("an unregistered interface's heartbeat stamped a registered client")
	}

	before := time.Now()
	if !h.NoteAlive("HmIP-RF") {
		t.Fatal("NoteAlive did not recognise the registered interface")
	}
	last := ic.LastCallbackAt()
	if last.IsZero() || last.Before(before) {
		t.Fatalf("LastCallbackAt = %v after NoteAlive at %v; the heartbeat did not stamp liveness", last, before)
	}
	if !ic.IsCallbackAlive() {
		t.Fatal("IsCallbackAlive must be true right after a heartbeat")
	}
}
