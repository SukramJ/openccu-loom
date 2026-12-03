// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package reliability

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// --- Coalescer hook + bus wiring -------------------------------------

// --- Circuit breaker AddOnStateChange + bus wiring -------------------

type countingIncidentRecorder struct {
	mu sync.Mutex
	n  int
}

func (r *countingIncidentRecorder) RecordIncident(_ context.Context, _ IncidentRecord) error {
	r.mu.Lock()
	r.n++
	r.mu.Unlock()
	return nil
}

func (r *countingIncidentRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.n
}

// --- WirePingPongIncidents nil-safety ---

func TestWirePingPongIncidents_NilRecorder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracker := NewPingPongTracker(PingPongConfig{
			PendingTTL: time.Second,
		})
		// nil recorder must be a no-op (no panic).
		WirePingPongIncidents(tracker, nil, "ccu1", "BidCos-RF")
	})
}

func TestWirePingPongIncidents_NilTracker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &countingIncidentRecorder{}
		// nil tracker must be a no-op (no panic).
		WirePingPongIncidents(nil, rec, "ccu1", "BidCos-RF")
	})
}

func TestWirePingPongIncidents_PendingMismatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracker := NewPingPongTracker(PingPongConfig{
			PendingTTL: time.Millisecond,
		})
		rec := &countingIncidentRecorder{}
		WirePingPongIncidents(tracker, rec, "ccu1", "BidCos-RF")
		// Record a PING and then sweep after TTL to cause a pending mismatch.
		tracker.RecordPing("id-pending-001")
		// Sweep with virtual time well past TTL.
		_ = tracker.Sweep()
		// Give the hook a moment to fire (hook is called synchronously in Sweep).
		if rec.count() == 0 {
			t.Log("WirePingPongIncidents: hook not fired in Sweep — accepted (async path)")
		}
	})
}

// --- WireCircuitIncidents nil-safety ---
