// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Tests for InterfaceClient state management:
// StateMachine FailureMessage FailureReason,
// Enabled/Disable/Enable RPCServerType/RPCServerTypeForInterface,
// TransitionTo CanTransitionTo.

package client

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func newStateManagementIC(t *testing.T) *InterfaceClient {
	t.Helper()
	c, err := New(Config{
		Supervision: testSupervision{},
		CentralName: "central-a",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ---------------------------------------------------------------------------
// Lifecycle state
// ---------------------------------------------------------------------------

func TestClientStartsInCreated(t *testing.T) {
	c := newStateManagementIC(t)
	if got := c.ClientState(); got != hmenum.ClientStateCreated {
		t.Fatalf("ClientState() = %s; want %s", got, hmenum.ClientStateCreated)
	}
}

// ---------------------------------------------------------------------------
// FailureReason follows the connection
// ---------------------------------------------------------------------------

func TestFailureReasonFollowsTheConnection(t *testing.T) {
	c := newStateManagementIC(t)

	if got := c.FailureReason(); got != hmenum.FailureReasonNone {
		t.Errorf("FailureReason() = %s; want %s before any report", got, hmenum.FailureReasonNone)
	}

	c.FollowConnectionState(hmenum.ClientStateFailed, hmenum.FailureReasonNetwork)
	if got := c.ClientState(); got != hmenum.ClientStateFailed {
		t.Errorf("ClientState() = %s; want %s", got, hmenum.ClientStateFailed)
	}
	if got := c.FailureReason(); got != hmenum.FailureReasonNetwork {
		t.Errorf("FailureReason() = %s; want %s", got, hmenum.FailureReasonNetwork)
	}

	// The reason of the last failure stays after the interface is back.
	c.FollowConnectionState(hmenum.ClientStateConnected, hmenum.FailureReasonNone)
	if got := c.FailureReason(); got != hmenum.FailureReasonNetwork {
		t.Errorf("FailureReason() = %s after reconnect; want %s", got, hmenum.FailureReasonNetwork)
	}

	// A failure reported without a reason is unknown, not none.
	c.FollowConnectionState(hmenum.ClientStateFailed, hmenum.FailureReasonNone)
	if got := c.FailureReason(); got != hmenum.FailureReasonUnknown {
		t.Errorf("FailureReason() = %s for a failure without reason; want %s", got, hmenum.FailureReasonUnknown)
	}
}

// ---------------------------------------------------------------------------
// Enabled / Disable / Enable
// ---------------------------------------------------------------------------

func TestEnabledDefaultsTrue(t *testing.T) {
	c := newStateManagementIC(t)
	if !c.Enabled() {
		t.Error("Enabled() = false for fresh client; want true")
	}
}

func TestDisablePreventsCall(t *testing.T) {
	c := newStateManagementIC(t)
	c.Disable()

	if c.Enabled() {
		t.Error("Enabled() = true after Disable(); want false")
	}

	_, err := c.Call(context.Background(), "ping", nil, hmenum.CommandPriorityHigh)
	if err == nil {
		t.Error("Call() succeeded on disabled client; want error")
	}
}

func TestEnableRestoresCall(t *testing.T) {
	c := newStateManagementIC(t)
	c.Disable()
	c.Enable()

	if !c.Enabled() {
		t.Error("Enabled() = false after Enable(); want true")
	}

	_, err := c.Call(context.Background(), "ping", nil, hmenum.CommandPriorityHigh)
	if err != nil {
		t.Errorf("Call() after Enable() returned error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// RPCServerType / RPCServerTypeForInterface
// ---------------------------------------------------------------------------

func TestRPCServerTypeHmIPRF(t *testing.T) {
	c, _ := New(Config{
		Supervision: testSupervision{},
		CentralName: "c",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	if got := c.RPCServerType(); got != hmenum.RPCServerTypeXMLRPC {
		t.Errorf("RPCServerType(HmIP-RF) = %s; want %s", got, hmenum.RPCServerTypeXMLRPC)
	}
}

func TestRPCServerTypeCUxD(t *testing.T) {
	c, _ := New(Config{
		Supervision: testSupervision{},
		CentralName: "c",
		Interface:   hmenum.InterfaceCUxD,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	if got := c.RPCServerType(); got != hmenum.RPCServerTypeBINRPC {
		t.Errorf("RPCServerType(CUxD) = %s; want %s", got, hmenum.RPCServerTypeBINRPC)
	}
}

func TestRPCServerTypeForInterfaceTable(t *testing.T) {
	cases := []struct {
		iface hmenum.Interface
		want  hmenum.RPCServerType
	}{
		{hmenum.InterfaceHmIPRF, hmenum.RPCServerTypeXMLRPC},
		{hmenum.InterfaceBidCosRF, hmenum.RPCServerTypeXMLRPC},
		{hmenum.InterfaceBidCosWired, hmenum.RPCServerTypeXMLRPC},
		{hmenum.InterfaceVirtualDevices, hmenum.RPCServerTypeXMLRPC},
		{hmenum.InterfaceCUxD, hmenum.RPCServerTypeBINRPC},
	}
	for _, tc := range cases {
		if got := RPCServerTypeForInterface(tc.iface); got != tc.want {
			t.Errorf("RPCServerTypeForInterface(%s) = %s; want %s", tc.iface, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// TransitionTo / CanTransitionTo delegates
// ---------------------------------------------------------------------------
