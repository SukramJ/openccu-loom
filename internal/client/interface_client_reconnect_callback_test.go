// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Tests for InterfaceClient reconnect-attempt tracking,
// and the state gate of callback liveness.

package client

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

func newMinimalIC(t *testing.T) *InterfaceClient {
	t.Helper()
	ic, err := New(Config{
		Supervision: testSupervision{},
		CentralName: "test",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return ic
}

// ---------------------------------------------------------------------------
// — ReconnectAttempts counter
// ---------------------------------------------------------------------------

func TestReconnectAttemptsInitiallyZero(t *testing.T) {
	t.Parallel()
	ic := newMinimalIC(t)
	if got := ic.ReconnectAttempts(); got != 0 {
		t.Errorf("ReconnectAttempts() = %d; want 0", got)
	}
}

func TestSetReconnectAttempts(t *testing.T) {
	t.Parallel()
	ic := newMinimalIC(t)
	ic.SetReconnectAttempts(3)
	if got := ic.ReconnectAttempts(); got != 3 {
		t.Errorf("ReconnectAttempts() = %d; want 3", got)
	}
}

func TestIncrementReconnectAttempts(t *testing.T) {
	t.Parallel()
	ic := newMinimalIC(t)
	n := ic.IncrementReconnectAttempts()
	if n != 1 {
		t.Errorf("IncrementReconnectAttempts() = %d; want 1", n)
	}
	n = ic.IncrementReconnectAttempts()
	if n != 2 {
		t.Errorf("IncrementReconnectAttempts() = %d; want 2", n)
	}
	ic.SetReconnectAttempts(0)
	if got := ic.ReconnectAttempts(); got != 0 {
		t.Errorf("after reset: ReconnectAttempts() = %d; want 0", got)
	}
}

// ---------------------------------------------------------------------------
// — IsCallbackAlive: the state gate
// ---------------------------------------------------------------------------

// TestIsCallbackAliveFollowsTheClientState pins that callback liveness is
// read off the client state the supervising connection drives: FAILED and
// RECONNECTING answer false, every other state true, whatever the
// last-callback timestamp says.
func TestIsCallbackAliveFollowsTheClientState(t *testing.T) {
	t.Parallel()
	ic := newMinimalIC(t)
	if !ic.IsCallbackAlive() {
		t.Error("IsCallbackAlive() = false on a fresh client; want true")
	}
	for _, tc := range []struct {
		state hmenum.ClientState
		want  bool
	}{
		{hmenum.ClientStateConnected, true},
		{hmenum.ClientStateReconnecting, false},
		{hmenum.ClientStateFailed, false},
		{hmenum.ClientStateDisconnected, true},
	} {
		ic.FollowConnectionState(tc.state, hmenum.FailureReasonNone)
		if got := ic.IsCallbackAlive(); got != tc.want {
			t.Errorf("IsCallbackAlive() in %s = %v; want %v", tc.state, got, tc.want)
		}
	}
}
