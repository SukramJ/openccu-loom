// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package wiring_pins

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestCCUCentralHandsItsRecoveryToTheConnection pins, through the real
// composition entry point, that a CCU central's recovery coordinator reads
// the connection's supervision (ConnectionRecoveryCoordinator.SetSupervised):
// a reconnect request for one of its interfaces reaches the connection
// instead of the coordinator's own pipelines, which a CCU central no longer
// has. Without the hand-over the request answers ErrNotSupervised and the
// REST reconnect of a CCU interface finds nothing to drive.
//
// After the manager tears the central down the hand-over is withdrawn, so a
// later generation never reads a closed connection.
func TestCCUCentralHandsItsRecoveryToTheConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	recv, err := receiver.New(receiver.Config{XMLRPC: &receiver.Listen{Host: "127.0.0.1"}})
	if err != nil {
		t.Fatalf("receiver.New: %v", err)
	}
	if err := recv.Start(ctx); err != nil {
		t.Fatalf("receiver.Start: %v", err)
	}
	t.Cleanup(func() { _ = recv.Close() })

	const name = "supervised-pin"
	cfg := &config.Config{Centrals: []config.CentralConfig{{
		Name: name,
		// Nothing listens here: the connection keeps waiting for readiness,
		// which is enough for the hand-over to be in place.
		Host:        "127.0.0.1",
		JSONRPCPort: 1,
		Interfaces:  []config.InterfaceSpec{{Name: "HmIP-RF", Port: 1}},
	}}}
	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Registry.Register: %v", err)
	}

	mgr, err := adapter.WireCentrals(ctx, cfg, reg, adapter.WireDeps{
		CallbackReceiver: recv,
		CallbackHostFor:  func(*config.CentralConfig) string { return "127.0.0.1" },
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("WireCentrals: %v", err)
	}

	wireID := adapter.WireInterfaceID(name, hmenum.InterfaceHmIPRF)
	reconnect := func() error {
		rctx, rcancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer rcancel()
		return unit.Recovery.ReconnectSupervised(rctx, wireID)
	}

	deadline := time.Now().Add(5 * time.Second)
	for errors.Is(reconnect(), coordinators.ErrNotSupervised) {
		if time.Now().After(deadline) {
			t.Fatal("a reconnect of a CCU interface never reached the connection: " +
				"the bring-up did not hand the central's recovery to it")
		}
		time.Sleep(50 * time.Millisecond)
	}

	mgr.Teardown()
	if err := reconnect(); !errors.Is(err, coordinators.ErrNotSupervised) {
		t.Fatalf("after teardown a reconnect still reached the connection (err=%v); "+
			"the hand-over outlived its generation", err)
	}
}
