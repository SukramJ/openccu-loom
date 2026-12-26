// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

type metricsFakeCaller struct {
	calls atomic.Int32
	reply any
	err   error
}

func (f *metricsFakeCaller) Call(_ context.Context, _ string, _ []any) (any, error) {
	f.calls.Add(1)
	return f.reply, f.err
}

func newMetricsTestClient(t *testing.T, caller Caller) *InterfaceClient {
	t.Helper()
	ic, err := New(Config{
		Supervision: testSupervision{},
		CentralName: "ccu-A",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(ic.Close)
	return ic
}

func TestInterfaceClientMetricsSurfaceLiveCounters(t *testing.T) {
	t.Parallel()

	ic := newMetricsTestClient(t, &metricsFakeCaller{reply: "ok"})

	if got := ic.MetricsTotalRequests(); got != 0 {
		t.Fatalf("baseline total=%d, want 0", got)
	}
	if got := ic.MetricsExecutedRequests(); got != 0 {
		t.Fatalf("baseline executed=%d, want 0", got)
	}
	if got := ic.MetricsCircuitState(); got != 0 {
		t.Fatalf("baseline circuit=%d, want 0 (closed)", got)
	}
	if _, ok := ic.MetricsLastFailureTime(); ok {
		t.Fatal("baseline last-failure should be zero")
	}

	for range 3 {
		_, _ = ic.Call(context.Background(), "x", nil, hmenum.CommandPriorityLow)
	}
	if got := ic.MetricsTotalRequests(); got != 3 {
		t.Errorf("total=%d, want 3", got)
	}
	if got := ic.MetricsExecutedRequests(); got != 3 {
		t.Errorf("executed=%d, want 3", got)
	}
	if got := ic.MetricsPendingRequests(); got != 0 {
		t.Errorf("pending=%d, want 0 after Call returns", got)
	}
}

func TestInterfaceClientMetricsLastFailureTimestamp(t *testing.T) {
	t.Parallel()

	// A single attempt, so no retry pads the duration.
	p := fastPolicy()
	p.Retry.MaxAttempts = 1
	caller, rel := guardedCaller((&metricsFakeCaller{err: errors.New("boom")}).Call, rpcrel.WithPolicy(p))
	ic, err := New(Config{
		CentralName: "ccu-A",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Supervision: stackSupervision{rel},
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer ic.Close()

	before := time.Now()
	_, _ = ic.Call(context.Background(), "x", nil, hmenum.CommandPriorityLow)

	failedAt, ok := ic.MetricsLastFailureTime()
	if !ok {
		t.Fatal("expected last-failure recorded")
	}
	if failedAt.Before(before) {
		t.Errorf("failure ts %v is before call (%v)", failedAt, before)
	}
}

func TestInterfaceClientMetricsRaceSafe(t *testing.T) {
	t.Parallel()

	ic := newMetricsTestClient(t, &metricsFakeCaller{reply: "ok"})

	const goroutines = 8
	const calls = 50
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for range goroutines {
		go func() {
			defer wg.Done()
			for range calls {
				_, _ = ic.Call(context.Background(), "m", nil, hmenum.CommandPriorityLow)
			}
		}()
	}
	// Concurrent readers.
	wg.Go(func() {
		for range goroutines * calls {
			_ = ic.MetricsTotalRequests()
			_ = ic.MetricsExecutedRequests()
			_ = ic.MetricsPendingRequests()
			_ = ic.MetricsCircuitState()
			_, _ = ic.MetricsLastFailureTime()
		}
	})
	wg.Wait()

	if got := ic.MetricsTotalRequests(); got != goroutines*calls {
		t.Errorf("total=%d, want %d", got, goroutines*calls)
	}
}

func TestMetricsClientProviderRegistersAndDeregisters(t *testing.T) {
	t.Parallel()

	p := NewMetricsClientProvider("ccu-A")
	if got := p.CentralName(); got != "ccu-A" {
		t.Errorf("scope=%q", got)
	}
	if got := p.Snapshot(); len(got) != 0 {
		t.Errorf("baseline snapshot len=%d", len(got))
	}

	ic := newMetricsTestClient(t, &metricsFakeCaller{})
	p.Register(ic)
	p.Register(nil) // ignored.
	if got := p.Snapshot(); len(got) != 1 {
		t.Errorf("after register len=%d, want 1", len(got))
	}
	p.Deregister(hmenum.InterfaceHmIPRF)
	if got := p.Snapshot(); len(got) != 0 {
		t.Errorf("after deregister len=%d, want 0", len(got))
	}
}

func TestMetricsClientProviderMultiCCUScopes(t *testing.T) {
	t.Parallel()

	pa := NewMetricsClientProvider("ccu-A")
	pb := NewMetricsClientProvider("ccu-B")

	icA, _ := New(Config{
		Supervision: testSupervision{},
		CentralName: "ccu-A", Interface: hmenum.InterfaceHmIPRF,
		Caller: &metricsFakeCaller{},
	})
	defer icA.Close()
	icB, _ := New(Config{
		Supervision: testSupervision{},
		CentralName: "ccu-B", Interface: hmenum.InterfaceHmIPRF,
		Caller: &metricsFakeCaller{},
	})
	defer icB.Close()

	pa.Register(icA)
	pb.Register(icB)

	if pa.CentralName() == pb.CentralName() {
		t.Fatal("scopes leaked across providers")
	}
	if got := pa.Snapshot(); len(got) != 1 || got[0].CentralName() != "ccu-A" {
		t.Errorf("ccu-A snapshot wrong: %+v", got)
	}
	if got := pb.Snapshot(); len(got) != 1 || got[0].CentralName() != "ccu-B" {
		t.Errorf("ccu-B snapshot wrong: %+v", got)
	}
}

// TestInterfaceClientMetricsExecutedExcludesCoalescedReads pins that a read
// answered by an identical read already in flight counts as a request but
// not as an executed one: the executed/total ratio is the coalescing ratio
// the metrics section reports.
func TestInterfaceClientMetricsExecutedExcludesCoalescedReads(t *testing.T) {
	t.Parallel()

	const participants = 4
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var wire atomic.Int32
	caller, rel := guardedCaller(func(ctx context.Context, _ string, _ []any) (any, error) {
		wire.Add(1)
		once.Do(func() { close(started) })
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return 0.5, nil
		}
	}, rpcrel.WithPolicy(fastPolicy()))
	ic, err := New(Config{
		CentralName: "ccu-A",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      caller,
		Supervision: stackSupervision{rel},
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(ic.Close)

	params := []any{"VCU0000001:1", "LEVEL"}
	errs := make(chan error, participants)
	call := func() {
		_, err := ic.Call(context.Background(), "getValue", params, hmenum.CommandPriorityLow)
		errs <- err
	}
	go call()
	<-started
	for range participants - 1 {
		go call()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, _ := ic.CallStats()
		if st.Coalescer.Coalesced == participants-1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d followers joined the read in flight", st.Coalescer.Coalesced, participants-1)
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	for range participants {
		if err := <-errs; err != nil {
			t.Fatalf("coalesced read: %v", err)
		}
	}

	if got := wire.Load(); got != 1 {
		t.Fatalf("wire saw %d reads, want 1 — the reads did not coalesce", got)
	}
	if got := ic.MetricsTotalRequests(); got != participants {
		t.Errorf("total=%d, want %d", got, participants)
	}
	if got := ic.MetricsExecutedRequests(); got != 1 {
		t.Errorf("executed=%d, want 1: coalesced followers never reached the transport", got)
	}
}
