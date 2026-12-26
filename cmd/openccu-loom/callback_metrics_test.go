// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/receiver"
	"sukramj.dev/go-hmrpc/value"
	"sukramj.dev/go-hmrpc/xmlrpc"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// callbackStubHandlers is a minimal [callback.Handler] so a callback can be
// dispatched end-to-end without a CCU or a loaded model.
type callbackStubHandlers struct{}

func (callbackStubHandlers) Event(context.Context, string, string, string, value.Value) error {
	return nil
}

func (callbackStubHandlers) NewDevices(context.Context, string, []value.Value) error { return nil }

func (callbackStubHandlers) DeleteDevices(context.Context, string, []string) error { return nil }

func (callbackStubHandlers) UpdateDevice(context.Context, string, string, int) error { return nil }

func (callbackStubHandlers) ReplaceDevice(context.Context, string, string, string) error { return nil }

func (callbackStubHandlers) ReaddedDevice(context.Context, string, []string) error { return nil }
func (callbackStubHandlers) FirmwareUpdateStatusChanged(context.Context, string, string, int) error {
	return nil
}

func (callbackStubHandlers) ListDevices(context.Context, string) ([]value.Value, error) {
	return value.Array{}, nil
}
func (callbackStubHandlers) Error(context.Context, string, int, string) {}

// TestCallbackMetricsReachTheCentralsAggregator pins the metrics wiring by
// its effect: the listener is stood up through the production wiring
// function, a real XML-RPC callback is delivered over the socket, and the
// number is read back through the aggregator the diagnostics dump renders.
// Nothing in the test writes to an observer — a test that did would stay
// green while no callback in a running daemon was ever measured, which is
// exactly the state this wiring replaced.
func TestCallbackMetricsReachTheCentralsAggregator(t *testing.T) {
	cfg := config.Default()
	cfg.Callback.Host = "127.0.0.1"
	cfg.Callback.Port = 0
	cfg.Callback.PortRange = ""
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-alpha", Host: "127.0.0.1"}}
	reg := buildTestRegistry(t, "ccu-alpha")
	logger := slog.New(slog.DiscardHandler)

	// Production wiring: this is what attaches an aggregator (and with it
	// the observer) to every central.
	seedCentralHealthAndMetrics(reg, cfg, nil, logger)

	ctx := t.Context()
	cfg.Callback.BinPort = 0
	cb := bindTestCallbackReceiver(t, cfg)
	if cb.recv == nil {
		t.Fatal("callback listener did not bind")
	}
	// The adapter registers every central route with the observer
	// ForCentral hands out (pinned there); this is that registration.
	if err := cb.recv.Register("ccu-alpha", callbackStubHandlers{},
		receiver.WithObserver(newCallbackMetrics(reg).ForCentral("ccu-alpha"))); err != nil {
		t.Fatalf("Register: %v", err)
	}

	client, err := xmlrpc.NewClient(
		"http://"+cb.recv.XMLRPCAddr().String()+"/RPC2/ccu-alpha",
		xmlrpc.WithInterface("HmIP-RF"),
	)
	if err != nil {
		t.Fatalf("xmlrpc.NewClient: %v", err)
	}
	if _, err := client.Call(
		ctx, "event",
		value.String("ccu-alpha-HmIP-RF"),
		value.String("ABC0000001:1"),
		value.String("STATE"),
		value.Bool(true),
	); err != nil {
		t.Fatalf("callback call: %v", err)
	}

	unit, ok := reg.Get("ccu-alpha")
	if !ok || unit.Aggregator == nil {
		t.Fatal("central has no aggregator after the production seeding ran")
	}
	// The observation happens on the server goroutine after the response is
	// written, so poll rather than read once.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := unit.Aggregator.RPCServer(); got.TotalRequests > 0 {
			if got.TotalErrors != 0 {
				t.Errorf("a successful callback must not count as an error: %+v", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("callback was never counted: %+v", unit.Aggregator.RPCServer())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestCallbackMetricsChargeEachCentralItsOwnCallbacks pins the scope of the
// sink: an observation is charged to the central the route was registered
// for, by name. With routing keys mapped back to centrals, a central whose
// name was a dash-prefix of another's (`ccu` and `ccu-2`) was charged every
// CUxD callback of its neighbour.
func TestCallbackMetricsChargeEachCentralItsOwnCallbacks(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu", "ccu-2")
	cfg := config.Default()
	cfg.Centrals = []config.CentralConfig{
		{Name: "ccu", Host: "127.0.0.1"},
		{Name: "ccu-2", Host: "127.0.0.1"},
	}
	seedCentralHealthAndMetrics(reg, cfg, nil, slog.New(slog.DiscardHandler))
	m := newCallbackMetrics(reg)

	obs := m.ForCentral("ccu-2")
	obs.CallbackStarted("loom-ccu-2-CUxD", "event")
	obs.CallbackFinished("loom-ccu-2-CUxD", "event", time.Millisecond, errors.New("fault"))

	for name, want := range map[string]int{"ccu": 0, "ccu-2": 1} {
		u, ok := reg.Get(name)
		if !ok || u.Aggregator == nil {
			t.Fatalf("%s has no aggregator after the production seeding ran", name)
		}
		got := u.Aggregator.RPCServer()
		if got.TotalRequests != want || got.TotalErrors != want {
			t.Errorf("%s: %d requests, %d errors; want %d of each", name, got.TotalRequests, got.TotalErrors, want)
		}
	}
}

// TestCallbackMetricsDropCallbacksOfAnUnknownCentral pins that a callback
// for a central the registry does not hold is counted nowhere rather than
// charged to a neighbour.
func TestCallbackMetricsDropCallbacksOfAnUnknownCentral(t *testing.T) {
	t.Parallel()
	m := newCallbackMetrics(buildTestRegistry(t, "ccu"))
	obs := m.ForCentral("ccu-gone")
	obs.CallbackStarted("ccu-gone", "event")
	obs.CallbackFinished("ccu-gone", "event", time.Millisecond, nil)
	if n := len(m.inFlight); n != 0 {
		t.Errorf("in-flight bookkeeping holds %d entries for an unknown central, want 0", n)
	}
}
