// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package light

import (
	"context"
	"testing"

	"thingfabric.dev/go-fabric/cluster/spec"

	levelcontroldef "thingfabric.dev/go-fabric/cluster/spec/levelcontrol"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
)

// TestLevelStepUpWireFieldsRaisesBrightness drives Step (0x02) with the
// payload the bridge hands the server for a wire request: the generated
// levelcontrol.StepRequest the definition decodes (go-fabric's servers
// take only the generated request). The magnitude: (127+20)/254 ≈ 0.579.
func TestLevelStepUpWireFieldsRaisesBrightness(t *testing.T) {
	w := &stubWriter{}
	l, _ := newLightRig(t, "HmIP-BDT:4", w, custom.LightCapabilities{Dimmable: true})
	l.OnLevel(0.5) // current ≈ 127/254

	srv := levelServer(t, l)
	fields := levelcontroldef.StepRequest{StepMode: levelcontroldef.StepModeUp, StepSize: 20, TransitionTime: spec.Nullable[uint16]{Null: true}}
	if _, err := srv.MatterInvoke(context.Background(), 0x02, fields); err != nil {
		t.Fatalf("Step up wire-shape err: %v", err)
	}
	if w.last < 0.56 || w.last > 0.60 {
		t.Fatalf("Step up (wire request) wrote %v, want ~0.579", w.last)
	}
}

// TestLevelStepWithOnOffDownWireFieldsLowersBrightness mirrors the raise
// case for StepWithOnOff (0x06) with StepMode=Down. Magnitude:
// (127-20)/254 ≈ 0.421.
func TestLevelStepWithOnOffDownWireFieldsLowersBrightness(t *testing.T) {
	w := &stubWriter{}
	l, _ := newLightRig(t, "HmIP-BDT:4", w, custom.LightCapabilities{Dimmable: true})
	l.OnLevel(0.5) // current ≈ 127/254

	srv := levelServer(t, l)
	fields := levelcontroldef.StepWithOnOffRequest{StepMode: levelcontroldef.StepModeDown, StepSize: 20, TransitionTime: spec.Nullable[uint16]{Null: true}}
	if _, err := srv.MatterInvoke(context.Background(), 0x06, fields); err != nil {
		t.Fatalf("StepWithOnOff down wire-shape err: %v", err)
	}
	if w.last < 0.40 || w.last > 0.44 {
		t.Fatalf("Step down (wire request) wrote %v, want ~0.421", w.last)
	}
}
