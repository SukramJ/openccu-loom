// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package generic

import (
	"context"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

type acceptingWriter struct{}

func (acceptingWriter) SetValue(context.Context, string, hmenum.Parameter, any, hmenum.CommandPriority) error {
	return nil
}

func newOutdatedReportLevel(t *testing.T, sends ...float64) *Float {
	t.Helper()
	f := NewFloat(Spec{
		Key: hmtypes.DataPointKey{ChannelAddress: "ABC:4", ParamsetKey: hmenum.ParamsetKeyValues, Parameter: "LEVEL"},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeFloat,
			Operations: hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent,
		},
		Writer: acceptingWriter{},
	})
	f.IgnoreOutdatedReports()
	f.OnEvent(0)
	for _, v := range sends {
		if err := f.sendAndObserve(context.Background(), v, v, hmenum.CommandPriorityHigh); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// TestOutdatedReportSettlesOnlyTheSendItConfirms pins what the diagnosis
// ring is told: the value from before the command settles nothing, a
// replaced target confirms its own send.
func TestOutdatedReportSettlesOnlyTheSendItConfirms(t *testing.T) {
	f := newOutdatedReportLevel(t, 0.8, 0.3)
	var settled []bool
	f.SetSettleSink(func(matched bool) { settled = append(settled, matched) })
	f.OnEvent(0)
	if len(settled) != 0 {
		t.Fatalf("the value from before the command settled %v", settled)
	}
	f.OnEvent(0.8)
	f.OnEvent(0.3)
	if want := []bool{true, true}; !slices.Equal(settled, want) {
		t.Fatalf("settled = %v, want %v", settled, want)
	}
	if f.IsOptimistic() {
		t.Fatal("the confirmation of the last target must end the optimistic value")
	}
}

// TestOutdatedReportKeepsUpdateSubscribersSilent pins that a held report is
// no change of the shown value.
func TestOutdatedReportKeepsUpdateSubscribersSilent(t *testing.T) {
	f := newOutdatedReportLevel(t, 0.8)
	var seen []float64
	f.OnUpdate(func(_, next float64) { seen = append(seen, next) })
	f.OnEvent(0)
	f.OnEvent(0.8)
	if want := []float64{0.8}; !slices.Equal(seen, want) {
		t.Fatalf("updates = %v, want %v", seen, want)
	}
}

// TestRollbackRestoresTheLevelReportedLast pins the end without a
// confirmation: the last report is shown, and the confirmed-update
// subscribers, who saw it while it was covered, are told again.
func TestRollbackRestoresTheLevelReportedLast(t *testing.T) {
	for name, tc := range map[string]struct {
		sends, reports []float64
		want           float64
	}{
		"replaced target":        {[]float64{0.8, 0.3}, []float64{0, 0.8}, 0.8},
		"target, one send short": {[]float64{0.8, 0.6, 0.3}, []float64{0.8, 0.3}, 0.3},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOutdatedReportLevel(t, tc.sends...)
			for _, v := range tc.reports {
				f.OnEvent(v)
			}
			var confirmed []float64
			f.OnConfirmedUpdate(func(_, next float64) { confirmed = append(confirmed, next) })
			f.rollback(RollbackReasonTimeout)
			if v, _ := f.Value(); v != tc.want {
				t.Fatalf("Value() = %v, want %v", v, tc.want)
			}
			if !slices.Equal(confirmed, []float64{tc.want}) {
				t.Fatalf("confirmed updates = %v, want [%v]", confirmed, tc.want)
			}
		})
	}
}

// TestEnumNameFromTheCCUResolvesToItsIndex covers the bulk read, where ReGa
// holds an ENUM value as its VALUE_LIST name.
func TestEnumNameFromTheCCUResolvesToItsIndex(t *testing.T) {
	newState := func(typ hmenum.ParameterType) *Sensor[int32] {
		return NewIntegerSensor(Spec{
			Key: hmtypes.DataPointKey{ChannelAddress: "ABC:2", ParamsetKey: hmenum.ParamsetKeyValues, Parameter: "VALVE_STATE"},
			Descriptor: hmproto.ParameterData{
				Type:       typ,
				Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
				ValueList:  []string{"STATE_NOT_AVAILABLE", "RUN_TO_START", "WAIT_FOR_ADAPTION"},
			},
		})
	}
	for name, idx := range map[string]int32{"STATE_NOT_AVAILABLE": 0, "WAIT_FOR_ADAPTION": 2} {
		for _, apply := range []func(*Sensor[int32]) bool{
			func(s *Sensor[int32]) bool { return s.OnSeedValue(name) },
			func(s *Sensor[int32]) bool { return s.OnWireValue(name) },
		} {
			s := newState(hmenum.ParameterTypeEnum)
			if !apply(s) {
				t.Fatalf("%s was refused", name)
			}
			if v, observed := s.Value(); !observed || v != idx {
				t.Fatalf("%s: Value() = %v (observed %v), want %d", name, v, observed, idx)
			}
		}
	}
	if newState(hmenum.ParameterTypeEnum).OnSeedValue("NO_SUCH_STATE") {
		t.Fatal("a name outside the VALUE_LIST must be refused")
	}
	if newState(hmenum.ParameterTypeInteger).OnSeedValue("RUN_TO_START") {
		t.Fatal("only an ENUM resolves names")
	}
}
