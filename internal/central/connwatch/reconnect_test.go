// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package connwatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/ccu"
)

// fakeConn reports the events a connection reports after Reconnect, on a
// goroutine of its own as the real one does.
type fakeConn struct {
	w      *Watcher
	err    error
	events []ccu.Event
}

func (f *fakeConn) Reconnect(string) error {
	if f.err != nil {
		return f.err
	}
	go func() {
		for _, e := range f.events {
			f.w.Notify(e)
		}
	}()
	return nil
}

func TestReconnectWaitsForTheInterfaceToConnect(t *testing.T) {
	t.Parallel()
	w := New(Config{})
	t.Cleanup(w.Close)
	c := newClock()
	conn := &fakeConn{w: w, events: []ccu.Event{
		ccu.ConnectionLost{Base: c.base(), Interface: "HmIP-RF", Cause: ccu.CauseReconnectRequested},
		// Another interface connecting does not answer the request.
		ccu.StateChanged{Base: c.base(), Interface: "BidCos-RF", To: ccu.StateConnected},
		ccu.RecoveryStageChanged{Base: c.base(), Interface: "HmIP-RF", Attempt: 1, Stage: ccu.StageRegister},
		ccu.StateChanged{Base: c.base(), Interface: "HmIP-RF", From: ccu.StateReconnecting, To: ccu.StateConnected},
	}}
	if err := w.Reconnect(context.Background(), conn, "HmIP-RF"); err != nil {
		t.Fatalf("Reconnect = %v, want nil", err)
	}
}

func TestReconnectReturnsTheFailedAttempt(t *testing.T) {
	t.Parallel()
	w := New(Config{})
	t.Cleanup(w.Close)
	c := newClock()
	cause := errors.New("connection refused")
	conn := &fakeConn{w: w, events: []ccu.Event{
		ccu.RecoveryAttempted{Base: c.base(), Interface: "HmIP-RF", Attempt: 1, Stage: ccu.StageProbe, Err: cause},
	}}
	err := w.Reconnect(context.Background(), conn, "HmIP-RF")
	if !errors.Is(err, cause) {
		t.Fatalf("Reconnect = %v, want the attempt's error", err)
	}
}

func TestReconnectFailsWhenTheConnectionStops(t *testing.T) {
	t.Parallel()
	w := New(Config{})
	t.Cleanup(w.Close)
	conn := &fakeConn{w: w, events: []ccu.Event{
		ccu.StateChanged{Base: newClock().base(), Interface: "HmIP-RF", To: ccu.StateStopped},
	}}
	if err := w.Reconnect(context.Background(), conn, "HmIP-RF"); !errors.Is(err, ccu.ErrClosed) {
		t.Fatalf("Reconnect = %v, want ccu.ErrClosed", err)
	}
}

func TestReconnectReturnsTheRequestError(t *testing.T) {
	t.Parallel()
	w := New(Config{})
	t.Cleanup(w.Close)
	conn := &fakeConn{w: w, err: ccu.ErrUnknownInterface}
	if err := w.Reconnect(context.Background(), conn, "Nope"); !errors.Is(err, ccu.ErrUnknownInterface) {
		t.Fatalf("Reconnect = %v, want ccu.ErrUnknownInterface", err)
	}
}

// TestReconnectIgnoresEventsReportedBeforeTheRequest: a Connected still
// queued from before the request says nothing about it.
func TestReconnectIgnoresEventsReportedBeforeTheRequest(t *testing.T) {
	t.Parallel()
	block := make(chan struct{})
	w := New(Config{OnReadiness: func(ccu.ReadinessPhase, string) { <-block }})
	t.Cleanup(w.Close)
	c := newClock()
	// Hold the dispatcher so the old Connected is still queued when the
	// request is made.
	w.Notify(ccu.ReadinessChanged{Base: c.base(), Phase: ccu.ReadinessReady})
	w.Notify(ccu.StateChanged{Base: c.base(), Interface: "HmIP-RF", To: ccu.StateConnected})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	// The request is registered before conn.Reconnect runs; releasing the
	// dispatcher from there drains the old Connected only afterwards.
	conn := releasingConn{release: func() { close(block) }}
	go func() { result <- w.Reconnect(ctx, conn, "HmIP-RF") }()
	if err := <-result; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Reconnect = %v, want to keep waiting past a Connected reported before the request", err)
	}
}

// releasingConn runs release as its Reconnect and reports nothing.
type releasingConn struct{ release func() }

func (c releasingConn) Reconnect(string) error {
	c.release()
	return nil
}

// TestReconnectMatchesTheNameWithoutCase: the connection looks names up
// without regard to case and reports its own spelling.
func TestReconnectMatchesTheNameWithoutCase(t *testing.T) {
	t.Parallel()
	w := New(Config{})
	t.Cleanup(w.Close)
	conn := &fakeConn{w: w, events: []ccu.Event{
		ccu.StateChanged{Base: newClock().base(), Interface: "HmIP-RF", To: ccu.StateConnected},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.Reconnect(ctx, conn, "hmip-rf"); err != nil {
		t.Fatalf("Reconnect = %v, want nil", err)
	}
}

// TestCloseAnswersAPendingReconnect: a request in flight when the watcher
// closes is answered instead of waiting for its context.
func TestCloseAnswersAPendingReconnect(t *testing.T) {
	t.Parallel()
	w := New(Config{})
	result := make(chan error, 1)
	conn := releasingConn{release: func() { go w.Close() }}
	go func() { result <- w.Reconnect(context.Background(), conn, "HmIP-RF") }()
	select {
	case err := <-result:
		if !errors.Is(err, ccu.ErrClosed) {
			t.Fatalf("Reconnect = %v, want ccu.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Reconnect still waits after Close")
	}
}

func TestReconnectAfterCloseIsRefused(t *testing.T) {
	t.Parallel()
	w := New(Config{})
	w.Close()
	called := false
	conn := releasingConn{release: func() { called = true }}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := w.Reconnect(ctx, conn, "HmIP-RF"); !errors.Is(err, ccu.ErrClosed) {
		t.Fatalf("Reconnect = %v, want ccu.ErrClosed", err)
	}
	if called {
		t.Error("a closed watcher still asked the connection to reconnect")
	}
}
