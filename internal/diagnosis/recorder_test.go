// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/ccu"
	"sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

const (
	tCentral = "ccu-a"
	tRF      = "ccu-a-HmIP-RF"
	tBidCos  = "ccu-a-BidCos-RF"
)

// harness is a recorder on a bus with every change it published.
type harness struct {
	t   *testing.T
	bus *events.Bus
	rec *Recorder

	mu      sync.Mutex
	changes []hmevent.Diagnosis
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, bus: events.NewBus()}
	h.bus.Subscribe(func(e hmevent.DiagnosisChangedEvent) {
		h.mu.Lock()
		h.changes = append(h.changes, e.Diagnosis)
		h.mu.Unlock()
	})
	h.rec = NewRecorder(tCentral, h.bus, mustCatalog(t))
	host := "192.0.2.10"
	h.rec.ObserveTopology(Topology{
		Host:           "ccu.example",
		AdvertisedHost: &host,
		Interfaces: []InterfaceTopology{
			{ID: tRF, ListenerBound: true, Port: 8120},
			{ID: tBidCos, ListenerBound: true, Port: 8120},
		},
	})
	return h
}

// last returns the latest change, failing when none was published.
func (h *harness) last() hmevent.Diagnosis {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.changes) == 0 {
		h.t.Fatal("no diagnosis change published")
	}
	return h.changes[len(h.changes)-1]
}

func (h *harness) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.changes)
}

// codes returns the open set as key → code.
func (h *harness) codes() map[string]string {
	out := map[string]string{}
	open := h.rec.Open()
	for i := range open {
		out[open[i].Key] = open[i].Code
	}
	return out
}

func connected(iface string) ccu.StateChanged {
	return ccu.StateChanged{Interface: iface, From: ccu.StateRegistering, To: ccu.StateConnected}
}

func TestOverduePongsAfterAnAcceptedInitOpenOneDiagnosisPerInterface(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	h.rec.ObserveConnection(tRF, ccu.PongMissed{Interface: "HmIP-RF", Missed: 1})
	if got := h.codes(); len(got) != 0 {
		t.Fatalf("one overdue PONG opened %v; the connection has not given up yet", got)
	}
	h.rec.ObserveConnection(tRF, ccu.PongMissed{Interface: "HmIP-RF", Missed: 3})
	h.rec.ObserveConnection(tRF, ccu.ConnectionLost{Interface: "HmIP-RF", Cause: ccu.CausePongMissed})

	d := h.last()
	if d.Code != CodeCallbackUnreachableFromCCU || d.State != hmevent.DiagnosisOpen {
		t.Fatalf("got %s/%s, want %s open", d.Code, d.State, CodeCallbackUnreachableFromCCU)
	}
	if d.Key != tCentral+"/"+KindCCUReachability+"/"+tRF || d.Scope.InterfaceID != tRF {
		t.Errorf("key %q scope %+v: want the interface-scoped key", d.Key, d.Scope)
	}
	if !d.Likely || d.Responsibility != "environment" {
		t.Errorf("likely=%v responsibility=%q: want the catalogue's facts", d.Likely, d.Responsibility)
	}
	if d.Placeholders[phAdvertisedHost] != "192.0.2.10" || d.Placeholders[phInterfaceID] != tRF {
		t.Errorf("placeholders %v", d.Placeholders)
	}
	if d.Since.IsZero() {
		t.Error("since not set")
	}

	// The recovery registers again: still no PONG, the condition stands.
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	if got := h.codes()[d.Key]; got != CodeCallbackUnreachableFromCCU {
		t.Fatalf("a re-registration without a PONG cleared the diagnosis (open %v)", h.codes())
	}
	// A PONG proves the callback path.
	h.rec.ObserveConnection(tRF, ccu.PongReceived{Interface: "HmIP-RF"})
	if got := h.last(); got.State != hmevent.DiagnosisCleared || got.Key != d.Key || got.Code != d.Code {
		t.Fatalf("got %+v, want %s cleared", got, d.Key)
	}
	if len(h.codes()) != 0 {
		t.Errorf("open set not empty: %v", h.codes())
	}
}

func TestACentralWideCodeIsOneDiagnosisForEveryInterface(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	authErr := fmt.Errorf("init: %w", hmerr.ErrAuthFailure)
	for _, id := range []string{tRF, tBidCos} {
		h.rec.ObserveConnection(id, ccu.StateChanged{To: ccu.StateReconnecting, Cause: ccu.CauseRegistrationFailed, Err: authErr})
	}
	got := h.codes()
	key := tCentral + "/" + KindCCUReachability
	if len(got) != 1 || got[key] != CodeCCUAuthRefused {
		t.Fatalf("open %v, want one %s under %s", got, CodeCCUAuthRefused, key)
	}
	if h.count() != 1 {
		t.Errorf("published %d changes for one condition", h.count())
	}
	// One interface recovers, the other still fails: the condition stands.
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	if h.codes()[key] != CodeCCUAuthRefused {
		t.Fatalf("open %v after one interface recovered", h.codes())
	}
	h.rec.ObserveConnection(tBidCos, connected("BidCos-RF"))
	if len(h.codes()) != 0 {
		t.Fatalf("open %v after every interface recovered", h.codes())
	}
}

func TestTheBootMarkerOpensCCUBootingThroughTheBus(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.bus.Publish(hmevent.CentralLivenessProbedEvent{CentralName: "other", Outcome: hmenum.LivenessNotServing})
	if len(h.codes()) != 0 {
		t.Fatal("another central's liveness opened a diagnosis here")
	}
	h.bus.Publish(hmevent.CentralLivenessProbedEvent{CentralName: tCentral, Outcome: hmenum.LivenessNotServing})
	if got := h.codes()[tCentral+"/"+KindCCUReachability]; got != CodeCCUBooting {
		t.Fatalf("open %v, want %s", h.codes(), CodeCCUBooting)
	}
	h.bus.Publish(hmevent.CentralLivenessProbedEvent{CentralName: tCentral, Outcome: hmenum.LivenessServing})
	if len(h.codes()) != 0 {
		t.Fatalf("open %v after the marker served", h.codes())
	}
}

func TestACodeChangeOnOneKeyReplacesTheCode(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	netErr := fmt.Errorf("dial: %w", hmerr.ErrNoConnection)
	h.rec.ObserveConnection(tRF, ccu.StateChanged{To: ccu.StateReconnecting, Cause: ccu.CausePingFailed, Err: netErr})
	key := tCentral + "/" + KindCCUReachability
	if h.codes()[key] != CodeCCUUnreachable {
		t.Fatalf("open %v", h.codes())
	}
	h.rec.ObserveConnection(tRF, ccu.RecoveryFailed{Interface: "HmIP-RF", Err: netErr})
	if d := h.last(); d.Key != key || d.Code != CodeRecoveryExhausted || d.State != hmevent.DiagnosisOpen {
		t.Fatalf("got %+v, want %s open on %s", d, CodeRecoveryExhausted, key)
	}
	if len(h.codes()) != 1 {
		t.Errorf("open %v: a code change must replace, not add", h.codes())
	}
}

func TestUnboundListenerAndMissingCallbackHost(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.rec.ObserveTopology(Topology{Interfaces: []InterfaceTopology{{ID: tRF, Port: 8120}}})
	d := h.last()
	if d.Code != CodeCallbackPortUnavailable || d.Placeholders[phPort] != "8120" {
		t.Fatalf("got %+v", d)
	}
	h.rec.ObserveTopology(Topology{Interfaces: []InterfaceTopology{{ID: tRF, ListenerBound: true, Port: 8120}}})
	h.rec.ObserveConnection(tRF, ccu.StateChanged{To: ccu.StateReconnecting, Cause: ccu.CauseRegistrationFailed, Err: ccu.ErrNoCallbackHost})
	if got := h.codes()[tCentral+"/"+KindCCUReachability]; got != CodeCallbackHostUndetermined {
		t.Fatalf("open %v, want %s", h.codes(), CodeCallbackHostUndetermined)
	}
}

func TestACCUErrorCallbackLastsUntilTheNextRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	h.rec.ObserveCCUError(tRF, -1, "fault")
	d := h.last()
	if d.Code != CodeCCUReportedError || d.Placeholders[phCCUErrorCode] != "-1" || d.Placeholders[phCCUErrorMsg] != "fault" {
		t.Fatalf("got %+v", d)
	}
	h.rec.ObserveConnection(tRF, ccu.PongReceived{Interface: "HmIP-RF"})
	if len(h.codes()) != 1 {
		t.Fatal("a PONG cleared a CCU error report")
	}
	h.rec.ObserveConnection(tRF, ccu.StateChanged{To: ccu.StateReconnecting, Cause: ccu.CauseReconnectRequested})
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	if len(h.codes()) != 0 {
		t.Fatalf("open %v after a re-registration", h.codes())
	}
}

func TestTheBreakerOpensAndClosesCircuitOpen(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	h.rec.ObserveConnection(tRF, ccu.CircuitChanged{Interface: "HmIP-RF", From: reliability.StateClosed, To: reliability.StateOpen})
	if h.last().Code != CodeCircuitOpen {
		t.Fatalf("got %+v", h.last())
	}
	h.rec.ObserveConnection(tRF, ccu.CircuitChanged{Interface: "HmIP-RF", From: reliability.StateHalfOpen, To: reliability.StateClosed})
	if len(h.codes()) != 0 {
		t.Fatalf("open %v after the breaker closed", h.codes())
	}
}

// TestARetryExhaustedCallOpensUntilThatMethodSucceeds: a call that fails
// on its last attempt opens call-retry-exhausted with its method; a
// successful call of another method leaves it open, one of the same
// method on the interface closes it, and a timeout outranks it.
func TestARetryExhaustedCallOpensUntilThatMethodSucceeds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	obs := h.rec.CallObserver(func(string) string { return tRF })
	succeed := func(method string) {
		obs.End(obs.Start(context.Background(), hmrpc.Context{Method: method, Interface: "HmIP-RF"}), hmrpc.Result{})
	}
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	h.rec.ObserveConnection(tRF, ccu.RetryExhausted{Interface: "HmIP-RF", Method: "getParamset", Attempts: 3})
	d := h.last()
	if d.Code != CodeCallRetryExhausted || d.Placeholders[phMethod] != "getParamset" || d.Scope.InterfaceID != tRF {
		t.Fatalf("got %+v", d)
	}
	succeed("getValue")
	if h.codes()[d.Key] != CodeCallRetryExhausted {
		t.Fatalf("open %v after another method succeeded", h.codes())
	}
	h.rec.ObserveConnection(tRF, ccu.ConnectionLost{Interface: "HmIP-RF", Cause: ccu.CausePingFailed, Err: context.DeadlineExceeded})
	if got := h.codes(); got[d.Key] == CodeCallRetryExhausted {
		t.Fatalf("a timeout does not outrank the exhausted call: %v", got)
	}
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	if h.codes()[d.Key] != CodeCallRetryExhausted {
		t.Fatalf("the exhausted call did not survive the reconnect: %v", h.codes())
	}
	succeed("getParamset")
	if len(h.codes()) != 0 {
		t.Fatalf("open %v after the method succeeded", h.codes())
	}
}

func TestAStoppedConnectionIsCancelledAndCloseClearsEverything(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.rec.ObserveConnection(tRF, ccu.StateChanged{From: ccu.StateConnected, To: ccu.StateStopped})
	if h.last().Code != CodeCancelled {
		t.Fatalf("got %+v", h.last())
	}
	h.rec.Close()
	if d := h.last(); d.State != hmevent.DiagnosisCleared || d.Code != CodeCancelled {
		t.Fatalf("got %+v, want cancelled cleared", d)
	}
	n := h.count()
	h.rec.ObserveConnection(tRF, ccu.StateChanged{To: ccu.StateReconnecting, Cause: ccu.CausePingFailed, Err: errors.New("x")})
	if h.count() != n || len(h.rec.Open()) != 0 {
		t.Fatal("a closed recorder still records")
	}
}

// Two PONGs under the own id that no ping owed raise
// callback-shared-registration; another client's PONGs never count, and a
// new registration starts the count afresh.
func TestUnaskedOwnPongsRaiseASharedRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	for range 5 {
		h.rec.ObserveConnection(tRF, ccu.PongUnasked{Interface: "HmIP-RF", ID: "other-HmIP-RF", Kind: ccu.UnaskedForeignID})
	}
	h.rec.ObserveConnection(tRF, ccu.PongUnasked{Interface: "HmIP-RF", ID: tRF, Kind: ccu.UnaskedNotOwed})
	if got := h.codes(); len(got) != 0 {
		t.Fatalf("foreign PONGs and one own unasked PONG opened %v", got)
	}
	h.rec.ObserveConnection(tRF, ccu.PongUnasked{Interface: "HmIP-RF", ID: tRF, Kind: ccu.UnaskedNotOwed})
	d := h.last()
	if d.Code != CodeCallbackSharedRegistration || d.State != hmevent.DiagnosisOpen || d.Scope.InterfaceID != tRF {
		t.Fatalf("got %s/%s scope %+v, want %s open on %s", d.Code, d.State, d.Scope, CodeCallbackSharedRegistration, tRF)
	}
	if d.Placeholders[phInterfaceID] != tRF {
		t.Errorf("placeholders %v", d.Placeholders)
	}
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	if got := h.last(); got.State != hmevent.DiagnosisCleared || got.Code != CodeCallbackSharedRegistration {
		t.Fatalf("a new registration left %+v, want the diagnosis cleared", got)
	}
}
