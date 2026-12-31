// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package cover

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"

	windowcoveringspec "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/datatype"
)

// lastCombined returns the value of the last combined write, "" without one.
func lastCombined(w *putWriter) string {
	cc := w.combinedCalls()
	if len(cc) == 0 {
		return ""
	}
	value, _ := cc[len(cc)-1].value.(string)
	return value
}

// TestBlindOpenAndCloseDriveBothAxes pins that open and close move the slats
// too. A blind lowered with its slats held at an angle stops short of the
// closed end and stays partly open, and a second close then changes nothing.
func TestBlindOpenAndCloseDriveBothAxes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		service     string
		kind        BlindKind
		level, tilt float64
		want        string
	}{
		{"close from above", "close", BlindKindIP, 0.20, 0.73, "L2=0,L=0"},
		{"close with only the slats open", "close", BlindKindIP, 0, 0.5, "L2=0,L=0"},
		{"close when closed", "close", BlindKindIP, 0, 0, ""},
		{"open from below", "open", BlindKindIP, 0.20, 0.30, "L2=100,L=100"},
		{"open with only the slats closed", "open", BlindKindIP, 1, 0, "L2=100,L=100"},
		{"open when open", "open", BlindKindIP, 1, 1, ""},
		{"classic close", "close", BlindKindHM, 0.20, 0.73, "0x00,0x00"},
		{"classic open", "open", BlindKindHM, 0.20, 0.30, "0xc8,0xc8"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &putWriter{}
			b := newBlindRig(t, "VCU9000001:1", w, BlindCaps, tc.kind)
			confirmLevels(t, b, tc.level, tc.tilt)
			if err := b.Invoke(context.Background(), tc.service, nil, hmenum.CommandPriorityHigh); err != nil {
				t.Fatalf("%s: %v", tc.service, err)
			}
			if got := lastCombined(w); got != tc.want {
				t.Errorf("combined write = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBlindMatterLiftLimitHoldsTheSlats pins the difference between Matter's
// two ways down: DownOrClose names both axes, GoToLiftPercentage to the limit
// only the lift, so the slats keep their angle.
func TestBlindMatterLiftLimitHoldsTheSlats(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		command datatype.CommandID
		request any
		want    string
	}{
		{"DownOrClose", windowcoveringspec.CmdDownOrClose, nil, "L2=0,L=0"},
		{"UpOrOpen", windowcoveringspec.CmdUpOrOpen, nil, "L2=100,L=100"},
		{
			"GoToLiftPercentage closed", windowcoveringspec.CmdGoToLiftPercentage,
			windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 10000},
			"L2=60,L=0",
		},
		{
			"GoToLiftPercentage open", windowcoveringspec.CmdGoToLiftPercentage,
			windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 0},
			"L2=60,L=100",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &putWriter{}
			b := newBlindRig(t, "VCU9000001:1", w, BlindCaps, BlindKindIP)
			confirmLevels(t, b, 0.4, 0.6)
			srv := matterServers(t, b)[0]
			if _, err := srv.MatterInvoke(context.Background(), tc.command, tc.request); err != nil {
				t.Fatalf("invoke: %v", err)
			}
			if got := lastCombined(w); got != tc.want {
				t.Errorf("combined write = %q, want %q", got, tc.want)
			}
		})
	}
}

// newModelBlind builds the blind of a model through the registered HmIP
// constructor, which decides from the model whether the height can be held.
func newModelBlind(t *testing.T, model string, w Writer) *Blind {
	t.Helper()
	d := device.New(device.Config{InterfaceID: "HmIP-RF", Address: "ABC0001", Model: model})
	ch := d.AddChannel("ABC0001:2", 2, "BLIND_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	for _, p := range []hmenum.Parameter{hmenum.ParameterLevel, hmenum.ParameterLevel2} {
		ch.Put(generic.NewFloat(generic.Spec{
			Key: hmtypes.DataPointKey{
				ChannelAddress: ch.Address, ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(p),
			},
			Descriptor: hmproto.ParameterData{
				Type:       hmenum.ParameterTypeFloat,
				Operations: hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent,
			},
			Writer: w,
		}))
	}
	dp, err := newIPCoverConstructor(ch, custom.RebasedChannelGroupConfig{})
	if err != nil {
		t.Fatalf("constructor: %v", err)
	}
	b, ok := dp.(*Blind)
	if !ok {
		t.Fatalf("constructor returned %T, want *Blind", dp)
	}
	return b
}

// TestBlindTiltHoldsTheHeightOnDinRailActuators pins which models get L=101
// ("leave the height") for a slat command at standstill, and that the closed
// end is the exception.
func TestBlindTiltHoldsTheHeightOnDinRailActuators(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		model string
		level float64
		want  string
	}{
		{"wired DIN rail", "HmIPW-DRBL4", 0.4, "L2=30,L=101"},
		{"DIN rail", "HmIP-DRBLI4", 0.4, "L2=30,L=101"},
		{"DIN rail at the open end", "HmIPW-DRBL4", 1, "L2=30,L=101"},
		{"DIN rail at the closed end", "HmIPW-DRBL4", 0, "L2=30,L=0"},
		{"other model", "HmIP-FBL", 0.4, "L2=30,L=40"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &putWriter{}
			b := newModelBlind(t, tc.model, w)
			confirmLevels(t, b, tc.level, 0.8)
			if err := b.SetTilt(context.Background(), 0.3, hmenum.CommandPriorityHigh); err != nil {
				t.Fatalf("SetTilt: %v", err)
			}
			if got := lastCombined(w); got != tc.want {
				t.Errorf("combined write = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBlindTiltHoldsTheHeightAgainBeforeTheEcho pins that a held height is not
// taken for a commanded one: the second slat command of a slider holds it too.
func TestBlindTiltHoldsTheHeightAgainBeforeTheEcho(t *testing.T) {
	t.Parallel()
	w := &putWriter{}
	b := newModelBlind(t, "HmIPW-DRBL4", w)
	confirmLevels(t, b, 0.4, 0.8)
	for _, tilt := range []float64{0.3, 0.5} {
		if err := b.SetTilt(context.Background(), tilt, hmenum.CommandPriorityHigh); err != nil {
			t.Fatalf("SetTilt: %v", err)
		}
	}
	if got, want := lastCombined(w), "L2=50,L=101"; got != want {
		t.Errorf("combined write = %q, want %q", got, want)
	}
}

// TestBlindTiltKeepsAHeightStillBeingDriven pins that a slat command sent
// before the CCU has reported the height just commanded names that height.
// L=101 would make the result depend on where the blind is at that moment.
func TestBlindTiltKeepsAHeightStillBeingDriven(t *testing.T) {
	t.Parallel()
	w := &putWriter{}
	b := newModelBlind(t, "HmIPW-DRBL4", w)
	confirmLevels(t, b, 0.4, 0.8)
	if err := b.SetPosition(context.Background(), 0.7, hmenum.CommandPriorityHigh); err != nil {
		t.Fatalf("SetPosition: %v", err)
	}
	if err := b.SetTilt(context.Background(), 0.3, hmenum.CommandPriorityHigh); err != nil {
		t.Fatalf("SetTilt: %v", err)
	}
	if got, want := lastCombined(w), "L2=30,L=70"; got != want {
		t.Errorf("combined write = %q, want %q", got, want)
	}
}

// TestBlindTiltNamesTheHeightWhileMoving pins that a blind in motion never
// gets the hold value, even after a report on the way has replaced the
// commanded height.
func TestBlindTiltNamesTheHeightWhileMoving(t *testing.T) {
	t.Parallel()
	w := &putWriter{}
	b := newModelBlind(t, "HmIPW-DRBL4", w)
	confirmLevels(t, b, 0.4, 0.8)
	b.OnDirection(DirectionUp)
	if err := b.SetTilt(context.Background(), 0.3, hmenum.CommandPriorityHigh); err != nil {
		t.Fatalf("SetTilt: %v", err)
	}
	if got, want := lastCombined(w), "L2=30,L=40"; got != want {
		t.Errorf("combined write = %q, want %q", got, want)
	}
}
