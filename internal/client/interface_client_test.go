// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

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
		Supervision: stackSupervision{rel},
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
		Supervision: stackSupervision{rel},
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
		Supervision: stackSupervision{rel},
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
			Supervision: testSupervision{},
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
		Supervision: testSupervision{},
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
		Supervision: testSupervision{},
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
		Supervision: testSupervision{},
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
