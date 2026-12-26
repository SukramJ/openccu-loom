// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build bench

package bench

import (
	"context"
	"testing"

	rpcrel "sukramj.dev/go-hmrpc/reliability"
	"sukramj.dev/go-hmrpc/value"
)

// BenchmarkCircuitBreakerClosed runs a no-op call through the circuit while
// the breaker is closed.
func BenchmarkCircuitBreakerClosed(b *testing.B) {
	cb := rpcrel.NewBreaker(rpcrel.BreakerConfig{})
	ctx := context.Background()
	noop := func(context.Context) error { return nil }
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = cb.Do(ctx, rpcrel.PriorityLow, noop)
	}
}

// BenchmarkCoalescerSingleKey measures the cost of a hot-path
// coalesce call when the dedup channel is empty — the common case
// for unique-key calls.
func BenchmarkCoalescerSingleKey(b *testing.B) {
	c := rpcrel.NewCoalescer(nil)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = c.Do(ctx, "k", func(context.Context) (value.Value, error) { return nil, nil })
	}
}
