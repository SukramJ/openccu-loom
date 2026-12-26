// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package connwatch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/ccu"
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

const testCentral = "otto"

// recorder collects every connection-related event published on a bus.
type recorder struct {
	mu  sync.Mutex
	got []hmevent.Event
}

func (r *recorder) add(e hmevent.Event) {
	r.mu.Lock()
	r.got = append(r.got, e)
	r.mu.Unlock()
}

func (r *recorder) events() []hmevent.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hmevent.Event(nil), r.got...)
}

func subscribeAll(bus *events.Bus, r *recorder) {
	bus.Subscribe(func(e hmevent.ClientStateChangedEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.ConnectionLostEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.RecoveryStartedEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.RecoveryStageChangedEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.RecoveryAttemptedEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.RecoveryFailedEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.RecoveryCompletedEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.PingPongMismatchEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.CircuitBreakerStateChangedEvent) { r.add(e) })
	bus.Subscribe(func(e hmevent.RequestCoalescedEvent) { r.add(e) })
}

func wireID(iface hmenum.Interface) string { return testCentral + "-" + string(iface) }

func newTestWatcher(t *testing.T, mutate func(*Config)) (*Watcher, *recorder) {
	t.Helper()
	bus := events.NewBus()
	rec := &recorder{}
	subscribeAll(bus, rec)
	cfg := Config{Bus: bus, CentralName: testCentral, InterfaceID: wireID, MaxAttempts: 3}
	if mutate != nil {
		mutate(&cfg)
	}
	w := New(cfg)
	t.Cleanup(w.Close)
	return w, rec
}

// clock hands out increasing event times one second apart.
type clock struct{ now time.Time }

func newClock() *clock { return &clock{now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)} }

func (c *clock) base() ccu.Base {
	c.now = c.now.Add(time.Second)
	return ccu.Base{Name: testCentral, Time: c.now}
}

func TestClientStateMapsEveryConnectionState(t *testing.T) {
	t.Parallel()
	cases := map[ccu.State]hmenum.ClientState{
		ccu.StateIdle:          hmenum.ClientStateCreated,
		ccu.StateWaitingForCCU: hmenum.ClientStateInitializing,
		ccu.StateRegistering:   hmenum.ClientStateConnecting,
		ccu.StateConnected:     hmenum.ClientStateConnected,
		ccu.StateReconnecting:  hmenum.ClientStateReconnecting,
		ccu.StateFailed:        hmenum.ClientStateFailed,
		ccu.StateStopped:       hmenum.ClientStateStopped,
	}
	for in, want := range cases {
		if got := ClientState(in); got != want {
			t.Errorf("ClientState(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestRecoveryStageMapsEveryStageByName(t *testing.T) {
	t.Parallel()
	for _, s := range []ccu.Stage{
		ccu.StageReadiness, ccu.StageProbe, ccu.StageCooldown, ccu.StageRegister, ccu.StageAfterReconnect,
	} {
		if got := RecoveryStage(s); string(got) != s.String() {
			t.Errorf("RecoveryStage(%s) = %q, want the go-hmrpc name %q", s, got, s.String())
		}
	}
	if got := RecoveryStage(ccu.Stage(0)); got != hmenum.RecoveryStageIdle {
		t.Errorf("RecoveryStage(0) = %q, want idle", got)
	}
}

func TestFailureReasonByCause(t *testing.T) {
	t.Parallel()
	authErr := hmrpc.ErrAuthFailure
	netErr := hmrpc.ErrNoConnection
	cases := []struct {
		name  string
		cause ccu.Cause
		err   error
		want  hmenum.FailureReason
	}{
		{"none", ccu.CauseNone, nil, hmenum.FailureReasonNone},
		{"requested reconnect is no failure", ccu.CauseReconnectRequested, nil, hmenum.FailureReasonNone},
		{"exhausted", ccu.CauseRecoveryExhausted, netErr, hmenum.FailureReasonExhausted},
		{"pong missed", ccu.CausePongMissed, nil, hmenum.FailureReasonTimeout},
		{"callback silence", ccu.CauseCallbackSilence, nil, hmenum.FailureReasonTimeout},
		{"registration refused credentials", ccu.CauseRegistrationFailed, authErr, hmenum.FailureReasonAuth},
		{"ping without connection", ccu.CausePingFailed, netErr, hmenum.FailureReasonNetwork},
		{"ping deadline", ccu.CausePingFailed, context.DeadlineExceeded, hmenum.FailureReasonTimeout},
		{"no callback host", ccu.CauseRegistrationFailed, ccu.ErrNoCallbackHost, hmenum.FailureReasonNetwork},
		{"not listed without error", ccu.CauseNotListed, nil, hmenum.FailureReasonNetwork},
		{"lite stream closed", ccu.CauseStreamClosed, nil, hmenum.FailureReasonNetwork},
	}
	for _, tc := range cases {
		if got := FailureReason(tc.cause, tc.err); got != tc.want {
			t.Errorf("%s: FailureReason(%s, %v) = %s, want %s", tc.name, tc.cause, tc.err, got, tc.want)
		}
	}
}

// TestWatcherTranslatesALossAndARecovery drives the sequence a connection
// reports for a lost interface that recovers on its second attempt, and
// checks every published event and the bookkeeping behind it.
func TestWatcherTranslatesALossAndARecovery(t *testing.T) {
	t.Parallel()
	w, rec := newTestWatcher(t, nil)
	c := newClock()
	const iface = "HmIP-RF"
	id := wireID(hmenum.InterfaceHmIPRF)
	attemptErr := errors.New("init: connection refused")

	for _, e := range []ccu.Event{
		ccu.ConnectionLost{Base: c.base(), Interface: iface, Cause: ccu.CausePongMissed},
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateConnected, To: ccu.StateReconnecting, Cause: ccu.CausePongMissed},
		ccu.RecoveryStarted{Base: c.base(), Interface: iface, Cause: ccu.CausePongMissed},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageReadiness},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageProbe},
		ccu.RecoveryAttempted{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageProbe, Err: attemptErr, NextDelay: 5 * time.Second},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 2, Stage: ccu.StageReadiness},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 2, Stage: ccu.StageRegister},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 2, Stage: ccu.StageAfterReconnect},
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateReconnecting, To: ccu.StateConnected},
		ccu.RecoveryCompleted{Base: c.base(), Interface: iface, Attempts: 2, Duration: 8 * time.Second},
	} {
		w.Notify(e)
	}
	w.Close()

	got := rec.events()
	want := []hmevent.Event{
		hmevent.ConnectionLostEvent{CentralName: testCentral, InterfaceID: id, Reason: hmenum.FailureReasonTimeout},
		hmevent.ClientStateChangedEvent{
			CentralName: testCentral, InterfaceID: id, Interface: hmenum.InterfaceHmIPRF,
			From: hmenum.ClientStateConnected, To: hmenum.ClientStateReconnecting, Reason: hmenum.FailureReasonTimeout,
		},
		// One start per attempt: the health tracker sets its recovery
		// flag on it, and every failed attempt clears it.
		hmevent.RecoveryStartedEvent{CentralName: testCentral, InterfaceID: id},
		hmevent.RecoveryStageChangedEvent{CentralName: testCentral, InterfaceID: id, From: hmenum.RecoveryStageIdle, To: hmenum.RecoveryStageReadiness},
		hmevent.RecoveryStageChangedEvent{CentralName: testCentral, InterfaceID: id, From: hmenum.RecoveryStageReadiness, To: hmenum.RecoveryStageProbe, DurationInOldStageMs: 1000},
		hmevent.RecoveryAttemptedEvent{
			CentralName: testCentral, InterfaceID: id, AttemptNumber: 1, MaxAttempts: 3,
			StageReached: hmenum.RecoveryStageProbe, ErrorMessage: attemptErr.Error(),
		},
		hmevent.RecoveryFailedEvent{
			CentralName: testCentral, InterfaceID: id, Reason: hmenum.FailureReasonNetwork, Attempts: 1,
			TotalDurationMs: 2000, LastStageReached: hmenum.RecoveryStageProbe,
		},
		hmevent.RecoveryStartedEvent{CentralName: testCentral, InterfaceID: id},
		hmevent.RecoveryStageChangedEvent{CentralName: testCentral, InterfaceID: id, From: hmenum.RecoveryStageIdle, To: hmenum.RecoveryStageReadiness},
		hmevent.RecoveryStageChangedEvent{CentralName: testCentral, InterfaceID: id, From: hmenum.RecoveryStageReadiness, To: hmenum.RecoveryStageRegister, DurationInOldStageMs: 1000},
		hmevent.RecoveryStageChangedEvent{CentralName: testCentral, InterfaceID: id, From: hmenum.RecoveryStageRegister, To: hmenum.RecoveryStageAfterReconnect, DurationInOldStageMs: 1000},
		hmevent.ClientStateChangedEvent{
			CentralName: testCentral, InterfaceID: id, Interface: hmenum.InterfaceHmIPRF,
			From: hmenum.ClientStateReconnecting, To: hmenum.ClientStateConnected, Reason: hmenum.FailureReasonNone,
		},
		hmevent.RecoveryAttemptedEvent{
			CentralName: testCentral, InterfaceID: id, AttemptNumber: 2, MaxAttempts: 3,
			StageReached: hmenum.RecoveryStageAfterReconnect, Success: true,
		},
		hmevent.RecoveryCompletedEvent{CentralName: testCentral, InterfaceID: id, Result: hmenum.RecoveryResultSuccess, Duration: 8000},
	}
	assertEvents(t, got, want)

	st, ok := w.RecoveryState(id)
	if !ok {
		t.Fatal("no recovery state recorded")
	}
	if st.InRecovery || st.Exhausted || st.Attempts != 2 || st.ConsecutiveFailures != 0 ||
		st.CurrentStage != hmenum.RecoveryStageIdle || st.LastSuccess.IsZero() {
		t.Errorf("state after recovery = %+v", st)
	}
	hist := w.History(id)
	if len(hist) != 2 || hist[0].Result != hmenum.RecoveryResultFailed || hist[0].Reason != hmenum.FailureReasonNetwork ||
		hist[0].Stage != hmenum.RecoveryStageProbe || hist[0].Duration != 2*time.Second ||
		hist[1].Result != hmenum.RecoveryResultSuccess || hist[1].Duration != 4*time.Second {
		t.Errorf("history = %+v", hist)
	}
}

// TestWatcherReportsExhaustionAndKeepsTheInterfaceInRecovery: recovery
// that reaches its cap is a manual-intervention failure, but the
// connection keeps trying at the heartbeat interval, so the interface is
// still in recovery until an attempt succeeds.
func TestWatcherReportsExhaustionAndKeepsTheInterfaceInRecovery(t *testing.T) {
	t.Parallel()
	w, rec := newTestWatcher(t, func(c *Config) { c.MaxAttempts = 1 })
	c := newClock()
	const iface = "BidCos-RF"
	id := wireID(hmenum.InterfaceBidCosRF)
	err := hmrpc.ErrNoConnection

	for _, e := range []ccu.Event{
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateRegistering, To: ccu.StateReconnecting, Cause: ccu.CauseRegistrationFailed, Err: err},
		ccu.RecoveryStarted{Base: c.base(), Interface: iface},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageReadiness},
		ccu.RecoveryAttempted{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageReadiness, Err: err},
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateReconnecting, To: ccu.StateFailed, Cause: ccu.CauseRecoveryExhausted, Err: err},
		ccu.RecoveryFailed{Base: c.base(), Interface: iface, Attempts: 1, Err: err},
	} {
		w.Notify(e)
	}
	w.Close()

	var exhausted *hmevent.RecoveryFailedEvent
	var failedState *hmevent.ClientStateChangedEvent
	for _, e := range rec.events() {
		switch e := e.(type) {
		case hmevent.RecoveryFailedEvent:
			if e.RequiresManualIntervention {
				exhausted = &e
			}
		case hmevent.ClientStateChangedEvent:
			if e.To == hmenum.ClientStateFailed {
				failedState = &e
			}
		}
	}
	if exhausted == nil {
		t.Fatal("no manual-intervention RecoveryFailedEvent published")
	}
	if exhausted.Reason != hmenum.FailureReasonExhausted || exhausted.Attempts != 1 ||
		exhausted.LastStageReached != hmenum.RecoveryStageReadiness || exhausted.TotalDurationMs != 4000 {
		t.Errorf("exhausted event = %+v", *exhausted)
	}
	if failedState == nil || failedState.Reason != hmenum.FailureReasonExhausted {
		t.Errorf("failed state transition = %+v, want reason exhausted", failedState)
	}
	st, _ := w.RecoveryState(id)
	if !st.InRecovery || !st.Exhausted || st.ConsecutiveFailures != 1 {
		t.Errorf("state after exhaustion = %+v, want in recovery and exhausted", st)
	}
	if !w.InRecovery() || !w.InRecoveryFor(id) {
		t.Error("the central does not report the exhausted interface as in recovery")
	}
}

func TestWatcherStopEndsRecovery(t *testing.T) {
	t.Parallel()
	w, _ := newTestWatcher(t, nil)
	c := newClock()
	w.Notify(ccu.StateChanged{Base: c.base(), Interface: "HmIP-RF", From: ccu.StateConnected, To: ccu.StateReconnecting})
	w.Notify(ccu.RecoveryStarted{Base: c.base(), Interface: "HmIP-RF"})
	w.Notify(ccu.StateChanged{Base: c.base(), Interface: "HmIP-RF", From: ccu.StateReconnecting, To: ccu.StateStopped})
	w.Close()
	if w.InRecovery() {
		t.Error("a stopped interface is still in recovery")
	}
}

func TestWatcherTranslatesSupervisionAndReliabilitySignals(t *testing.T) {
	t.Parallel()
	var (
		rtts      []time.Duration
		circuits  []hmenum.CircuitState
		coalesced []string
		phases    []ccu.ReadinessPhase
		rega      []bool
		ifaceSet  []string
	)
	w, rec := newTestWatcher(t, func(cfg *Config) {
		cfg.OnPongRTT = func(_ string, rtt time.Duration) { rtts = append(rtts, rtt) }
		cfg.OnCircuitChanged = func(_ string, _, to hmenum.CircuitState) { circuits = append(circuits, to) }
		cfg.OnCallCoalesced = func(id string) { coalesced = append(coalesced, id) }
		cfg.OnReadiness = func(p ccu.ReadinessPhase, _ string) { phases = append(phases, p) }
		cfg.OnReGaLiveness = func(alive bool, _ string) { rega = append(rega, alive) }
		cfg.OnInterfaceSetChanged = func(iface hmenum.Interface, appeared bool) {
			sign := "-"
			if appeared {
				sign = "+"
			}
			ifaceSet = append(ifaceSet, sign+string(iface))
		}
	})
	c := newClock()
	const iface = "HmIP-RF"
	id := wireID(hmenum.InterfaceHmIPRF)
	for _, e := range []ccu.Event{
		ccu.PongMissed{Base: c.base(), Interface: iface, Missed: 2},
		ccu.PongReceived{Base: c.base(), Interface: iface, RTT: 40 * time.Millisecond},
		// Followed missed PONGs: only a lower bound, not reported.
		ccu.PongReceived{Base: c.base(), Interface: iface, RTT: time.Millisecond, Missed: 1},
		ccu.CircuitChanged{Base: c.base(), Interface: iface, From: rpcrel.StateClosed, To: rpcrel.StateOpen},
		ccu.CallCoalesced{Base: c.base(), Interface: iface, Key: "getValue|A:1|STATE", Waiters: 2},
		ccu.RetryExhausted{Base: c.base(), Interface: iface, Method: "setValue", Attempts: 3},
		ccu.ReadinessChanged{Base: c.base(), Phase: ccu.ReadinessWaiting},
		ccu.ReGaLivenessChanged{Base: c.base(), Alive: false},
		ccu.InterfaceAppeared{Base: c.base(), Interface: "Logic"},
		ccu.InterfaceDisappeared{Base: c.base(), Interface: "Logic"},
	} {
		w.Notify(e)
	}
	w.Close()

	assertEvents(t, rec.events(), []hmevent.Event{
		hmevent.PingPongMismatchEvent{CentralName: testCentral, InterfaceID: id, MismatchType: hmenum.PingPongMismatchPending, PendingCount: 2},
		hmevent.CircuitBreakerStateChangedEvent{CentralName: testCentral, InterfaceID: id, From: hmenum.CircuitStateClosed, To: hmenum.CircuitStateOpen},
		hmevent.RequestCoalescedEvent{CentralName: testCentral, InterfaceID: id, Key: "getValue|A:1|STATE", Waiters: 2},
	})
	if len(rtts) != 1 || rtts[0] != 40*time.Millisecond {
		t.Errorf("RTTs = %v, want only the PONG that answered the latest ping", rtts)
	}
	if len(circuits) != 1 || circuits[0] != hmenum.CircuitStateOpen {
		t.Errorf("circuit hook = %v", circuits)
	}
	if len(coalesced) != 1 || coalesced[0] != id {
		t.Errorf("coalesce hook = %v", coalesced)
	}
	if len(phases) != 1 || phases[0] != ccu.ReadinessWaiting {
		t.Errorf("readiness hook = %v", phases)
	}
	if len(rega) != 1 || rega[0] {
		t.Errorf("ReGa hook = %v", rega)
	}
	if len(ifaceSet) != 2 || ifaceSet[0] != "+Logic" || ifaceSet[1] != "-Logic" {
		t.Errorf("interface-set hook = %v, want [+Logic -Logic]", ifaceSet)
	}
}

// TestWatcherNotifyDoesNotRunHandlers pins the property go-hmrpc requires
// of a watcher: Notify returns while a bus handler is still blocked, so a
// slow subscriber never holds up the connection's supervision.
func TestWatcherNotifyDoesNotRunHandlers(t *testing.T) {
	t.Parallel()
	bus := events.NewBus()
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	bus.Subscribe(func(hmevent.ConnectionLostEvent) {
		entered <- struct{}{}
		<-release
	})
	w := New(Config{Bus: bus, CentralName: testCentral})
	c := newClock()

	notified := make(chan struct{})
	go func() {
		w.Notify(ccu.ConnectionLost{Base: c.base(), Interface: "HmIP-RF"})
		w.Notify(ccu.ConnectionLost{Base: c.base(), Interface: "HmIP-RF"})
		close(notified)
	}()
	<-entered
	select {
	case <-notified:
	case <-time.After(5 * time.Second):
		t.Fatal("Notify blocked behind a bus handler")
	}
	close(release)
	<-entered
	w.Close()
}

func TestWatcherDropsEventsAfterClose(t *testing.T) {
	t.Parallel()
	w, _ := newTestWatcher(t, nil)
	w.Close()
	// A connection may still report while it shuts down; nothing drains
	// the queue any more, so it must not grow.
	w.Notify(ccu.ConnectionLost{Base: newClock().base(), Interface: "HmIP-RF"})
	w.mu.Lock()
	queued := len(w.queue)
	w.mu.Unlock()
	if queued != 0 {
		t.Errorf("%d events queued after Close", queued)
	}
}

// assertEvents compares published events with want, ignoring the
// timestamp every event carries.
func assertEvents(t *testing.T, got, want []hmevent.Event) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("published %d events, want %d:\n got  %+v\n want %+v", len(got), len(want), got, want)
	}
	for i := range want {
		if stripBase(got[i]) != stripBase(want[i]) {
			t.Errorf("event %d:\n got  %+v\n want %+v", i, got[i], want[i])
		}
	}
}

// stripBase zeroes the Base of the event types this package publishes.
func stripBase(e hmevent.Event) hmevent.Event {
	switch e := e.(type) {
	case hmevent.ClientStateChangedEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.ConnectionLostEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.RecoveryStartedEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.RecoveryStageChangedEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.RecoveryAttemptedEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.RecoveryFailedEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.RecoveryCompletedEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.PingPongMismatchEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.CircuitBreakerStateChangedEvent:
		e.Base = hmevent.Base{}
		return e
	case hmevent.RequestCoalescedEvent:
		e.Base = hmevent.Base{}
		return e
	default:
		return e
	}
}

// An unasked PONG reaches the observer under the daemon's id of the
// interface it was addressed to: the diagnosis recorder counts it per
// interface, and an event without the id is dropped there.
func TestObserveNamesTheInterfaceOfAnUnaskedPong(t *testing.T) {
	t.Parallel()
	var ids []string
	w, _ := newTestWatcher(t, func(cfg *Config) {
		cfg.Observe = func(id string, ev ccu.Event) {
			if _, ok := ev.(ccu.PongUnasked); ok {
				ids = append(ids, id)
			}
		}
	})
	c := newClock()
	w.Notify(ccu.PongUnasked{Base: c.base(), Interface: "HmIP-RF", ID: "x", Kind: ccu.UnaskedNotOwed})
	w.Close()
	if want := wireID(hmenum.InterfaceHmIPRF); len(ids) != 1 || ids[0] != want {
		t.Fatalf("observed ids %q, want [%q]", ids, want)
	}
}
