// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// newTwoWritePermitClient builds a client over a reliability stack whose
// write pool admits two calls at once, so two writes parked on the wire do
// not wait for each other's permit.
func newTwoWritePermitClient(fn CallerFunc) (*InterfaceClient, error) {
	p := fastPolicy()
	p.Throttle.Write.MaxInFlight = 2
	caller, rel := guardedCaller(fn, rpcrel.WithPolicy(p))
	return New(Config{
		CentralName: "c",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Supervision: stackSupervision{rel},
	})
}

// TestBackendCallerPriorityIsNonCritical guards the zero-value trap: the
// backend wire path must not run at CommandPriorityCritical (the enum's zero
// value), because Critical bypasses the throttle's bounded queue + pacing.
// The wiring passes CommandPriorityLow explicitly; a bare 0 would silently
// disable the throttle for every read and write.
func TestBackendCallerPriorityIsNonCritical(t *testing.T) {
	t.Parallel()
	bc := NewBackendCaller(nil, hmenum.CommandPriorityLow)
	if bc.Priority() != hmenum.CommandPriorityLow {
		t.Fatalf("priority = %v, want Low", bc.Priority())
	}
	if bc.Priority() == hmenum.CommandPriorityCritical {
		t.Fatal("backend wire path must not default to Critical (bypasses throttle)")
	}
}

// TestBackendCallerDifferentValuesBothReachWire drives two concurrent setValue
// calls with different values through the full BackendCaller → InterfaceClient
// → reliability stack path and asserts BOTH values reach the transport. The transport
// blocks on a two-arrival barrier: if the two writes were coalesced only one
// arrival would occur and the barrier would never open (ctx timeout), so the
// test fails if the follower's write is dropped.
func TestBackendCallerDifferentValuesBothReachWire(t *testing.T) {
	t.Parallel()

	var arrived atomic.Int32
	var seen sync.Map // wire value -> struct{}
	barrier := make(chan struct{})
	caller := CallerFunc(func(ctx context.Context, method string, params []any) (any, error) {
		if method == "setValue" && len(params) >= 3 {
			seen.Store(params[2], struct{}{})
		}
		if arrived.Add(1) == 2 {
			close(barrier)
		}
		select {
		case <-barrier:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, nil
	})

	// Write pool must admit both writes concurrently for the barrier to open.
	ic, err := newTwoWritePermitClient(caller)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	bc := NewBackendCaller(ic, hmenum.CommandPriorityCritical)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = bc.Call(ctx, "setValue", "VCU0000001:1", "LEVEL", 0.3) }()
	go func() { defer wg.Done(); _, _ = bc.Call(ctx, "setValue", "VCU0000001:1", "LEVEL", 0.7) }()
	wg.Wait()

	if n := arrived.Load(); n != 2 {
		t.Fatalf("wire calls = %d, want 2 (writes were coalesced — follower lost)", n)
	}
	if _, ok := seen.Load(0.3); !ok {
		t.Error("value 0.3 never reached the wire")
	}
	if _, ok := seen.Load(0.7); !ok {
		t.Error("value 0.7 never reached the wire")
	}
}

// TestBackendCallerCriticalWriteDoesNotAttachToLowPriorityLeader drives the
// alarm case: a Low-priority write of ACOUSTIC_ALARM_ACTIVE=false is already
// in flight and stalled on the wire when the alarm engine issues the same
// write at Critical. A coalesce follower never runs its own function, so if
// the two share a key the Critical command inherits the Low leader's throttle
// slot, backoff and breaker verdict instead of taking the Critical bypasses.
// The transport blocks until two calls have arrived, so a coalesced follower
// deadlocks the barrier and the arrival count stays at 1.
func TestBackendCallerCriticalWriteDoesNotAttachToLowPriorityLeader(t *testing.T) {
	t.Parallel()

	const addr, param = "VCU0000001:1", "ACOUSTIC_ALARM_ACTIVE"

	var arrived atomic.Int32
	leaderInFlight := make(chan struct{})
	barrier := make(chan struct{})
	caller := CallerFunc(func(ctx context.Context, _ string, _ []any) (any, error) {
		if n := arrived.Add(1); n == 1 {
			close(leaderInFlight)
		} else if n == 2 {
			close(barrier)
		}
		select {
		case <-barrier:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, nil
	})

	ic, err := newTwoWritePermitClient(caller)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	bc := NewBackendCaller(ic, hmenum.CommandPriorityLow)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Go(func() {
		_, _ = bc.CallAt(ctx, hmenum.CommandPriorityLow, "setValue", addr, param, false)
	})

	select {
	case <-leaderInFlight:
	case <-ctx.Done():
		t.Fatal("low-priority leader never reached the transport")
	}

	wg.Go(func() {
		_, _ = bc.CallAt(ctx, hmenum.CommandPriorityCritical, "setValue", addr, param, false)
	})
	wg.Wait()

	if n := arrived.Load(); n != 2 {
		t.Fatalf("wire calls = %d, want 2 — the Critical write coalesced onto the Low leader", n)
	}
}
