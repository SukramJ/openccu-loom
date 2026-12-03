// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package client

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// newTestClient returns a minimal InterfaceClient for state-helper tests.
func newTestClientForState(t *testing.T) *InterfaceClient {
	t.Helper()
	c, err := New(Config{
		Supervision: testSupervision{},
		CentralName: "test",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestIsAvailableConnected verifies IsAvailable returns true only in
// CONNECTED or RECONNECTING state.
func TestIsAvailableConnected(t *testing.T) {
	c := newTestClientForState(t)
	for _, s := range []hmenum.ClientState{
		hmenum.ClientStateCreated,
		hmenum.ClientStateInitializing,
		hmenum.ClientStateInitialized,
		hmenum.ClientStateConnecting,
		hmenum.ClientStateDisconnected,
		hmenum.ClientStateStopping,
		hmenum.ClientStateStopped,
		hmenum.ClientStateFailed,
	} {
		c.SetState(s)
		if c.IsAvailable() {
			t.Errorf("IsAvailable() = true for state %s; want false", s)
		}
	}
	for _, s := range []hmenum.ClientState{
		hmenum.ClientStateConnected,
		hmenum.ClientStateReconnecting,
	} {
		c.SetState(s)
		if !c.IsAvailable() {
			t.Errorf("IsAvailable() = false for state %s; want true", s)
		}
	}
}

// TestIsConnectedOnlyWhenConnected verifies IsConnected is true exactly
// in CONNECTED state ().
func TestIsConnectedOnlyWhenConnected(t *testing.T) {
	c := newTestClientForState(t)

	c.SetState(hmenum.ClientStateConnected)
	if !c.IsConnected() {
		t.Error("IsConnected() = false; want true in CONNECTED state")
	}
	c.SetState(hmenum.ClientStateReconnecting)
	if c.IsConnected() {
		t.Error("IsConnected() = true for RECONNECTING; want false")
	}
	c.SetState(hmenum.ClientStateDisconnected)
	if c.IsConnected() {
		t.Error("IsConnected() = true for DISCONNECTED; want false")
	}
}

// TestIsFailedAndIsStopped verifies IsFailed / IsStopped predicates
// ().
func TestIsFailedAndIsStopped(t *testing.T) {
	c := newTestClientForState(t)

	c.SetState(hmenum.ClientStateFailed)
	if !c.IsFailed() {
		t.Error("IsFailed() = false; want true in FAILED state")
	}
	if c.IsStopped() {
		t.Error("IsStopped() = true in FAILED state; want false")
	}

	c.SetState(hmenum.ClientStateStopped)
	if !c.IsStopped() {
		t.Error("IsStopped() = false; want true in STOPPED state")
	}
	if c.IsFailed() {
		t.Error("IsFailed() = true in STOPPED state; want false")
	}
}

// TestCanReconnect verifies CanReconnect only allows reconnect from
// DISCONNECTED or FAILED.
func TestCanReconnect(t *testing.T) {
	c := newTestClientForState(t)

	for _, s := range []hmenum.ClientState{
		hmenum.ClientStateDisconnected,
		hmenum.ClientStateFailed,
	} {
		c.SetState(s)
		if !c.CanReconnect() {
			t.Errorf("CanReconnect() = false for %s; want true", s)
		}
	}
	for _, s := range []hmenum.ClientState{
		hmenum.ClientStateCreated,
		hmenum.ClientStateInitializing,
		hmenum.ClientStateConnected,
		hmenum.ClientStateReconnecting,
		hmenum.ClientStateStopped,
	} {
		c.SetState(s)
		if c.CanReconnect() {
			t.Errorf("CanReconnect() = true for %s; want false", s)
		}
	}
}
