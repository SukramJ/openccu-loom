// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// An arm in the mode the zone already runs in changes nothing when its source
// needs a code to disarm: started over, the exit delay would leave the zone
// without protection as a disarm does.
func TestArmingTheSameModeAgainKeepsTheZoneArmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.start()
		h.armFull()

		res, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, Source: "mqtt"})
		if err != nil {
			t.Fatalf("arm: %v", err)
		}
		if res.State != hmenum.AlarmZoneStateArmed || res.ExitDelay != 0 {
			t.Errorf("result = %+v, want armed without an exit delay", res)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
	})
}

// While the exit delay runs, the same arm does not make it longer.
func TestArmingTheSameModeAgainDoesNotProlongTheExitDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.start()
		for range 2 {
			if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, Source: "mqtt"}); err != nil {
				t.Fatalf("arm: %v", err)
			}
			h.advance(20 * time.Second)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
	})
}

// A source that disarms without a code may start the exit delay over.
func TestAnOperatorCanStartTheExitDelayOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.start()
		h.armFull()
		if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, Source: engine.CodeSourceKeypad}); err != nil {
			t.Fatalf("arm: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArming)
	})
}
