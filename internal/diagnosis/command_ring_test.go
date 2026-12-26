// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

const (
	tDev     = "KEQ0000001"
	tChannel = tDev + ":1"
)

// commandHarness is a recorder whose device model is a map the test sets.
type commandHarness struct {
	bus   *events.Bus
	rec   *Recorder
	flags map[string]DeviceFlags
	start time.Time
}

func newCommandHarness(t *testing.T) *commandHarness {
	t.Helper()
	h := &commandHarness{bus: events.NewBus(), flags: map[string]DeviceFlags{}, start: time.Now().Add(-time.Second)}
	h.rec = NewRecorder(tCentral, h.bus, mustCatalog(t), WithDeviceLookup(func(iface, dev string) (DeviceFlags, bool) {
		f, ok := h.flags[iface+"/"+dev]
		return f, ok
	}))
	t.Cleanup(h.rec.Close)
	return h
}

func (h *commandHarness) write(iface hmenum.Interface, method string, err error, params ...any) {
	h.rec.ObserveWrite(Write{
		InterfaceID: tBidCos, Interface: iface, Method: method, Params: params,
		Started: time.Now(), Duration: time.Millisecond, Err: err, Surface: hmenum.SurfaceMatter,
	})
}

func (h *commandHarness) views(t *testing.T) []commandView {
	t.Helper()
	return h.rec.commands.window(tDev, nil, h.start, time.Now().Add(time.Second), h.rec.devices)
}

func valuesKey(param string) hmtypes.DataPointKey {
	return hmtypes.DataPointKey{InterfaceID: tBidCos, ChannelAddress: tChannel, ParamsetKey: hmenum.ParamsetKeyValues, Parameter: param}
}

func fault(code int, msg string) error {
	return fmt.Errorf("setValue: %w", &hmrpc.Fault{Code: hmrpc.FaultCode(code), Message: msg})
}

// TestCommandRingClassifiesEachWrite drives one write per case through the
// recorder, with the bus events and device flags that follow it, and checks
// the code the cut gives it.
func TestCommandRingClassifiesEachWrite(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		flags    DeviceFlags
		write    func(h *commandHarness)
		after    func(h *commandHarness)
		wantCode string
		wantOut  CommandOutcome
		wantConf Confirmation
	}{
		{
			name:  "ok and settled by a matching event",
			write: func(h *commandHarness) { h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", true) },
			after: func(h *commandHarness) {
				h.bus.Publish(hmevent.DataPointOptimisticSettledEvent{Key: valuesKey("STATE"), Matched: true})
			},
			wantOut:  OutcomeOK,
			wantConf: ConfirmationConfirmed,
		},
		{
			name:  "ok and rolled back after the optimistic window",
			write: func(h *commandHarness) { h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", true) },
			after: func(h *commandHarness) {
				h.bus.Publish(hmevent.DataPointOptimisticRolledBackEvent{Key: valuesKey("STATE"), Reason: hmenum.RollbackReasonTimeout})
			},
			wantCode: CodeCommandUnconfirmed,
			wantOut:  OutcomeOK,
			wantConf: ConfirmationUnconfirmed,
		},
		{
			name:  "ok and contradicted by the CCU",
			write: func(h *commandHarness) { h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", true) },
			after: func(h *commandHarness) {
				h.bus.Publish(hmevent.DataPointOptimisticSettledEvent{Key: valuesKey("STATE"), Matched: false})
			},
			wantOut:  OutcomeOK,
			wantConf: confirmationContradicted,
		},
		{
			name: "fault -1 and UNREACH rising after the write",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", fault(-1, "Failure"), tChannel, "STATE", true)
			},
			after: func(h *commandHarness) {
				h.bus.Publish(hmevent.DataPointValueChangedEvent{
					Key:      hmtypes.DataPointKey{InterfaceID: tBidCos, ChannelAddress: tDev + ":0", ParamsetKey: hmenum.ParamsetKeyValues, Parameter: "UNREACH"},
					NewValue: hmtypes.BoolValue(true),
				})
			},
			wantCode: CodeCommandDeviceNotAnswering,
			wantOut:  OutcomeFault,
			wantConf: ConfirmationNone,
		},
		{
			name: "fault -1 on a reachable device",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", fault(-1, "Failure"), tChannel, "STATE", true)
			},
			wantCode: CodeCommandCCUReportedError,
			wantOut:  OutcomeFault,
			wantConf: ConfirmationNone,
		},
		{
			name: "master write left pending by the device",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "putParamset", nil, tDev+":0", "MASTER", map[string]any{"CYCLIC_INFO_MSG": true})
			},
			after: func(h *commandHarness) {
				h.flags[tBidCos+"/"+tDev] = DeviceFlags{ConfigPending: true}
			},
			wantCode: CodeCommandConfigPending,
			wantOut:  OutcomeOK,
			wantConf: ConfirmationNone,
		},
		{
			name:  "a wake-up device without burst",
			flags: DeviceFlags{RxMode: int(hmenum.RxModeConfig | hmenum.RxModeWakeup)},
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "SETPOINT", 21.0)
			},
			wantCode: CodeCommandQueuedForWakeup,
			wantOut:  OutcomeOK,
			wantConf: confirmationPending,
		},
		{
			name: "receive mode wakeup passed with the call",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "SETPOINT", 21.0, string(hmenum.CommandRxModeWakeup))
			},
			wantCode: CodeCommandQueuedForWakeup,
			wantOut:  OutcomeOK,
			wantConf: confirmationPending,
		},
		{
			name: "a tier refusal of an openccu-lite box",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", &hmrpc.Fault{Code: -1, Message: "not permitted: setValue needs rpc:operate"}, tChannel, "STATE", true)
			},
			wantCode: CodeCommandPermissionDenied,
			wantOut:  OutcomePermissionDenied,
			wantConf: ConfirmationNone,
		},
		{
			name: "a lost reply",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", hmerr.ErrReplyLost, tChannel, "STATE", true)
			},
			wantCode: CodeCommandReplyLost,
			wantOut:  OutcomeReplyLost,
			wantConf: ConfirmationNone,
		},
		{
			name: "superseded in the throttle",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", rpcrel.ErrSuperseded, tChannel, "STATE", true)
			},
			wantCode: CodeCommandShed,
			wantOut:  OutcomeShed,
			wantConf: ConfirmationNone,
		},
		{
			name: "a deadline",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", context.DeadlineExceeded, tChannel, "STATE", true)
			},
			wantCode: CodeCommandTimeout,
			wantOut:  OutcomeTimeout,
			wantConf: ConfirmationNone,
		},
		{
			name: "cancelled by its caller: not the CCU's answer, no code",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", context.Canceled, tChannel, "STATE", true)
			},
			wantOut: OutcomeCancelled,
			// A cancelled write raises nothing: the CCU was not asked.
			wantConf: ConfirmationNone,
		},
		{
			name: "an error the record has no value for",
			write: func(h *commandHarness) {
				h.write(hmenum.InterfaceBidCosRF, "setValue", errors.New("client: disabled"), tChannel, "STATE", true)
			},
			wantOut:  OutcomeError,
			wantConf: ConfirmationNone,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCommandHarness(t)
			h.flags[tBidCos+"/"+tDev] = tc.flags
			tc.write(h)
			if tc.after != nil {
				tc.after(h)
			}
			got := h.views(t)
			if len(got) != 1 {
				t.Fatalf("views = %d, want 1", len(got))
			}
			v := got[0]
			if v.code != tc.wantCode || v.outcome != tc.wantOut || v.confirmation != tc.wantConf {
				t.Errorf("code %q outcome %q confirmation %q, want %q %q %q", v.code, v.outcome, v.confirmation, tc.wantCode, tc.wantOut, tc.wantConf)
			}
			if v.surface != hmenum.SurfaceMatter {
				t.Errorf("surface %q", v.surface)
			}
		})
	}
}

// TestCommandRingSettlesPendingWritesInOrder pins that an event settles the
// oldest pending write of its data point, and a rollback every one.
func TestCommandRingSettlesPendingWritesInOrder(t *testing.T) {
	t.Parallel()
	h := newCommandHarness(t)
	for range 3 {
		h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", true)
	}
	h.bus.Publish(hmevent.DataPointOptimisticSettledEvent{Key: valuesKey("STATE"), Matched: true})
	h.bus.Publish(hmevent.DataPointOptimisticRolledBackEvent{Key: valuesKey("STATE"), Reason: hmenum.RollbackReasonTimeout})
	got := h.views(t)
	want := []Confirmation{ConfirmationConfirmed, ConfirmationUnconfirmed, ConfirmationUnconfirmed}
	for i, v := range got {
		if v.confirmation != want[i] {
			t.Errorf("write %d: %q, want %q", i, v.confirmation, want[i])
		}
	}
}

// TestCommandRingWindowSelectsTarget pins the cut's target: device and
// channel, and the time window.
func TestCommandRingWindowSelectsTarget(t *testing.T) {
	t.Parallel()
	h := newCommandHarness(t)
	h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", true)
	h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tDev+":2", "STATE", true)
	h.write(hmenum.InterfaceBidCosRF, "setValue", nil, "OTHER00001:1", "STATE", true)
	one := 1
	end := time.Now().Add(time.Second)
	if n := len(h.rec.commands.window(tDev, nil, h.start, end, nil)); n != 2 {
		t.Errorf("device: %d writes, want 2", n)
	}
	if n := len(h.rec.commands.window(tDev, &one, h.start, end, nil)); n != 1 {
		t.Errorf("channel 1: %d writes, want 1", n)
	}
	if n := len(h.rec.commands.window(tDev, nil, end, end.Add(time.Minute), nil)); n != 0 {
		t.Errorf("a later window: %d writes, want 0", n)
	}
}

// TestCommandRingKeepsASettleThatCameBeforeItsWrite pins the order a CCU
// may push in: the event a write caused arrives before the write's reply,
// so the settle reaches the ring before the write does. The write takes
// it up; a settle from before the write was sent is not its.
func TestCommandRingKeepsASettleThatCameBeforeItsWrite(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		sentAgo time.Duration
		want    Confirmation
	}{
		{"settle after the send", time.Second, ConfirmationConfirmed},
		{"settle before the send", -time.Second, confirmationPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCommandHarness(t)
			h.bus.Publish(hmevent.DataPointOptimisticSettledEvent{Key: valuesKey("STATE"), Matched: true})
			h.rec.ObserveWrite(Write{
				InterfaceID: tBidCos, Interface: hmenum.InterfaceBidCosRF, Method: "setValue",
				Params: []any{tChannel, "STATE", true}, Started: time.Now().Add(-tc.sentAgo),
				Duration: time.Millisecond, Surface: hmenum.SurfaceREST,
			})
			vs := h.views(t)
			if len(vs) != 1 || vs[0].confirmation != tc.want {
				t.Fatalf("views = %+v, want one write %s", vs, tc.want)
			}
		})
	}
}
