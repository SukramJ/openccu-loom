// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"log/slog"
	"testing"
)

func testLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func newWiringWithBridge(t *testing.T) (*Wiring, *Bridge) {
	t.Helper()
	client := NewNoopClient()
	b := NewBridge(BridgeConfig{Base: "test", CentralName: "ccu1", RawEnabled: true}, client)
	w := NewWiring(b, testLogger())
	return w, b
}

// TestWiringSwapBridge_Atomic verifies that SwapBridge atomically replaces
// the internal bridge and returns the previous one.
func TestWiringSwapBridge_Atomic(t *testing.T) {
	t.Parallel()
	client := NewNoopClient()
	bridgeA := NewBridge(BridgeConfig{Base: "a", CentralName: "ccu1"}, client)
	bridgeB := NewBridge(BridgeConfig{Base: "b", CentralName: "ccu1"}, client)

	w := NewWiring(bridgeA, testLogger())
	prev := w.SwapBridge(bridgeB)

	if prev != bridgeA {
		t.Fatalf("SwapBridge returned wrong previous bridge: got %p want %p", prev, bridgeA)
	}
	if w.Bridge() != bridgeB {
		t.Fatalf("Bridge() after swap: got %p want %p", w.Bridge(), bridgeB)
	}
}

// TestWiringSwapBridge_NilBridgePublishIsNoop verifies that publishing
// through a Wiring whose bridge has been swapped to nil does not panic.
func TestWiringSwapBridge_NilBridgePublishIsNoop(t *testing.T) {
	t.Parallel()
	w, _ := newWiringWithBridge(t)
	w.SwapBridge(nil)

	// Must not panic.
	w.Publish(context.Background(), Event{})
}
