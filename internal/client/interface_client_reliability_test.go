// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Tests for the reliability composition order behind InterfaceClient.Call:
// the circuit breaker is consulted BEFORE a throttle permit is taken (an OPEN
// breaker sheds load instead of queueing), and the throttle permit is acquired
// per wire-attempt and released before each retry backoff (a backing-off
// command does not hold the pool permit hostage).

package client

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// TestOpenCircuitShedsWithoutAcquiringThrottle verifies that when the circuit
// breaker is OPEN, a non-critical Call returns ErrCircuitBreakerOpen
// immediately WITHOUT waiting on a fully-held throttle. A call that took its
// permit before asking the breaker would block behind the held permit and
// time out instead of failing fast. Critical-priority calls are the
// deliberate exception: they probe an OPEN circuit once (alarm stop path,
// S5) — covered by TestACriticalWriteIsAttemptedWhileTheBreakerIsOpen.
func TestOpenCircuitShedsWithoutAcquiringThrottle(t *testing.T) {
	t.Parallel()

	held := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var shed atomic.Int32
	p := fastPolicy()
	p.Breaker.FailureThreshold = 1
	p.Breaker.OpenTimeout = time.Hour // stay OPEN for the test
	caller, rel := guardedCaller(func(_ context.Context, _ string, params []any) (any, error) {
		if len(params) > 0 && params[0] == "HOLDER:1" {
			close(held)
			<-release
			return "ok", nil
		}
		shed.Add(1)
		return "ok", nil
	}, rpcrel.WithPolicy(p))
	ic, err := New(Config{
		CentralName: "c",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Supervision: stackSupervision{rel},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Fully occupy the read pool (one permit) with a read parked on the
	// wire: any further read that asked the throttle first would block.
	go func() {
		_, _ = ic.Call(context.Background(), "getValue", []any{"HOLDER:1", "LEVEL"}, hmenum.CommandPriorityLow)
	}()
	<-held

	// Trip the breaker beside the client.
	_ = rel.Breaker().Do(context.Background(), rpcrel.PriorityLow, func(context.Context) error {
		return hmerr.ErrNoConnection
	})
	if got := ic.CircuitState(); got != hmenum.CircuitStateOpen {
		t.Fatalf("circuit state = %v, want OPEN", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, callErr := ic.Call(ctx, "getValue", []any{"OTHER:1", "LEVEL"}, hmenum.CommandPriorityHigh)
	elapsed := time.Since(start)

	if !errors.Is(callErr, hmerr.ErrCircuitBreakerOpen) {
		t.Fatalf("Call error = %v, want ErrCircuitBreakerOpen (load shed before throttle)", callErr)
	}
	if n := shed.Load(); n != 0 {
		t.Errorf("transport invoked %d times, want 0 (call must be shed)", n)
	}
	if elapsed >= 200*time.Millisecond {
		t.Errorf("Call took %v — it blocked on the held throttle instead of shedding fast", elapsed)
	}
}

// TestBackingOffWriteReleasesThrottlePermit verifies that a command in retry
// backoff does NOT hold its throttle permit across the backoff sleep, so an
// independent call in the same pool can proceed. A permit held around the
// whole retry chain would block every other write for the entire
// (potentially tens-of-seconds) backoff window.
func TestBackingOffWriteReleasesThrottlePermit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// One write permit: the backing-off write and the independent one
		// contend for it, so a permit held across backoff would visibly
		// block the second write.
		p := rpcrel.DefaultPolicy()
		p.Retry.MaxAttempts = 4
		p.Retry.Initial = time.Second
		p.Retry.Max = 8 * time.Second
		p.Retry.Multiplier = 2
		p.Retry.Jitter = -1 // deterministic backoff timing
		caller, rel := guardedCaller(func(_ context.Context, _ string, params []any) (any, error) {
			if len(params) > 0 && params[0] == "FAILING:1" {
				return nil, fmt.Errorf("boom: %w", hmerr.ErrNoConnection)
			}
			return "ok", nil
		}, rpcrel.WithPolicy(p))
		ic, err := New(Config{
			CentralName: "c",
			Interface:   hmenum.InterfaceHmIPRF,
			Caller:      caller,
			Supervision: stackSupervision{rel},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer ic.Close()

		writeDone := make(chan struct{})
		go func() {
			_, _ = ic.Call(context.Background(), "setValue", []any{"FAILING:1", "STATE", true}, hmenum.CommandPriorityCritical)
			close(writeDone)
		}()

		// Wait until the write is parked in its first backoff: the wire call
		// fails immediately, so the only thing it can be blocked on is the
		// backoff timer — and it cannot have finished, because that timer is a
		// full second long and the clock has not moved.
		synctest.Wait()
		select {
		case <-writeDone:
			t.Fatal("write finished without entering retry backoff")
		default:
		}

		// Key assertion: the permit is free while the write is backing off.
		st, _ := ic.CallStats()
		if st.Write.InFlight != 0 {
			t.Fatalf("write throttle InFlight during backoff = %d, want 0 (permit held across backoff)", st.Write.InFlight)
		}

		// An independent write acquires the freed permit and completes
		// immediately.
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		v, werr := ic.Call(ctx, "setValue", []any{"OTHER:1", "STATE", true}, hmenum.CommandPriorityCritical)
		if werr != nil {
			t.Fatalf("independent write blocked/failed during backoff: %v", werr)
		}
		if v != "ok" {
			t.Fatalf("write result = %v, want ok", v)
		}

		// Drain the write goroutine: the bubble clock advances through its
		// remaining backoffs on its own, so it exhausts and returns.
		<-writeDone
		if st, _ := ic.CallStats(); st.Write.InFlight != 0 {
			t.Errorf("write throttle InFlight after write finished = %d, want 0", st.Write.InFlight)
		}
	})
}
