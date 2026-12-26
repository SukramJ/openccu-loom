// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package siren

import (
	"context"
	"slices"
	"testing"

	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
)

// TestSirenOnOffToggleIsAdvertised pins Toggle onto the siren's OnOff
// cluster. matter.js declares it with conformance "!OFFONLY"
// (on-off.element.ts:39): mandatory unless the cluster advertises the
// OffOnly feature. The siren advertises LT and not OffOnly, so a controller
// that met a siren answering Toggle with an error would see a mandatory
// command missing — the shape that ends a commissioning in a pair-abort.
func TestSirenOnOffToggleIsAdvertised(t *testing.T) {
	t.Parallel()
	_, srv, _ := matterSiren(t)
	if !slices.Contains(srv.MatterDescribe().AcceptedCommands, onoffdef.CmdToggle) {
		t.Errorf("AcceptedCommandList = %#x, want Toggle (0x02): mandatory while OffOnly is unset",
			srv.MatterDescribe().AcceptedCommands)
	}
	if fm, _ := srv.MatterRead(context.Background(), 0xFFFC); fm != uint32(onoffdef.FeatureLighting) {
		t.Errorf("FeatureMap = %v, want LT alone (0x%02X) — the premise that OffOnly is unset", fm, onoffdef.FeatureLighting)
	}
}

// TestSirenOnOffToggleFromUnobservedRaisesTheAlarm pins Toggle's direction
// on a siren nothing was observed for: the stored OnOff starts false, so
// Toggle raises the alarm through Siren.TurnOn.
func TestSirenOnOffToggleFromUnobservedRaisesTheAlarm(t *testing.T) {
	t.Parallel()
	_, srv, w := matterSiren(t)
	if _, err := srv.MatterInvoke(context.Background(), onoffdef.CmdToggle, nil); err != nil {
		t.Fatalf("Toggle: %v", err)
	}
	calls := w.snapshot()
	if len(calls) != 1 {
		t.Fatalf("Toggle: %d CCU write(s) %+v, want exactly one", len(calls), calls)
	}
	wantSirenWrite(t, calls[0], "FREQUENCY_RISING")
}

// TestSirenOnOffToggleFromActiveEndsTheAlarm pins the other direction: a
// siren the CCU confirmed active toggles off through Siren.TurnOff.
func TestSirenOnOffToggleFromActiveEndsTheAlarm(t *testing.T) {
	t.Parallel()
	r, srv, w := matterSiren(t)
	r.acousticActiveDP.OnEvent(true)
	if _, err := srv.MatterInvoke(context.Background(), onoffdef.CmdToggle, nil); err != nil {
		t.Fatalf("Toggle: %v", err)
	}
	calls := w.snapshot()
	if len(calls) != 1 {
		t.Fatalf("Toggle: %d CCU write(s) %+v, want exactly one", len(calls), calls)
	}
	wantSirenWrite(t, calls[0], acousticDisableLabel)
}
