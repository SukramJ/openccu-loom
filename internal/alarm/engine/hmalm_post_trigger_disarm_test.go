// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package engine_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// This file pins the post-trigger-disarm transition as one rule, not
// two: the live path (finishTriggered) and the restore path
// (finishTriggeredOnRestore) must leave the zone in the same shape —
// same cleared fields, same journal, same auto-rearm timer.

// hmAlmSeedPostTriggerDisarmZone seeds a zone that disarms after a
// trigger episode and re-arms 30s later, plus one window sensor.
func hmAlmSeedPostTriggerDisarmZone(h *harness) {
	h.t.Helper()
	cfg := defaultZoneConfig()
	cfg.PostTrigger = hmenum.AlarmPostTriggerDisarm
	cfg.AutoRearmSeconds = 30
	h.seedZone("eg", "Erdgeschoss", cfg)
	h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{
		Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull},
	})
}

// TestPostTriggerDisarm_RestoreSchedulesTheAutoRearm drives the gap the
// live-path tests never cross: the daemon dies while the zone is
// triggered and comes back after the trigger window has elapsed, so the
// disarm is executed by the restore path. That path must schedule the
// same auto-rearm the live path schedules — otherwise a zone configured
// with auto_rearm_s is left permanently unprotected by a crash.
func TestPostTriggerDisarm_RestoreSchedulesTheAutoRearm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		hmAlmSeedPostTriggerDisarmZone(h)
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)

		// Down past the trigger window: the restore completes the
		// post-trigger disarm without firing outputs.
		h.restart(5 * time.Minute)
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if n := h.outputs.fireCount(); n != 0 {
			t.Fatalf("elapsed trigger window still fired: %d", n)
		}
		if !h.journal.has("auto_rearm_scheduled") {
			t.Fatalf("restore-side post-trigger disarm scheduled no auto-rearm; journal = %v", h.journal.events())
		}
		row, ok, err := h.states.Get(h.ctx, "eg")
		if err != nil || !ok {
			t.Fatalf("state row: ok=%v err=%v", ok, err)
		}
		if got := decodeAutoRearmMode(t, row.ContextJSON); !hmenum.AlarmMode(got).Armed() {
			t.Fatalf("persisted auto-rearm mode = %q, want the pre-incident armed mode", got)
		}

		// The quiet period elapses, then full mode's own exit delay runs.
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateArming)
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
	})
}

// TestPostTriggerDisarm_RestoreJournalsTheDisarm pins the second
// observable difference between the two copies: an operator reading the
// journal after a restore-completed post-trigger disarm must see the
// same disarm entry the live path emits.
func TestPostTriggerDisarm_RestoreJournalsTheDisarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		hmAlmSeedPostTriggerDisarmZone(h)
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)

		h.restart(5 * time.Minute)
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if !h.journal.has("disarmed_post_trigger") {
			t.Fatalf("restore-side post-trigger disarm emitted no disarm entry; journal = %v", h.journal.events())
		}
	})
}

// hmAlmDecodePreTriggerState reads the persisted always-on pre-trigger
// state out of a zone's context document.
func hmAlmDecodePreTriggerState(t *testing.T, contextJSON string) string {
	t.Helper()
	var doc struct {
		PreTriggerState string `json:"pre_trigger_state"`
	}
	if err := jsonUnmarshal(contextJSON, &doc); err != nil {
		t.Fatalf("context json: %v", err)
	}
	return doc.PreTriggerState
}
