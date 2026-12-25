// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"
	"sync/atomic"

	"sukramj.dev/go-hmrpc"
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// CallPriority maps a command priority onto the priority of the go-hmrpc
// reliability stack. The mapping goes by name, never by number: the two
// enumerations count in opposite directions (Critical is 0 here and the
// highest value there), so a numeric conversion would turn every critical
// command into the least urgent one.
func CallPriority(p hmenum.CommandPriority) rpcrel.Priority {
	switch p {
	case hmenum.CommandPriorityCritical:
		return rpcrel.PriorityCritical
	case hmenum.CommandPriorityHigh:
		return rpcrel.PriorityHigh
	case hmenum.CommandPriorityLow:
		return rpcrel.PriorityLow
	default:
		return rpcrel.PriorityLow
	}
}

// withCallPriority returns ctx carrying priority to the reliability stack,
// keeping any other call option an outer layer already set.
func withCallPriority(ctx context.Context, priority hmenum.CommandPriority) context.Context {
	opts := rpcrel.CallOptionsFrom(ctx)
	opts.Priority = CallPriority(priority)
	return rpcrel.WithCallOptions(ctx, opts)
}

// CircuitStateOf maps a breaker state of the go-hmrpc reliability stack
// onto the circuit state the daemon publishes.
func CircuitStateOf(s rpcrel.State) hmenum.CircuitState {
	switch s {
	case rpcrel.StateOpen:
		return hmenum.CircuitStateOpen
	case rpcrel.StateHalfOpen:
		return hmenum.CircuitStateHalfOpen
	case rpcrel.StateClosed:
		return hmenum.CircuitStateClosed
	default:
		return hmenum.CircuitStateClosed
	}
}

// wireMarkKey carries the flag [WireMarkObserver] sets for one call.
type wireMarkKey struct{}

// withWireMark returns ctx carrying a fresh flag for [WireMarkObserver].
func withWireMark(ctx context.Context) (context.Context, *atomic.Bool) {
	reached := new(atomic.Bool)
	return context.WithValue(ctx, wireMarkKey{}, reached), reached
}

// WireMarkObserver is the transport observer that lets the client learn
// which of its calls reached the transport. A read that joins an identical
// read in flight is answered without one; the session recorder must not
// report such a call as CCU traffic. A go-hmrpc ccu.Connection builds the
// reliability stack around its own transports and takes only an observer
// for them. The transports call the observer once per wire attempt with
// the context of the call that runs, which the coalescer hands on from the
// leading call, so a read that joined an identical read in flight stays
// unmarked.
//
// Only a successful attempt marks the call.
type WireMarkObserver struct{}

// Start implements [hmrpc.Observer]. The span is the call's flag, or nil
// when the call carries none (the connection's own init, ping and probe
// calls).
func (WireMarkObserver) Start(ctx context.Context, _ hmrpc.Context) hmrpc.Span {
	if reached, ok := ctx.Value(wireMarkKey{}).(*atomic.Bool); ok {
		return reached
	}
	return nil
}

// End implements [hmrpc.Observer].
func (WireMarkObserver) End(span hmrpc.Span, result hmrpc.Result) {
	if reached, ok := span.(*atomic.Bool); ok && result.Err == nil {
		reached.Store(true)
	}
}
