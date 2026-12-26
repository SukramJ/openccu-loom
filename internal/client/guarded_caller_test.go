// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"
	"fmt"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"
	"sukramj.dev/go-hmrpc/value"
)

// guardedCall carries one call's plain Go arguments past the go-hmrpc
// reliability stack to the fake transport underneath, and its result back.
// The stack itself only sees value.Value parameters.
type guardedCall struct {
	params []any
	out    any
}

type guardedCallKey struct{}

// rpcFunc adapts a function to the hmrpc.Caller the stack wraps.
type rpcFunc func(ctx context.Context, method string, params ...value.Value) (value.Value, error)

func (f rpcFunc) Call(ctx context.Context, method string, params ...value.Value) (value.Value, error) {
	return f(ctx, method, params...)
}

// guardedCaller puts a real go-hmrpc reliability stack between the client
// and fn, the way the supervising connection puts one between the client
// and its transport, with the transport observed by [WireMarkObserver] as
// the connection observes its own. It returns the Caller to configure and
// the stack whose counters a [stackSupervision] reports.
//
// The parameters reach the stack as strings that keep their Go type, so
// two calls coalesce exactly when their method and arguments are equal. A
// read that joins another one in flight gets a nil result: the fake's
// result travels with the call that ran it.
func guardedCaller(fn CallerFunc, opts ...rpcrel.Option) (caller Caller, rel *rpcrel.Caller) {
	transport := rpcFunc(func(ctx context.Context, method string, _ ...value.Value) (value.Value, error) {
		gc, _ := ctx.Value(guardedCallKey{}).(*guardedCall)
		if gc == nil {
			gc = &guardedCall{}
		}
		out, err := fn(ctx, method, gc.params)
		if err != nil {
			return nil, err
		}
		gc.out = out
		return value.Nil{}, nil
	})
	rel = rpcrel.Wrap(observedTransport(WireMarkObserver{}, transport), opts...)
	caller = CallerFunc(func(ctx context.Context, method string, params []any) (any, error) {
		gc := &guardedCall{params: params}
		keyed := make([]value.Value, len(params))
		for i, p := range params {
			keyed[i] = value.String(fmt.Sprintf("%T:%v", p, p))
		}
		if _, err := rel.Call(context.WithValue(ctx, guardedCallKey{}, gc), method, keyed...); err != nil {
			return nil, err
		}
		return gc.out, nil
	})
	return caller, rel
}

// fastPolicy is [rpcrel.DefaultPolicy] with backoffs too short to wait on,
// so a test counts attempts rather than seconds.
func fastPolicy() rpcrel.Policy {
	p := rpcrel.DefaultPolicy()
	p.Retry.Initial = time.Microsecond
	p.Retry.Max = time.Microsecond
	p.Retry.Jitter = -1
	p.Retry.DutyCycleDelay = time.Microsecond
	p.Retry.TransmissionPendingDelay = time.Microsecond
	p.Retry.RecoveryWait = time.Microsecond
	return p
}
