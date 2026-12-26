// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestReloadSkipsAnUnreadableOutput loads a row nobody can read beside a
// siren. The siren still fires, the fault shows in the journal and in the
// health once, and both are over as soon as the row is readable again.
func TestReloadSkipsAnUnreadableOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(
			outputRow("light", hmenum.AlarmOutputClassAlarmLight, OutputConfig{}),
			outputRow("siren", hmenum.AlarmOutputClassAcousticSiren, OutputConfig{}),
		)
		broken := slices.Clone(h.allRows)
		broken[0].ConfigJSON = `{"broken":`
		h.rows.set(broken)
		for range 2 {
			if err := h.mgr.Reload(h.ctx); err != nil {
				t.Fatalf("Reload: %v", err)
			}
		}
		if got := h.lastHealth(t); got.Healthy {
			t.Errorf("health = %+v, want degraded", got)
		}
		if n := len(h.journal.entriesFor("output_config_unparseable")); n != 1 {
			t.Errorf("%d journal entries, want one per fault", n)
		}
		h.fire(firstIncident, 30*time.Second, loudPolicy)
		if h.siren("siren").turnOnCount() != 1 {
			t.Error("the readable siren stayed silent")
		}
		if h.actuator("light").steadyCallCount() != 0 {
			t.Error("the unreadable light was fired")
		}

		h.rows.set(h.allRows)
		if err := h.mgr.Reload(h.ctx); err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if got := h.lastHealth(t); !got.Healthy {
			t.Errorf("health after the repair = %+v, want healthy", got)
		}
	})
}
