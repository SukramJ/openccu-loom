// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestANewIncidentKeepsTheLightAnEarlierStopIsStillCheckedFor ends an
// incident and fires the alarm light for a second one before the first stop
// has been read back. The read-back finds the light on, which is what the
// second incident wants, and must not switch it off or report a failure.
func TestANewIncidentKeepsTheLightAnEarlierStopIsStillCheckedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(outputRow("light", hmenum.AlarmOutputClassAlarmLight, OutputConfig{}))
		light := h.actuator("light")
		h.fire(firstIncident, 300*time.Second, loudPolicy)
		h.stopIncident(firstIncident)
		light.setOn(false, true)
		h.advance(3 * time.Second)
		h.fire(secondIncident, 300*time.Second, loudPolicy)
		light.setOn(true, true)

		for range 24 {
			h.advance(stopVerifyInterval)
		}
		if n := light.turnOffCount(); n != 1 {
			t.Errorf("%d switch-offs, want only the one that ended the first incident", n)
		}
		if n := len(h.journal.entriesFor("output_stop_unverified")); n != 0 {
			t.Errorf("%d stops reported as unverified, want none", n)
		}

		h.stopIncident(secondIncident)
		if n := light.turnOffCount(); n != 2 {
			t.Errorf("%d switch-offs after the second incident ended, want two", n)
		}
	})
}

// TestAFireOvertakesNoStopOnItsWay fires the light at the very moment a
// repeated stop is being written. The stop belongs to an incident that is
// over; whatever the order the two reach the manager in, the device has to
// end up on.
func TestAFireOvertakesNoStopOnItsWay(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.seedOutputs(outputRow("light", hmenum.AlarmOutputClassAlarmLight, OutputConfig{}))
	light := h.actuator("light")
	h.fire(firstIncident, 300*time.Second, loudPolicy)
	light.setOn(true, true)
	h.stopIncident(firstIncident)

	h.mgr.mu.Lock()
	inst, act := h.mgr.byZone["eg"][0], h.mgr.active["light"]
	h.mgr.mu.Unlock()
	s, _ := h.mgr.stopperFor(inst)

	var fired sync.WaitGroup
	light.onTurnOff = func() {
		done := make(chan struct{})
		fired.Go(func() {
			defer close(done)
			h.fire(secondIncident, 300*time.Second, loudPolicy)
		})
		// Long enough for a fire that does not wait to get its write out.
		select {
		case <-done:
		case <-time.After(200 * time.Millisecond):
		}
	}
	h.mgr.verifyStop(inst, act, s, time.Now().Add(time.Minute))
	fired.Wait()

	light.mu.Lock()
	defer light.mu.Unlock()
	on, off := light.steadyCalls[len(light.steadyCalls)-1].Seq, light.turnOffCalls[len(light.turnOffCalls)-1].Seq
	if len(light.steadyCalls) != 2 || on < off {
		t.Errorf("the last write is the stop (on %d, off %d), so the second incident is left without its light", on, off)
	}
}
