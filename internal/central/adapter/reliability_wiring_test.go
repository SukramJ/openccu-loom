// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	rpcrel "sukramj.dev/go-hmrpc/reliability"
	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

type capturedIncidents struct {
	mu   sync.Mutex
	recs []reliability.IncidentRecord
}

func (c *capturedIncidents) RecordIncident(_ context.Context, inc reliability.IncidentRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recs = append(c.recs, inc)
	return nil
}

func (c *capturedIncidents) snapshot() []reliability.IncidentRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]reliability.IncidentRecord(nil), c.recs...)
}

// failingTransport is a transport whose every call fails on the wire.
func failingTransport(calls *atomic.Int64) rpcCallerFunc {
	return func(context.Context, string, ...value.Value) (value.Value, error) {
		calls.Add(1)
		return nil, hmrpc.ErrNoConnection
	}
}

// TestReliableCaller_CircuitTripPublishesEventAndIncident locks the
// end-to-end chain: a circuit-breaker trip on a wired stack must (a)
// publish a CircuitBreakerStateChangedEvent on the central's bus — the
// signal connection recovery, health wiring and the diagnostics tap
// subscribe to — and (b) record an incident through the recorder installed
// on the CacheCoordinator, even when that recorder is set AFTER the stack
// was built (lazy resolution).
func TestReliableCaller_CircuitTripPublishesEventAndIncident(t *testing.T) {
	t.Parallel()

	unit, err := central.New(central.Config{Name: "ccu-rel"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	const wireID = "ccu-rel-HmIP-RF"
	var calls atomic.Int64
	rel := newReliableCaller(unit, wireID, failingTransport(&calls), config.ReliabilityConfig{}, nil)
	defer rel.Close()

	// Recorder is installed AFTER wiring — must still receive incidents.
	rec := &capturedIncidents{}
	unit.Cache.SetIncidentRecorder(rec)

	got := make(chan hmevent.CircuitBreakerStateChangedEvent, 8)
	unsub := unit.EventBus.Subscribe(func(e hmevent.CircuitBreakerStateChangedEvent) {
		got <- e
	})
	defer unsub()

	cb := rel.Breaker()
	for range 64 {
		_ = cb.Do(context.Background(), rpcrel.PriorityLow, func(context.Context) error { return hmrpc.ErrNoConnection })
		if cb.State() == rpcrel.StateOpen {
			break
		}
	}
	if cb.State() != rpcrel.StateOpen {
		t.Fatal("circuit breaker did not open after repeated failures")
	}

	select {
	case e := <-got:
		if e.To != hmenum.CircuitStateOpen {
			t.Errorf("event To=%v, want open", e.To)
		}
		if e.InterfaceID != wireID {
			t.Errorf("event InterfaceID=%q, want %q", e.InterfaceID, wireID)
		}
		if e.CentralName != "ccu-rel" {
			t.Errorf("event CentralName=%q, want ccu-rel", e.CentralName)
		}
	default:
		t.Fatal("no CircuitBreakerStateChangedEvent published on the central bus")
	}

	incs := rec.snapshot()
	if len(incs) == 0 {
		t.Fatal("no incident recorded for the circuit trip")
	}
	if incs[0].Type != hmenum.IncidentTypeCircuitBreakerTripped {
		t.Errorf("incident type=%v, want circuit-breaker tripped", incs[0].Type)
	}
	if incs[0].InterfaceID != wireID {
		t.Errorf("incident InterfaceID=%q, want %q", incs[0].InterfaceID, wireID)
	}
}

// TestReliableCaller_ExhaustedRetryRecordsIncident pins the retry-exhausted
// incident: a call that fails on every attempt the policy allows leaves one
// RETRY_EXHAUSTED incident behind. The operator's initial-delay override is
// what keeps the test fast, so it also shows the override reaches the stack.
func TestReliableCaller_ExhaustedRetryRecordsIncident(t *testing.T) {
	t.Parallel()

	unit, err := central.New(central.Config{Name: "ccu-retry"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	rec := &capturedIncidents{}
	unit.Cache.SetIncidentRecorder(rec)
	var calls atomic.Int64
	rel := newReliableCaller(unit, "ccu-retry-HmIP-RF", failingTransport(&calls),
		config.ReliabilityConfig{CommandRetryInitialDelay: time.Microsecond}, nil)
	defer rel.Close()

	if _, err := rel.Call(context.Background(), "setValue"); err == nil {
		t.Fatal("a call failing on every attempt returned no error")
	}
	if got, want := calls.Load(), int64(rpcrel.DefaultMaxAttempts); got != want {
		t.Errorf("transport saw %d attempts, want %d", got, want)
	}
	var exhausted int
	for _, inc := range rec.snapshot() {
		if inc.Type == hmenum.IncidentTypeRetryExhausted {
			exhausted++
		}
	}
	if exhausted != 1 {
		t.Errorf("recorded %d retry-exhausted incidents, want 1", exhausted)
	}
}

// TestReliableCaller_CoalescedReadPublishesEvent pins the coalesce hook: a
// read that joins an identical read in flight is published as a
// RequestCoalescedEvent on the central's bus and reaches the transport once.
func TestReliableCaller_CoalescedReadPublishesEvent(t *testing.T) {
	t.Parallel()

	unit, err := central.New(central.Config{Name: "ccu-coal"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	got := make(chan hmevent.RequestCoalescedEvent, 4)
	unsub := unit.EventBus.Subscribe(func(e hmevent.RequestCoalescedEvent) { got <- e })
	defer unsub()

	release := make(chan struct{})
	var calls atomic.Int64
	transport := rpcCallerFunc(func(ctx context.Context, _ string, _ ...value.Value) (value.Value, error) {
		calls.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return value.Bool(true), nil
	})
	rel := newReliableCaller(unit, "ccu-coal-HmIP-RF", transport, config.ReliabilityConfig{}, nil)
	defer rel.Close()

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, _ = rel.Call(context.Background(), "getValue", value.String("ABC0001:1"), value.String("STATE"))
		})
	}
	select {
	case e := <-got:
		if e.InterfaceID != "ccu-coal-HmIP-RF" || e.CentralName != "ccu-coal" {
			t.Errorf("event routed to %s/%s", e.CentralName, e.InterfaceID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no RequestCoalescedEvent for two identical concurrent reads")
	}
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Errorf("transport saw %d calls for two identical concurrent reads, want 1", n)
	}
}

// TestReliabilityPolicy_OverridesOnlyWhatTheOperatorSet pins the
// translation of the reliability config section: a positive value replaces
// the default, a zero keeps it, and the inter-command delay paces the
// write class only.
func TestReliabilityPolicy_OverridesOnlyWhatTheOperatorSet(t *testing.T) {
	t.Parallel()

	def := rpcrel.DefaultPolicy()
	if got := reliabilityPolicy(config.ReliabilityConfig{}); got.Retry.Initial != def.Retry.Initial ||
		got.Throttle.Write.InterCommandDelay != def.Throttle.Write.InterCommandDelay {
		t.Errorf("zero config changed the defaults: initial %v, delay %v",
			got.Retry.Initial, got.Throttle.Write.InterCommandDelay)
	}
	got := reliabilityPolicy(config.ReliabilityConfig{
		CommandRetryInitialDelay:         3 * time.Second,
		CommandThrottleInterCommandDelay: 250 * time.Millisecond,
	})
	if got.Retry.Initial != 3*time.Second {
		t.Errorf("Retry.Initial = %v, want 3s", got.Retry.Initial)
	}
	if got.Throttle.Write.InterCommandDelay != 250*time.Millisecond {
		t.Errorf("write InterCommandDelay = %v, want 250ms", got.Throttle.Write.InterCommandDelay)
	}
	if got.Throttle.Read.InterCommandDelay != 0 || got.Throttle.Control.InterCommandDelay != 0 {
		t.Errorf("inter-command delay leaked into read (%v) or control (%v)",
			got.Throttle.Read.InterCommandDelay, got.Throttle.Control.InterCommandDelay)
	}
	if got.Throttle.Write.MaxQueueDepth != def.Throttle.Write.MaxQueueDepth {
		t.Errorf("write queue depth %d, want the default %d", got.Throttle.Write.MaxQueueDepth, def.Throttle.Write.MaxQueueDepth)
	}
}

// TestWireClientReliability_NilUnitOrClientIsSafe guards the nil paths.
func TestWireClientReliability_NilUnitOrClientIsSafe(t *testing.T) {
	t.Parallel()
	wireClientReliability(nil, nil, "x") // must not panic
	unit, err := central.New(central.Config{Name: "ccu-rel-nil"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	wireClientReliability(unit, nil, "x") // must not panic
}
