// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package client

import (
	"context"
	"errors"
	"testing"

	"sukramj.dev/go-hmrpc"
	rpcrel "sukramj.dev/go-hmrpc/reliability"
	"sukramj.dev/go-hmrpc/value"
)

// observedTransport calls obs around fn the way go-hmrpc's transports call
// their configured observer: Start with the call's context, End with the
// attempt's error.
func observedTransport(obs hmrpc.Observer, fn rpcFunc) rpcFunc {
	return func(ctx context.Context, method string, params ...value.Value) (value.Value, error) {
		span := obs.Start(ctx, hmrpc.Context{Method: method})
		v, err := fn(ctx, method, params...)
		obs.End(span, hmrpc.Result{Err: err})
		return v, err
	}
}

// TestWireMarkObserverMarksOnlyTheCallThatReachedTheWire pins the property
// the session recorder depends on under a stack Loom does not assemble: of
// two identical reads, the one that ran is marked and the one that joined
// it is not.
func TestWireMarkObserverMarksOnlyTheCallThatReachedTheWire(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	joined := make(chan struct{}, 1)
	transport := observedTransport(WireMarkObserver{}, func(context.Context, string, ...value.Value) (value.Value, error) {
		entered <- struct{}{}
		<-release
		return value.Nil{}, nil
	})
	rel := rpcrel.Wrap(transport, rpcrel.WithPolicy(fastPolicy()), rpcrel.WithCoalesceHook(func(string, int) {
		joined <- struct{}{}
	}))

	leaderCtx, leader := withWireMark(context.Background())
	followerCtx, follower := withWireMark(context.Background())

	done := make(chan error, 2)
	call := func(ctx context.Context) {
		_, err := rel.Call(ctx, "getValue", value.String("A:1"), value.String("STATE"))
		done <- err
	}
	go call(leaderCtx)
	<-entered // the leader holds the coalescing slot and is on the wire
	go call(followerCtx)
	<-joined
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatalf("call: %v", err)
		}
	}

	if !leader.Load() {
		t.Error("the call that ran on the wire is not marked")
	}
	if follower.Load() {
		t.Error("the call that joined a read in flight is marked as wire traffic")
	}
}

// TestWireMarkObserverLeavesAFailedCallUnmarked: only a successful attempt
// counts, as under [MarkWire].
func TestWireMarkObserverLeavesAFailedCallUnmarked(t *testing.T) {
	t.Parallel()

	transport := observedTransport(WireMarkObserver{}, func(context.Context, string, ...value.Value) (value.Value, error) {
		return nil, errors.New("boom")
	})
	ctx, reached := withWireMark(context.Background())
	if _, err := transport(ctx, "getValue"); err == nil {
		t.Fatal("want the transport error")
	}
	if reached.Load() {
		t.Error("a failed attempt marked the call")
	}
}

// TestWireMarkObserverIgnoresUnmarkedCalls: the connection's own calls
// carry no flag; the observer must pass them through untouched.
func TestWireMarkObserverIgnoresUnmarkedCalls(t *testing.T) {
	t.Parallel()

	obs := WireMarkObserver{}
	span := obs.Start(context.Background(), hmrpc.Context{Method: "ping"})
	if span != nil {
		t.Fatalf("span = %v, want nil for a call without a flag", span)
	}
	obs.End(span, hmrpc.Result{})
}
