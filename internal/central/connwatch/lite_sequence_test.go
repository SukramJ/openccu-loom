// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package connwatch

import (
	"errors"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/ccu"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// The sequences below are the ones go-hmrpc v0.2.4's openccu-lite
// connection reports (ccu/lite.go, liteSettle and liteConnected): its
// read-back runs recovery stages and reports failed attempts also when the
// interface was never lost, without RecoveryStarted or RecoveryCompleted.

// TestLiteBootIsNoRecovery: the first read-back after the box says hello
// runs its stages from waiting_for_ccu and ends connected. Nothing of it
// is a recovery.
func TestLiteBootIsNoRecovery(t *testing.T) {
	t.Parallel()
	w, rec := newTestWatcher(t, nil)
	c := newClock()
	const iface = "HmIP-RF"
	id := wireID(hmenum.InterfaceHmIPRF)
	for _, e := range []ccu.Event{
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateIdle, To: ccu.StateWaitingForCCU},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister},
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateWaitingForCCU, To: ccu.StateConnected},
	} {
		w.Notify(e)
	}
	w.Close()

	for _, e := range rec.events() {
		switch e.(type) {
		case hmevent.RecoveryStartedEvent, hmevent.RecoveryStageChangedEvent:
			t.Errorf("boot read-back published %T", e)
		}
	}
	if w.InRecovery() {
		t.Error("a cleanly booted lite interface is in recovery")
	}
	if st, _ := w.RecoveryState(id); st.CurrentAttempt != 0 || st.CurrentStage != hmenum.RecoveryStageIdle {
		t.Errorf("state after boot = %+v", st)
	}
}

// TestLiteBootFailureClearsOnConnect: a first read-back that exhausts its
// attempts leaves the interface failed without a loss, so no
// RecoveryCompleted follows when it connects later. The connect alone
// must end recovery and exhaustion.
func TestLiteBootFailureClearsOnConnect(t *testing.T) {
	t.Parallel()
	w, _ := newTestWatcher(t, func(c *Config) { c.MaxAttempts = 1 })
	c := newClock()
	const iface = "HmIP-RF"
	id := wireID(hmenum.InterfaceHmIPRF)
	err := errors.New("handler listDevices: boom")
	for _, e := range []ccu.Event{
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateIdle, To: ccu.StateWaitingForCCU},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister},
		ccu.RecoveryAttempted{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister, Err: err},
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateWaitingForCCU, To: ccu.StateFailed, Cause: ccu.CauseRecoveryExhausted, Err: err},
		ccu.RecoveryFailed{Base: c.base(), Interface: iface, Attempts: 1, Err: err},
	} {
		w.Notify(e)
	}
	// A heartbeat attempt later succeeds.
	w.Notify(ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 2, Stage: ccu.StageRegister})
	w.Notify(ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateFailed, To: ccu.StateConnected})
	w.Close()

	st, _ := w.RecoveryState(id)
	if st.InRecovery || st.Exhausted || st.ConsecutiveFailures != 0 || st.CurrentAttempt != 0 {
		t.Errorf("state after the late connect = %+v, want out of recovery", st)
	}
}

// TestLiteBootFailureIsRecovery: a first read-back that exhausts its
// attempts moves the interface from waiting_for_ccu straight to failed.
// It is in recovery from there, and exhausted, although it was never
// reconnecting.
func TestLiteBootFailureIsRecovery(t *testing.T) {
	t.Parallel()
	w, _ := newTestWatcher(t, func(c *Config) { c.MaxAttempts = 1 })
	c := newClock()
	const iface = "HmIP-RF"
	err := errors.New("handler listDevices: boom")
	for _, e := range []ccu.Event{
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateIdle, To: ccu.StateWaitingForCCU},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister},
		ccu.RecoveryAttempted{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister, Err: err},
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateWaitingForCCU, To: ccu.StateFailed, Cause: ccu.CauseRecoveryExhausted, Err: err},
	} {
		w.Notify(e)
	}
	w.Close()
	st, _ := w.RecoveryState(wireID(hmenum.InterfaceHmIPRF))
	if !st.InRecovery || !st.Exhausted {
		t.Errorf("state after a failed boot read-back = %+v, want in recovery and exhausted", st)
	}
}

// TestLiteConnectedReadBackFailureIsNoRecoveryFailure: a resync whose
// read-back fails while the interface stays connected reports a failed
// attempt. It must not be published as a failed recovery, which would
// mark the interface unhealthy with nothing to clear it.
func TestLiteConnectedReadBackFailureIsNoRecoveryFailure(t *testing.T) {
	t.Parallel()
	w, rec := newTestWatcher(t, nil)
	c := newClock()
	const iface = "HmIP-RF"
	id := wireID(hmenum.InterfaceHmIPRF)
	for _, e := range []ccu.Event{
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateWaitingForCCU, To: ccu.StateConnected},
		ccu.RecoveryAttempted{
			Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister,
			Err: errors.New("handler newDevices: boom"), NextDelay: time.Second,
		},
	} {
		w.Notify(e)
	}
	w.Close()

	var attempted int
	for _, e := range rec.events() {
		switch e.(type) {
		case hmevent.RecoveryFailedEvent:
			t.Errorf("a connected read-back failure was published as %T", e)
		case hmevent.RecoveryAttemptedEvent:
			attempted++
		}
	}
	if attempted != 1 {
		t.Errorf("%d RecoveryAttemptedEvents, want the attempt's diagnostics once", attempted)
	}
	st, _ := w.RecoveryState(id)
	if st.InRecovery || st.ConsecutiveFailures != 0 || !st.NextRetryAfter.IsZero() {
		t.Errorf("state after a connected read-back failure = %+v", st)
	}
}

// TestLiteAttemptNumbersRestartWithinOneRecovery: the lite connection
// numbers the attempts of every settle from 1, so two attempts in a row
// can both be number 1. The second must still start its own clock.
func TestLiteAttemptNumbersRestartWithinOneRecovery(t *testing.T) {
	t.Parallel()
	w, _ := newTestWatcher(t, nil)
	c := newClock()
	const iface = "HmIP-RF"
	id := wireID(hmenum.InterfaceHmIPRF)
	err := errors.New("boom")
	for _, e := range []ccu.Event{
		ccu.ConnectionLost{Base: c.base(), Interface: iface, Cause: ccu.CauseStreamClosed},
		ccu.StateChanged{Base: c.base(), Interface: iface, From: ccu.StateConnected, To: ccu.StateReconnecting, Cause: ccu.CauseStreamClosed},
		ccu.RecoveryStarted{Base: c.base(), Interface: iface, Cause: ccu.CauseStreamClosed},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister},
		ccu.RecoveryAttempted{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister, Err: err, NextDelay: time.Second},
	} {
		w.Notify(e)
	}
	// The stream drops for a while, then a new settle starts at 1 again.
	c.now = c.now.Add(time.Hour)
	w.Notify(ccu.RecoveryStageChanged{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister})
	w.Notify(ccu.RecoveryAttempted{Base: c.base(), Interface: iface, Attempt: 1, Stage: ccu.StageRegister, Err: err, NextDelay: time.Second})
	w.Close()

	hist := w.History(id)
	if len(hist) != 2 {
		t.Fatalf("history = %+v, want two attempts", hist)
	}
	if hist[1].Duration != time.Second {
		t.Errorf("second attempt took %s, want 1s — it counted the time the stream was down", hist[1].Duration)
	}
}
