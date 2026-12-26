// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// gatedTransport holds every setValue on the wire until release is closed,
// so two writes are provably in flight at the same time, and records what
// the in-flight tracker held while each write was on the wire.
type gatedTransport struct {
	release chan struct{}
	entered chan struct{}

	mu     sync.Mutex
	writes int
}

func (g *gatedTransport) call(ctx context.Context, method string, _ []any) (any, error) {
	if method != "setValue" {
		return nil, nil
	}
	g.mu.Lock()
	g.writes++
	g.mu.Unlock()
	g.entered <- struct{}{}
	select {
	case <-g.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, nil
}

// TestIdenticalConcurrentWritesEachReachTheWire states what is left of
// write deduplication once the client no longer coalesces identical
// setValue calls: nothing. Two identical writes issued at the same time are
// two wire calls, and the in-flight tracker does not suppress the second —
// it stages the value for readers while a write is on the wire and clears
// it once the last write returns.
//
// The write class has one permit in flight, so the second write reaches
// the transport only after the first has returned. The gate holds the first
// write until both are inside the client and the test has seen the tracker
// entry.
func TestIdenticalConcurrentWritesEachReachTheWire(t *testing.T) {
	t.Parallel()

	tr := &gatedTransport{release: make(chan struct{}), entered: make(chan struct{}, 2)}
	ic, err := New(Config{
		Supervision: testSupervision{},
		CentralName: "ccu-dedup",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(tr.call),
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("New IC: %v", err)
	}
	t.Cleanup(ic.Close)
	b, err := backends.FactoryWithKind(hmenum.InterfaceHmIPRF, backends.KindCCU, backends.FactoryInput{
		XMLRPC: NewBackendCaller(ic, hmenum.CommandPriorityLow),
	})
	if err != nil {
		t.Fatalf("backend factory: %v", err)
	}
	w := NewValueWriter()
	w.Register("ccu-dedup", "HmIP-RF", b)

	key, err := hmtypes.NewDataPointKey("HmIP-RF", "ABC0001:1", hmenum.ParamsetKeyValues, string(hmenum.ParameterState))
	if err != nil {
		t.Fatalf("key: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			errs <- w.SetValue(context.Background(), "ccu-dedup", "HmIP-RF", "ABC0001:1",
				hmenum.ParameterState, true, hmenum.CommandPriorityLow)
		})
	}

	select {
	case <-tr.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no write reached the transport")
	}
	if !w.InFlightTracker().IsInFlight(key) {
		t.Error("the in-flight tracker holds no entry while a write is on the wire")
	}
	// Release only once both writes are inside the client, so the second
	// one was issued while the first was still on the wire.
	deadline := time.Now().Add(5 * time.Second)
	for ic.MetricsPendingRequests() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the second write never entered the client (pending=%d)", ic.MetricsPendingRequests())
		}
		time.Sleep(time.Millisecond)
	}
	close(tr.release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("SetValue: %v", err)
		}
	}

	tr.mu.Lock()
	writes := tr.writes
	tr.mu.Unlock()
	if writes != 2 {
		t.Errorf("identical concurrent writes produced %d wire calls, want 2: "+
			"a write is deduplicated somewhere between the writer and the transport", writes)
	}
	if w.InFlightTracker().IsInFlight(key) {
		t.Error("the in-flight tracker still holds the entry after every write returned")
	}
}
