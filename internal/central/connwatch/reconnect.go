// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package connwatch

import (
	"context"
	"fmt"
	"strings"

	"sukramj.dev/go-hmrpc/ccu"
)

// Reconnecter is the part of ccu.Connection a reconnect request needs.
type Reconnecter interface {
	Reconnect(name string) error
}

// waiter is one pending [Watcher.Reconnect]. It is settled by the first
// event about its interface reported after the request was made, or by
// [Watcher.Close].
type waiter struct {
	iface string
	after uint64 // the report position at registration
	done  chan error
}

// Reconnect asks conn to register the interface name again and waits for
// the outcome: nil once the interface is connected, the attempt's error
// when a recovery attempt fails, an error when the connection stops, or
// ctx's error. The connection keeps recovering after a failed attempt; the
// error tells the requester only that this attempt did not succeed.
//
// The watcher must be the connection's Watcher. Only events reported after
// the request count: a Connected still queued from before cannot answer
// it. The name is matched without regard to case, as the connection looks
// it up. An openccu-lite interface the box reports down reports nothing
// until the box brings it back, so the request then waits for ctx; so does
// a request whose watcher is closed meanwhile, which is answered with
// ccu.ErrClosed.
func (w *Watcher) Reconnect(ctx context.Context, conn Reconnecter, name string) error {
	wt, ok := w.addWaiter(name)
	if !ok {
		return fmt.Errorf("reconnect %s: %w", name, ccu.ErrClosed)
	}
	defer w.removeWaiter(wt)
	if err := conn.Reconnect(name); err != nil {
		return err
	}
	select {
	case err := <-wt.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// addWaiter registers a waiter positioned after every event reported so
// far; false once the watcher is closed. It registers under the same lock
// Close takes to mark the watcher closed, so a waiter is either refused
// or answered by Close.
func (w *Watcher) addWaiter(name string) (*waiter, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, false
	}
	wt := &waiter{iface: name, after: w.seq, done: make(chan error, 1)}
	w.waitMu.Lock()
	w.waiters[wt] = struct{}{}
	w.waitMu.Unlock()
	return wt, true
}

// removeWaiter forgets wt.
func (w *Watcher) removeWaiter(wt *waiter) {
	w.waitMu.Lock()
	delete(w.waiters, wt)
	w.waitMu.Unlock()
}

// settle answers the waiters q decides.
func (w *Watcher) settle(q queued) {
	iface, decided, outcome := reconnectOutcome(q.ev)
	if !decided {
		return
	}
	w.waitMu.Lock()
	defer w.waitMu.Unlock()
	for wt := range w.waiters {
		if !strings.EqualFold(wt.iface, iface) || q.seq <= wt.after {
			continue
		}
		select {
		case wt.done <- outcome:
		default: // already answered
		}
		delete(w.waiters, wt)
	}
}

// reconnectOutcome reports whether e decides a reconnect request for its
// interface, and how: a nil outcome is success.
func reconnectOutcome(e ccu.Event) (iface string, decided bool, outcome error) {
	switch e := e.(type) {
	case ccu.StateChanged:
		switch e.To {
		case ccu.StateConnected:
			return e.Interface, true, nil
		case ccu.StateStopped:
			return e.Interface, true, fmt.Errorf("reconnect %s: %w", e.Interface, ccu.ErrClosed)
		case ccu.StateIdle, ccu.StateWaitingForCCU, ccu.StateRegistering, ccu.StateReconnecting, ccu.StateFailed:
			// Not an outcome: the interface is on its way, or gave up and
			// keeps trying, and a failed attempt reports its own error.
		}
	case ccu.RecoveryAttempted:
		return e.Interface, true, fmt.Errorf("reconnect %s: attempt %d failed at stage %s: %w",
			e.Interface, e.Attempt, e.Stage, e.Err)
	}
	return "", false, nil
}

// closeWaiters answers every pending request with ccu.ErrClosed.
func (w *Watcher) closeWaiters() {
	w.waitMu.Lock()
	defer w.waitMu.Unlock()
	for wt := range w.waiters {
		select {
		case wt.done <- fmt.Errorf("reconnect %s: %w", wt.iface, ccu.ErrClosed):
		default:
		}
		delete(w.waiters, wt)
	}
}
