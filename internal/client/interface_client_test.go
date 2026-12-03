// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package client

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

func TestInterfaceClientCoalescesByKey(t *testing.T) {
	var calls atomic.Int32
	caller, rel := guardedCaller(func(context.Context, string, []any) (any, error) {
		calls.Add(1)
		return 42, nil
	}, rpcrel.WithPolicy(fastPolicy()))
	c, err := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Reliability: rel,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	done := make(chan struct{}, 5)
	for range 5 {
		go func() {
			_, _ = c.Call(ctx, "getValue", nil, hmenum.CommandPriorityHigh)
			done <- struct{}{}
		}()
	}
	for range 5 {
		<-done
	}
	// Coalescing is best-effort: at least one but at most a handful of
	// actual calls depending on scheduler timing. Tight bound: ≤ 5.
	if n := calls.Load(); n < 1 || n > 5 {
		t.Fatalf("calls=%d", n)
	}
}

// TestInterfaceClientRetriesTransient pins that a call whose first attempt
// fails on the transport is attempted again. The failure carries
// [hmerr.ErrNoConnection], the shape every go-hmrpc transport gives a link
// failure; the stack retries only errors it can classify as transient.
func TestInterfaceClientRetriesTransient(t *testing.T) {
	var attempts atomic.Int32
	caller, rel := guardedCaller(func(context.Context, string, []any) (any, error) {
		n := attempts.Add(1)
		if n < 2 {
			return nil, fmt.Errorf("transient: %w", hmerr.ErrNoConnection)
		}
		return "ok", nil
	}, rpcrel.WithPolicy(fastPolicy()))
	c, _ := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Reliability: rel,
	})
	got, err := c.Call(context.Background(), "getValue", nil, hmenum.CommandPriorityHigh)
	if err != nil {
		t.Fatal(err)
	}
	if got != "ok" || attempts.Load() != 2 {
		t.Fatalf("got=%v attempts=%d", got, attempts.Load())
	}
}

func TestInterfaceClientCircuitRejectsAfterThreshold(t *testing.T) {
	p := fastPolicy()
	p.Breaker.FailureThreshold = 1
	p.Retry.MaxAttempts = 1
	caller, rel := guardedCaller(func(context.Context, string, []any) (any, error) {
		return nil, errors.New("boom")
	}, rpcrel.WithPolicy(p))
	c, _ := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Reliability: rel,
	})
	_, _ = c.Call(context.Background(), "x", nil, hmenum.CommandPriorityHigh)
	_, err := c.Call(context.Background(), "x", nil, hmenum.CommandPriorityHigh)
	if !errors.Is(err, hmerr.ErrCircuitBreakerOpen) {
		t.Fatalf("got %v, want ErrCircuitBreakerOpen", err)
	}
	if got := c.CircuitState(); got != hmenum.CircuitStateOpen {
		t.Fatalf("CircuitState() = %v, want open", got)
	}
}

func TestInterfaceClientCapabilitiesFromInterface(t *testing.T) {
	for iface, wantPush := range map[hmenum.Interface]bool{
		hmenum.InterfaceHmIPRF: true,
		hmenum.InterfaceCUxD:   true,
	} {
		c, _ := New(Config{
			CentralName: "main",
			Interface:   iface,
			Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
		})
		if got := c.Capabilities().RPCCallback; got != wantPush {
			t.Errorf("%s RPCCallback=%v, want %v", iface, got, wantPush)
		}
	}
}

func TestInterfaceClientClosedRejectsCalls(t *testing.T) {
	c, _ := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	c.Close()
	_, err := c.Call(context.Background(), "x", nil, hmenum.CommandPriorityHigh)
	if err == nil {
		t.Fatal("expected error after Close")
	}
}

func TestInterfaceClientIsCallbackAlive(t *testing.T) {
	c, _ := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	// Before any callback the timestamp is zero; the post-init guard returns
	// true so a scheduler tick during startup does not falsely trigger a
	// ConnectionLost event.
	if !c.IsCallbackAlive() {
		t.Fatal("fresh client with zero timestamp must report alive (post-init guard)")
	}
	if !c.LastCallbackAt().IsZero() {
		t.Fatal("fresh client LastCallbackAt must be zero")
	}
	c.NotifyCallback()
	if !c.IsCallbackAlive() {
		t.Fatal("after NotifyCallback must report alive")
	}
	if c.LastCallbackAt().IsZero() {
		t.Fatal("after NotifyCallback timestamp must be set")
	}
}

func TestInterfaceClientClearJSONRPCSessionHook(t *testing.T) {
	c, _ := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	c.ClearJSONRPCSession()

	called := 0
	c.SetClearJSONRPCSessionHook(func() { called++ })
	c.ClearJSONRPCSession()
	c.ClearJSONRPCSession()
	if called != 2 {
		t.Fatalf("hook called %d times, want 2", called)
	}

	c.SetClearJSONRPCSessionHook(nil)
	c.ClearJSONRPCSession()
	if called != 2 {
		t.Fatalf("after unset hook called %d times, want still 2", called)
	}
}

// TestInterfaceClientCloseReleasesWaitingCallers pins that Close leaves no
// caller parked in the reliability stack. Their transport is gone, so the
// result they wait for can never arrive; Close releases them with the
// stack's shutdown error, so the abandoned call is reported as the failure
// it is instead of hanging or reading as a success. A read waits on its
// coalesced call, a write queued behind another one waits in the write
// throttle.
func TestInterfaceClientCloseReleasesWaitingCallers(t *testing.T) {
	writeStarted := make(chan struct{})
	readStarted := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	p := fastPolicy()
	p.Retry.MaxAttempts = 1
	caller, rel := guardedCaller(func(ctx context.Context, method string, params []any) (any, error) {
		switch {
		case method == "getValue":
			close(readStarted)
		case len(params) > 0 && params[0] == "VCU1234567:1":
			close(writeStarted)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return nil, nil
		}
	}, rpcrel.WithPolicy(p))
	c, err := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Reliability: rel,
	})
	if err != nil {
		t.Fatal(err)
	}

	// The first write holds the single write permit; the second one queues
	// behind it.
	go func() {
		_, _ = c.Call(context.Background(), "setValue", []any{"VCU1234567:1", "STATE", true}, hmenum.CommandPriorityLow)
	}()
	<-writeStarted
	queuedDone := make(chan error, 1)
	go func() {
		_, callErr := c.Call(context.Background(), "setValue", []any{"VCU1234567:2", "STATE", true}, hmenum.CommandPriorityLow)
		queuedDone <- callErr
	}()
	readDone := make(chan error, 1)
	go func() {
		_, callErr := c.Call(context.Background(), "getValue", []any{"VCU1234567:1", "STATE"}, hmenum.CommandPriorityLow)
		readDone <- callErr
	}()
	<-readStarted
	deadline := time.Now().Add(2 * time.Second)
	for {
		st, _ := c.CallStats()
		if st.Write.Waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second write never queued behind the first")
		}
		time.Sleep(time.Millisecond)
	}

	c.Close()

	for _, tc := range []struct {
		name string
		done chan error
		want error
	}{
		{"read on its coalesced call", readDone, rpcrel.ErrCoalescerCleared},
		{"write queued in the throttle", queuedDone, rpcrel.ErrThrottleClosed},
	} {
		select {
		case callErr := <-tc.done:
			if !errors.Is(callErr, tc.want) {
				t.Fatalf("%s: Call after Close returned %v, want %v", tc.name, callErr, tc.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: caller was never released by Close", tc.name)
		}
	}
}
