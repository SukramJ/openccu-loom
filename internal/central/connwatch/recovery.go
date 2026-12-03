// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package connwatch

import (
	"time"

	"sukramj.dev/go-hmrpc/ccu"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// historySize bounds the recovery history kept per interface.
const historySize = 20

// HistoryEntry is one finished recovery attempt.
type HistoryEntry struct {
	StartedAt time.Time
	Duration  time.Duration
	Result    hmenum.RecoveryResult
	// Reason is the failure reason of a failed attempt; empty on success.
	Reason hmenum.FailureReason
	// Stage is the stage a failed attempt failed in, or the last stage a
	// successful one ran.
	Stage hmenum.RecoveryStage
}

// RecoveryState is the recovery bookkeeping of one interface, rebuilt
// from the connection's events.
type RecoveryState struct {
	InterfaceID string
	// InRecovery is true while the interface is reconnecting or failed —
	// from the loss of a registration, or a failed first registration,
	// until it is connected again or the connection stops. It includes the
	// heartbeat attempts after recovery gave up.
	InRecovery bool
	// Exhausted is true once recovery reached its attempt cap, until the
	// interface is connected again.
	Exhausted bool
	// Attempts counts every finished recovery attempt; ConsecutiveFailures
	// the failed ones since the interface was last connected.
	Attempts            int
	ConsecutiveFailures int
	// CurrentAttempt is the number of the attempt in progress; zero
	// between attempts.
	CurrentAttempt int
	// CurrentStage is the stage of the attempt in progress; idle between
	// attempts.
	CurrentStage   hmenum.RecoveryStage
	LastAttempt    time.Time
	LastSuccess    time.Time
	NextRetryAfter time.Time
}

// ifaceRecovery is the mutable bookkeeping behind [RecoveryState].
//
// Whether an interface is in recovery is read from its state, never from
// the recovery events alone: an openccu-lite interface runs the same
// stages for its first read-back at boot and for a read-back while it is
// connected, and neither is a recovery (the lite connection reports
// stages and failed attempts there, but no RecoveryStarted and no
// RecoveryCompleted).
type ifaceRecovery struct {
	state RecoveryState

	recoveryStart time.Time // RecoveryStarted
	attemptStart  time.Time // first stage of the latest attempt
	stageEntered  time.Time
	lastStage     hmenum.RecoveryStage // the stage the latest attempt reached
	history       []HistoryEntry
}

// enter records the interface state the connection reported.
func (r *ifaceRecovery) enter(s ccu.State, cause ccu.Cause) {
	switch s {
	case ccu.StateReconnecting:
		r.state.InRecovery = true
	case ccu.StateFailed:
		r.state.InRecovery = true
		if cause == ccu.CauseRecoveryExhausted {
			r.state.Exhausted = true
		}
	case ccu.StateConnected:
		r.state.InRecovery = false
		r.state.Exhausted = false
		r.state.ConsecutiveFailures = 0
		r.endAttempt()
	case ccu.StateIdle, ccu.StateWaitingForCCU, ccu.StateRegistering, ccu.StateStopped:
		r.state.InRecovery = false
		r.endAttempt()
	}
}

// endAttempt leaves the attempt in progress, if any.
func (r *ifaceRecovery) endAttempt() {
	r.state.CurrentAttempt = 0
	r.state.CurrentStage = hmenum.RecoveryStageIdle
	r.state.NextRetryAfter = time.Time{}
}

// appendHistory adds e, keeping the newest [historySize] entries.
func (r *ifaceRecovery) appendHistory(e HistoryEntry) {
	r.history = append(r.history, e)
	if len(r.history) > historySize {
		r.history = r.history[len(r.history)-historySize:]
	}
}

// withRecovery runs fn on the bookkeeping of interfaceID under the lock,
// creating it on first use.
func (w *Watcher) withRecovery(interfaceID string, fn func(r *ifaceRecovery)) {
	w.recMu.Lock()
	defer w.recMu.Unlock()
	r, ok := w.rec[interfaceID]
	if !ok {
		r = &ifaceRecovery{state: RecoveryState{InterfaceID: interfaceID, CurrentStage: hmenum.RecoveryStageIdle}}
		w.rec[interfaceID] = r
	}
	fn(r)
}

// RecoveryState returns the bookkeeping of interfaceID; false when the
// interface has reported nothing yet.
func (w *Watcher) RecoveryState(interfaceID string) (RecoveryState, bool) {
	w.recMu.RLock()
	defer w.recMu.RUnlock()
	r, ok := w.rec[interfaceID]
	if !ok {
		return RecoveryState{}, false
	}
	return r.state, true
}

// RecoveryStates returns the bookkeeping of every interface, keyed by
// interface id.
func (w *Watcher) RecoveryStates() map[string]RecoveryState {
	w.recMu.RLock()
	defer w.recMu.RUnlock()
	out := make(map[string]RecoveryState, len(w.rec))
	for id, r := range w.rec {
		out[id] = r.state
	}
	return out
}

// History returns the finished attempts of interfaceID, oldest first.
func (w *Watcher) History(interfaceID string) []HistoryEntry {
	w.recMu.RLock()
	defer w.recMu.RUnlock()
	r, ok := w.rec[interfaceID]
	if !ok {
		return nil
	}
	return append([]HistoryEntry(nil), r.history...)
}

// InRecoveryFor reports whether interfaceID is in recovery.
func (w *Watcher) InRecoveryFor(interfaceID string) bool {
	st, _ := w.RecoveryState(interfaceID)
	return st.InRecovery
}

// InRecovery reports whether any interface of the central is in recovery.
func (w *Watcher) InRecovery() bool {
	w.recMu.RLock()
	defer w.recMu.RUnlock()
	for _, r := range w.rec {
		if r.state.InRecovery {
			return true
		}
	}
	return false
}

// recoveryStarted notes when the recovery began. It publishes nothing:
// the daemon reports a start per attempt (see [Watcher.recoveryStageChanged]).
func (w *Watcher) recoveryStarted(e ccu.RecoveryStarted) {
	w.withRecovery(w.interfaceID(e.Interface), func(r *ifaceRecovery) {
		r.recoveryStart = e.Time
		r.endAttempt()
	})
}

// recoveryStageChanged publishes the stage an attempt entered.
//
// The first stage of every attempt is reported as a transition from idle
// with no time spent there, preceded by a [hmevent.RecoveryStartedEvent]:
// each attempt is a recovery run of its own, as it was before the
// connection moved to go-hmrpc, and the health tracker sets its recovery
// flag on that event while every failed run clears it.
//
// Stages outside a recovery (an openccu-lite read-back at boot or while
// connected) are not published.
func (w *Watcher) recoveryStageChanged(e ccu.RecoveryStageChanged) {
	id := w.interfaceID(e.Interface)
	to := RecoveryStage(e.Stage)
	var (
		from     hmenum.RecoveryStage
		inOld    time.Duration
		recovery bool
		started  bool
	)
	w.withRecovery(id, func(r *ifaceRecovery) {
		if !r.state.InRecovery {
			return
		}
		recovery = true
		if r.state.CurrentAttempt == 0 {
			// A failed attempt ends with CurrentAttempt reset, so a new
			// attempt is recognised even when the connection numbers it
			// as the previous one (openccu-lite restarts at 1).
			started = true
			r.state.CurrentAttempt = max(e.Attempt, 1)
			r.attemptStart = e.Time
			r.stageEntered = e.Time
		}
		from = r.state.CurrentStage
		inOld = max(e.Time.Sub(r.stageEntered), 0)
		r.state.CurrentStage = to
		r.stageEntered = e.Time
		r.lastStage = to
	})
	if !recovery || w.cfg.Bus == nil {
		return
	}
	if started {
		w.cfg.Bus.Publish(hmevent.RecoveryStartedEvent{
			Base:        hmevent.NewBaseAt(e.Time),
			CentralName: w.cfg.CentralName,
			InterfaceID: id,
		})
	}
	w.cfg.Bus.Publish(hmevent.RecoveryStageChangedEvent{
		Base:                 hmevent.NewBaseAt(e.Time),
		CentralName:          w.cfg.CentralName,
		InterfaceID:          id,
		From:                 from,
		To:                   to,
		DurationInOldStageMs: inOld.Milliseconds(),
	})
}

// recoveryAttempted records a failed attempt.
//
// In recovery it is published twice: as the attempt's diagnostics and as a
// failed recovery run, which is what every attempt was before the
// connection moved to go-hmrpc. Outside a recovery (an openccu-lite
// read-back at boot or while connected) only the diagnostics are
// published: the interface was not lost, and a failed run would mark it
// unhealthy with nothing to clear that again.
func (w *Watcher) recoveryAttempted(e ccu.RecoveryAttempted) {
	id := w.interfaceID(e.Interface)
	stage := RecoveryStage(e.Stage)
	reason := errorReason(e.Err)
	var (
		took     time.Duration
		recovery bool
	)
	w.withRecovery(id, func(r *ifaceRecovery) {
		recovery = r.state.InRecovery
		if !recovery {
			return
		}
		start := r.attemptStart
		if start.IsZero() || r.state.CurrentAttempt == 0 {
			start = e.Time
		}
		took = max(e.Time.Sub(start), 0)
		r.state.Attempts++
		r.state.ConsecutiveFailures++
		r.state.LastAttempt = e.Time
		r.endAttempt()
		if e.NextDelay > 0 {
			r.state.NextRetryAfter = e.Time.Add(e.NextDelay)
		}
		r.lastStage = stage
		r.appendHistory(HistoryEntry{
			StartedAt: start, Duration: took, Result: hmenum.RecoveryResultFailed, Reason: reason, Stage: stage,
		})
	})
	if w.cfg.Bus == nil {
		return
	}
	msg := ""
	if e.Err != nil {
		msg = e.Err.Error()
	}
	w.cfg.Bus.Publish(hmevent.RecoveryAttemptedEvent{
		Base:          hmevent.NewBaseAt(e.Time),
		CentralName:   w.cfg.CentralName,
		InterfaceID:   id,
		AttemptNumber: e.Attempt,
		MaxAttempts:   w.cfg.MaxAttempts,
		StageReached:  stage,
		Success:       false,
		ErrorMessage:  msg,
	})
	if !recovery {
		return
	}
	w.cfg.Bus.Publish(hmevent.RecoveryFailedEvent{
		Base:             hmevent.NewBaseAt(e.Time),
		CentralName:      w.cfg.CentralName,
		InterfaceID:      id,
		Reason:           reason,
		Attempts:         e.Attempt,
		TotalDurationMs:  took.Milliseconds(),
		LastStageReached: stage,
	})
}

// recoveryFailed records that recovery gave up. The interface stays in
// recovery: the connection keeps trying at the heartbeat interval.
func (w *Watcher) recoveryFailed(e ccu.RecoveryFailed) {
	id := w.interfaceID(e.Interface)
	var stage hmenum.RecoveryStage
	var took time.Duration
	w.withRecovery(id, func(r *ifaceRecovery) {
		r.state.Exhausted = true
		stage = r.lastStage
		if !r.recoveryStart.IsZero() {
			took = max(e.Time.Sub(r.recoveryStart), 0)
		}
	})
	if w.cfg.Bus == nil {
		return
	}
	w.cfg.Bus.Publish(hmevent.RecoveryFailedEvent{
		Base:                       hmevent.NewBaseAt(e.Time),
		CentralName:                w.cfg.CentralName,
		InterfaceID:                id,
		Reason:                     hmenum.FailureReasonExhausted,
		Attempts:                   e.Attempts,
		TotalDurationMs:            took.Milliseconds(),
		LastStageReached:           stage,
		RequiresManualIntervention: true,
	})
}

// recoveryCompleted records the successful attempt. The interface left
// recovery with the StateChanged to connected the connection reports just
// before.
func (w *Watcher) recoveryCompleted(e ccu.RecoveryCompleted) {
	id := w.interfaceID(e.Interface)
	var stage hmenum.RecoveryStage
	w.withRecovery(id, func(r *ifaceRecovery) {
		start := r.attemptStart
		if start.IsZero() {
			start = e.Time
		}
		stage = r.lastStage
		r.state.Attempts++
		r.state.LastAttempt = e.Time
		r.state.LastSuccess = e.Time
		r.attemptStart = time.Time{}
		r.appendHistory(HistoryEntry{
			StartedAt: start, Duration: max(e.Time.Sub(start), 0), Result: hmenum.RecoveryResultSuccess, Stage: stage,
		})
	})
	if w.cfg.Bus == nil {
		return
	}
	w.cfg.Bus.Publish(hmevent.RecoveryAttemptedEvent{
		Base:          hmevent.NewBaseAt(e.Time),
		CentralName:   w.cfg.CentralName,
		InterfaceID:   id,
		AttemptNumber: e.Attempts,
		MaxAttempts:   w.cfg.MaxAttempts,
		StageReached:  stage,
		Success:       true,
	})
	w.cfg.Bus.Publish(hmevent.RecoveryCompletedEvent{
		Base:        hmevent.NewBaseAt(e.Time),
		CentralName: w.cfg.CentralName,
		InterfaceID: id,
		Result:      hmenum.RecoveryResultSuccess,
		Duration:    int(e.Duration / time.Millisecond),
	})
}
