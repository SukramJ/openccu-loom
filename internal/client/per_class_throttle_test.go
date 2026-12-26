// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

// Tests for the per-class throttle routing behind InterfaceClient.Call: the
// reliability stack keeps one throttle for reads, one for writes and one for
// control calls, so a full pool of one class never stalls another. Each test
// parks a call on the wire to hold a pool and asserts what a second call of
// each class does.

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// holderAddress marks the calls that park on the wire to hold their pool.
const holderAddress = "HOLDER:1"

// perClassHarness is a client over a reliability stack whose read, write and
// control pools each admit one call, and a transport that parks every call
// addressed to holderAddress until the test ends.
type perClassHarness struct {
	ic      *InterfaceClient
	rel     *rpcrel.Caller
	through atomic.Int64 // calls that reached the transport and returned
}

func newPerClassHarness(t *testing.T) *perClassHarness {
	t.Helper()
	h := &perClassHarness{}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	p := fastPolicy()
	p.Retry.MaxAttempts = 1
	p.Throttle.Read = rpcrel.ThrottleConfig{MaxInFlight: 1}
	p.Throttle.Write = rpcrel.ThrottleConfig{MaxInFlight: 1}
	p.Throttle.Control = rpcrel.ThrottleConfig{MaxInFlight: 1}
	caller, rel := guardedCaller(func(ctx context.Context, _ string, params []any) (any, error) {
		if len(params) > 0 && params[0] == holderAddress {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return "ok", nil
		}
		h.through.Add(1)
		return "ok", nil
	}, rpcrel.WithPolicy(p))
	ic, err := New(Config{
		CentralName: "test-central",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Supervision: stackSupervision{rel},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(ic.Close)
	h.ic, h.rel = ic, rel
	return h
}

// hold parks one call of method on the wire and waits until it holds its
// pool's only permit.
func (h *perClassHarness) hold(t *testing.T, method string, inFlight func(rpcrel.Stats) int) {
	t.Helper()
	go func() {
		_, _ = h.ic.Call(context.Background(), method, []any{holderAddress, "STATE", true}, hmenum.CommandPriorityLow)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for inFlight(h.rel.Stats()) != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("%s never took its pool's permit", method)
		}
		time.Sleep(time.Millisecond)
	}
}

func readInFlight(s rpcrel.Stats) int  { return s.Read.InFlight }
func writeInFlight(s rpcrel.Stats) int { return s.Write.InFlight }

// TestPerClassThrottleReadDoesNotBlockWrite verifies that a full read pool
// does not block a concurrent write call, because writes use their own
// independent pool.
func TestPerClassThrottleReadDoesNotBlockWrite(t *testing.T) {
	t.Parallel()
	h := newPerClassHarness(t)
	h.hold(t, "getValue", readInFlight)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := h.ic.Call(ctx, "setValue", []any{"OTHER:1", "STATE", true}, hmenum.CommandPriorityLow); err != nil {
		t.Fatalf("Call(setValue) blocked or errored unexpectedly: %v", err)
	}
	if n := h.through.Load(); n != 1 {
		t.Errorf("caller invocations = %d, want 1", n)
	}
}

// TestPerClassThrottleReadBlockedByOwnPool verifies that a read call is
// blocked when the read pool is full, and returns a context-deadline error
// when the context expires.
func TestPerClassThrottleReadBlockedByOwnPool(t *testing.T) {
	t.Parallel()
	h := newPerClassHarness(t)
	h.hold(t, "getValue", readInFlight)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := h.ic.Call(ctx, "getValue", []any{"OTHER:1", "STATE"}, hmenum.CommandPriorityLow)
	if err == nil {
		t.Fatal("Call(getValue) expected to block and return an error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Errorf("expected context deadline/cancelled error, got: %v", err)
	}
	if n := h.through.Load(); n != 0 {
		t.Errorf("caller invocations = %d, want 0 (the read must wait for its pool)", n)
	}
}

// TestPerClassThrottleControlMethodGoesToControlPool verifies that control
// methods (e.g. "ping") use the control pool and are not blocked by full
// read and write pools.
func TestPerClassThrottleControlMethodGoesToControlPool(t *testing.T) {
	t.Parallel()
	h := newPerClassHarness(t)
	h.hold(t, "getValue", readInFlight)
	h.hold(t, "setValue", writeInFlight)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := h.ic.Call(ctx, "ping", []any{"OTHER"}, hmenum.CommandPriorityLow); err != nil {
		t.Fatalf("Call(ping) blocked or errored unexpectedly: %v", err)
	}
	if n := h.through.Load(); n != 1 {
		t.Errorf("caller invocations = %d, want 1", n)
	}
}

// TestPerClassThrottleCloseIsIdempotent verifies that closing a client twice
// does not panic, and that a subsequent Call returns an error.
func TestPerClassThrottleCloseIsIdempotent(t *testing.T) {
	t.Parallel()
	h := newPerClassHarness(t)
	h.ic.Close()
	h.ic.Close()
	if _, err := h.ic.Call(context.Background(), "getValue", nil, hmenum.CommandPriorityCritical); err == nil {
		t.Fatal("Call after Close returned nil error, expected an error")
	}
}
