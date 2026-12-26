// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// The tests in this file run two incidents of one zone at the same time.
// firstIncident and secondIncident are their ids.
const (
	firstIncident  int64 = 301
	secondIncident int64 = 302
)

// loudPolicy admits every output class.
var loudPolicy = engine.OutputPolicy{SmokeSounders: true}

// fire runs one cycle of an incident in zone "eg". budgetLeft is what the
// incident may still sound for out of the harness budget of 300 seconds.
func (h *harness) fire(incidentID int64, budgetLeft time.Duration, policy engine.OutputPolicy) {
	h.t.Helper()
	inc := newIncident(incidentID, hmenum.AlarmModeFull)
	inc.AcousticMS = (300*time.Second - budgetLeft).Milliseconds()
	if err := h.mgr.FireCycle(h.ctx, "eg", inc, engine.FireOptions{Policy: policy}); err != nil {
		h.t.Fatalf("FireCycle incident %d: %v", incidentID, err)
	}
}

func (h *harness) stopIncident(incidentID int64) {
	h.t.Helper()
	if err := h.mgr.StopIncident(h.ctx, "eg", incidentID); err != nil {
		h.t.Fatalf("StopIncident %d: %v", incidentID, err)
	}
}

// offs counts the stop writes the device behind an output received.
func (h *harness) offs(id string, class hmenum.AlarmOutputClass) int {
	h.t.Helper()
	switch class {
	case hmenum.AlarmOutputClassAcousticSiren, hmenum.AlarmOutputClassOpticalSiren:
		return h.siren(id).turnOffCount()
	case hmenum.AlarmOutputClassSmokeSounder:
		return h.smoke(id).turnOffCount()
	case hmenum.AlarmOutputClassSwitchedSiren, hmenum.AlarmOutputClassAlarmLight:
		return h.actuator(id).turnOffCount()
	default:
		h.t.Fatalf("no stop write is observable for class %s", class)
		return 0
	}
}

var stoppableClasses = []hmenum.AlarmOutputClass{
	hmenum.AlarmOutputClassAcousticSiren, hmenum.AlarmOutputClassOpticalSiren,
	hmenum.AlarmOutputClassSwitchedSiren, hmenum.AlarmOutputClassSmokeSounder,
	hmenum.AlarmOutputClassAlarmLight,
}

// TestStopIncident_OutputStaysOnUntilItsLastIncidentEnds is the reason
// claims exist: when a smoke alarm and an intrusion both sound a siren,
// the end of one of them, whichever it is, must not cut the other off.
func TestStopIncident_OutputStaysOnUntilItsLastIncidentEnds(t *testing.T) {
	for _, class := range stoppableClasses {
		for _, order := range [][2]int64{{firstIncident, secondIncident}, {secondIncident, firstIncident}} {
			t.Run(string(class), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					h := newHarness(t)
					h.seedOutputs(outputRow("out", class, OutputConfig{DurationSeconds: 120}))
					h.fire(firstIncident, 300*time.Second, loudPolicy)
					h.advance(10 * time.Second)
					h.fire(secondIncident, 300*time.Second, loudPolicy)
					h.advance(10 * time.Second)

					h.stopIncident(order[0])
					h.advance(5 * time.Second)
					if n := h.offs("out", class); n != 0 {
						t.Fatalf("%d stop writes after incident %d ended, want none while %d runs", n, order[0], order[1])
					}
					h.stopIncident(order[1])
					if n := h.offs("out", class); n != 1 {
						t.Fatalf("%d stop writes after the last incident ended, want 1", n)
					}
				})
			})
		}
	}
}

// TestStopIncident_StopsAnOutputNobodyClaims covers the state after a
// restart: claims live in memory, the device may still be on, and the end
// of an incident has to switch it off rather than trust the empty books.
func TestStopIncident_StopsAnOutputNobodyClaims(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		for _, class := range stoppableClasses {
			h.seedOutputs(outputRow(string(class), class, OutputConfig{}))
		}
		h.stopIncident(firstIncident)
		for _, class := range stoppableClasses {
			if n := h.offs(string(class), class); n != 1 {
				t.Errorf("%s: %d stop writes, want 1", class, n)
			}
		}
	})
}

// TestStopIncident_ReportsAFailedStopAndGoesOn verifies that a device
// refusing its stop is reported and does not keep the next output on.
func TestStopIncident_ReportsAFailedStopAndGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(
			outputRow("a", hmenum.AlarmOutputClassAcousticSiren, OutputConfig{}),
			outputRow("b", hmenum.AlarmOutputClassSwitchedSiren, OutputConfig{}),
		)
		h.fire(firstIncident, 300*time.Second, loudPolicy)
		h.siren("a").mu.Lock()
		h.siren("a").turnOffErr = errors.New("no answer")
		h.siren("a").mu.Unlock()

		if err := h.mgr.StopIncident(h.ctx, "eg", firstIncident); err == nil {
			t.Error("StopIncident reported success although a siren refused its stop")
		}
		if !h.journal.hasForOutput("output_stop_failed", "a") {
			t.Error("the failed stop is not in the journal")
		}
		if h.lastHealth(t).Healthy {
			t.Error("the failed stop did not degrade alarm health")
		}
		if n := h.actuator("b").turnOffCount(); n != 1 {
			t.Errorf("output b got %d stop writes, want 1", n)
		}
	})
}

// TestClaims_AShortSecondFireDoesNotCutTheFirstShort pins the duration
// rule. A device that takes one duration per write drops the running one,
// so a second incident with little budget left has to write the time the
// first is still entitled to; and the engine-side stop has to wait for
// the first as well. When the first incident ends early, the stop moves
// to the end of what the second one paid for.
func TestClaims_AShortSecondFireDoesNotCutTheFirstShort(t *testing.T) {
	written := map[hmenum.AlarmOutputClass]func(*harness) time.Duration{
		hmenum.AlarmOutputClassAcousticSiren: func(h *harness) time.Duration {
			calls := h.siren("out").turnOnCallsSnapshot()
			return calls[len(calls)-1].Cfg.Duration
		},
		hmenum.AlarmOutputClassSwitchedSiren: func(h *harness) time.Duration {
			calls := h.actuator("out").boundedCallsSnapshot()
			return calls[len(calls)-1].D
		},
		// A smoke detector takes no duration: its stop is all there is.
		hmenum.AlarmOutputClassSmokeSounder: nil,
	}
	for class, lastDuration := range written {
		// The first incident fires for 120 s; the second fires after 30 s
		// with 20 s of budget left.
		setup := func(t *testing.T) *harness {
			t.Helper()
			h := newHarness(t)
			h.seedOutputs(outputRow("out", class, OutputConfig{DurationSeconds: 120}))
			h.fire(firstIncident, 300*time.Second, loudPolicy)
			h.advance(30 * time.Second)
			h.fire(secondIncident, 20*time.Second, loudPolicy)
			return h
		}
		t.Run(string(class)+"/both run on", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := setup(t)
				if lastDuration != nil {
					if d := lastDuration(h); d != 90*time.Second {
						t.Errorf("the second write lasts %v, want the 90s the first incident still claims", d)
					}
				}
				h.advance(89 * time.Second)
				if n := h.offs("out", class); n != 0 {
					t.Fatalf("stopped %d times before the first incident's time was up", n)
				}
				h.advance(time.Second)
				if n := h.offs("out", class); n != 1 {
					t.Fatalf("%d stop writes when the first incident's time is up, want 1", n)
				}
			})
		})
		t.Run(string(class)+"/first ends early", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := setup(t)
				h.advance(5 * time.Second)
				h.stopIncident(firstIncident)
				h.advance(14 * time.Second)
				if n := h.offs("out", class); n != 0 {
					t.Fatalf("stopped %d times while the second incident still claims the output", n)
				}
				h.advance(time.Second)
				if n := h.offs("out", class); n != 1 {
					t.Fatalf("%d stop writes when the second incident's time is up, want 1", n)
				}
			})
		})
	}
}

// TestClaims_EachIncidentPaysForItself verifies the acoustic ledger with
// two incidents: each cycle charges its own incident with its own
// reservation, also where the write lasts longer for the other's sake,
// and an incident without budget does not keep the other from sounding.
func TestClaims_EachIncidentPaysForItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(outputRow("out", hmenum.AlarmOutputClassAcousticSiren, OutputConfig{DurationSeconds: 120}))

		h.fire(firstIncident, 0, loudPolicy)
		if n := h.siren("out").turnOnCount(); n != 0 {
			t.Fatalf("an incident without budget sounded the siren %d times", n)
		}
		h.fire(secondIncident, 300*time.Second, loudPolicy)
		h.advance(30 * time.Second)
		h.fire(firstIncident, 20*time.Second, loudPolicy)
		if n := h.siren("out").turnOnCount(); n != 2 {
			t.Fatalf("TurnOn calls = %d, want 2", n)
		}

		for id, want := range map[int64]int64{firstIncident: 20_000, secondIncident: 120_000} {
			calls := h.ledger.callsFor(id)
			if len(calls) != 1 || calls[0].DeltaMS != want {
				t.Errorf("incident %d was charged %+v, want one entry of %d ms", id, calls, want)
			}
		}
	})
}

// TestClaims_PoliciesAddUp verifies that every incident claims exactly
// the outputs its own policy admits: a smoke sounder, an outdoor siren or
// a tone that only one of the two sounds ends with that one.
func TestClaims_PoliciesAddUp(t *testing.T) {
	const (
		acoustic = hmenum.AlarmOutputClassAcousticSiren
		optical  = hmenum.AlarmOutputClassOpticalSiren
		smoke    = hmenum.AlarmOutputClassSmokeSounder
		light    = hmenum.AlarmOutputClassAlarmLight
	)
	for _, tc := range []struct {
		name          string
		first, second engine.OutputPolicy
		// off lists the outputs that go off when the second incident ends
		// while the first runs on.
		off map[string]bool
	}{
		{
			"first with smoke sounders", loudPolicy,
			engine.OutputPolicy{},
			map[string]bool{},
		},
		{
			"second with smoke sounders",
			engine.OutputPolicy{},
			loudPolicy,
			map[string]bool{"smoke": true},
		},
		{
			"first without outdoor",
			engine.OutputPolicy{SmokeSounders: true, ExcludeOutdoor: true},
			loudPolicy,
			map[string]bool{"outdoor": true},
		},
		{
			"second silent", loudPolicy,
			engine.OutputPolicy{Silent: true},
			map[string]bool{},
		},
		{
			"first silent",
			engine.OutputPolicy{Silent: true},
			loudPolicy,
			map[string]bool{"siren": true, "outdoor": true, "smoke": true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				rows := map[string]hmenum.AlarmOutputClass{
					"siren": acoustic, "outdoor": acoustic, "flash": optical, "smoke": smoke, "light": light,
				}
				for id, class := range rows {
					h.seedOutputs(outputRow(id, class, OutputConfig{DurationSeconds: 60, Outdoor: id == "outdoor"}))
				}
				h.fire(firstIncident, 300*time.Second, tc.first)
				h.fire(secondIncident, 300*time.Second, tc.second)
				h.stopIncident(secondIncident)
				for id, class := range rows {
					want := 0
					if tc.off[id] {
						want = 1
					}
					if n := h.offs(id, class); n != want {
						t.Errorf("%s: %d stop writes, want %d", id, n, want)
					}
				}
			})
		})
	}
}

// TestStopAll_ReleasesEveryIncidentsClaims pins that a silence and a
// disarm stay zone-wide: every output goes off whichever incidents claim
// it, and none of the claims survives to stretch a later alarm.
func TestStopAll_ReleasesEveryIncidentsClaims(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		for _, class := range stoppableClasses {
			h.seedOutputs(outputRow(string(class), class, OutputConfig{DurationSeconds: 120}))
		}
		h.fire(firstIncident, 300*time.Second, loudPolicy)
		h.fire(secondIncident, 300*time.Second, loudPolicy)
		if err := h.mgr.StopAll(h.ctx, "eg", firstIncident); err != nil {
			t.Fatalf("StopAll: %v", err)
		}
		for _, class := range stoppableClasses {
			if n := h.offs(string(class), class); n != 1 {
				t.Errorf("%s: %d stop writes, want 1", class, n)
			}
		}

		h.fire(303, 5*time.Second, loudPolicy)
		calls := h.siren(string(hmenum.AlarmOutputClassAcousticSiren)).turnOnCallsSnapshot()
		if d := calls[len(calls)-1].Cfg.Duration; d != 5*time.Second {
			t.Errorf("a later alarm with 5s of budget sounds for %v: a claim survived the silence", d)
		}
	})
}

// TestClaims_AFailedSecondFireLeavesTheFirstBounded covers the smoke
// sounder, whose stop is armed before the write and is its only bound: a
// later write that fails, of another incident or of the same one, takes
// back its own claim and must not take the running stop with it.
func TestClaims_AFailedSecondFireLeavesTheFirstBounded(t *testing.T) {
	for name, second := range map[string]int64{"other incident": secondIncident, "same incident": firstIncident} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedOutputs(outputRow("smoke", hmenum.AlarmOutputClassSmokeSounder, OutputConfig{DurationSeconds: 60}))
				h.fire(firstIncident, 300*time.Second, loudPolicy)
				h.advance(10 * time.Second)
				h.smoke("smoke").setTurnOnErr(errors.New("no answer"))
				inc := newIncident(second, hmenum.AlarmModeFull)
				if err := h.mgr.FireCycle(h.ctx, "eg", inc, engine.FireOptions{Policy: loudPolicy}); err == nil {
					t.Fatal("FireCycle reported success although the sounder refused the write")
				}
				h.advance(50 * time.Second)
				if n := h.smoke("smoke").turnOffCount(); n != 1 {
					t.Fatalf("%d stop writes when the first fire's time is up, want 1: the sounder has no other bound", n)
				}
			})
		})
	}
}

// seedSirenChannel enrolls one ASIR channel as acoustic siren, optical
// siren and chirp output, and gives the device selections to write.
func seedSirenChannel(t *testing.T, h *harness) *fakeSirenDevice {
	t.Helper()
	h.seedOutputs(
		sharedRow("tone", "eg", hmenum.AlarmOutputClassAcousticSiren, "asir:1",
			OutputConfig{DurationSeconds: 120, AcousticTone: "FREQ_HIGH"}),
		sharedRow("flash", "eg", hmenum.AlarmOutputClassOpticalSiren, "asir:1", OutputConfig{OpticalSeconds: 300}),
		sharedRow("chirp", "eg", hmenum.AlarmOutputClassChirp, "asir:1", OutputConfig{ChirpArmTone: "EVENT"}),
	)
	dev := sirenAt(t, h, "asir:1")
	dev.setValueLists([]string{"OFF", "FREQ_HIGH", "EVENT"}, "OFF", []string{"OFF", "BLINK_REPEATING"})
	return dev
}

// TestClaims_ASilentIncidentLeavesTheToneOfASharedSirenAlone covers one
// siren channel carrying tone and flash. Each write replaces both halves,
// so the flash of a silent alarm would mute the siren of a running
// intrusion, and its end would switch the siren off.
func TestClaims_ASilentIncidentLeavesTheToneOfASharedSirenAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		dev := seedSirenChannel(t, h)
		h.fire(firstIncident, 300*time.Second, loudPolicy)
		h.advance(20 * time.Second)

		h.fire(secondIncident, 300*time.Second, engine.OutputPolicy{Silent: true})
		calls := dev.turnOnCallsSnapshot()
		last := calls[len(calls)-1].Cfg
		if got := selection(last.AcousticSelection); got != "FREQ_HIGH" {
			t.Errorf("the silent alarm wrote the acoustic selection %q over a sounding siren", got)
		}
		if last.Duration != 100*time.Second {
			t.Errorf("the write lasts %v, want the 100s of tone the intrusion has paid for", last.Duration)
		}
		if got := h.ledger.callsFor(secondIncident); len(got) != 0 {
			t.Errorf("the silent alarm was charged for a tone: %+v", got)
		}

		h.stopIncident(secondIncident)
		if n := dev.turnOffCount(); n != 0 {
			t.Fatalf("the end of the silent alarm switched the siren off %d times", n)
		}
		if n := dev.turnOnCount(); n != len(calls) {
			t.Fatalf("the end of the silent alarm wrote over the sounding siren: %+v", dev.turnOnCallsSnapshot()[len(calls):])
		}
		// The tone ends when its time is up, and nothing sounds past it.
		h.advance(100 * time.Second)
		if n := dev.turnOffCount(); n == 0 {
			t.Error("no stop write at the end of the intrusion's time")
		}
	})
}

// TestClaims_AFlashOutlivesTheToneOfASharedSiren is the other half: when
// the tone ends, by its time or with its incident, the flash another
// incident still claims goes on alone, muted and bounded, and its own end
// switches the device off.
func TestClaims_AFlashOutlivesTheToneOfASharedSiren(t *testing.T) {
	for _, tc := range []struct {
		name string
		// end ends the tone 120 s after it started at the latest.
		end func(h *harness)
		// left is how long the 300 s flash still has to run then.
		left time.Duration
	}{
		{"incident ends", func(h *harness) { h.stopIncident(secondIncident) }, 280 * time.Second},
		{"time is up", func(h *harness) { h.advance(120 * time.Second) }, 160 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				dev := seedSirenChannel(t, h)
				h.fire(firstIncident, 300*time.Second, engine.OutputPolicy{Silent: true})
				h.advance(20 * time.Second)
				h.fire(secondIncident, 300*time.Second, loudPolicy)
				calls := dev.turnOnCallsSnapshot()
				if d := calls[len(calls)-1].Cfg.Duration; d != 120*time.Second {
					t.Fatalf("the tone is written for %v, want the 120s it paid for, however long the flash runs", d)
				}

				tc.end(h)
				if n := dev.turnOffCount(); n != 0 {
					t.Fatalf("the flash was switched off %d times with the tone", n)
				}
				calls = dev.turnOnCallsSnapshot()
				last := calls[len(calls)-1]
				if got := selection(last.Cfg.AcousticSelection); got != "OFF" {
					t.Errorf("the tone is not muted: acoustic selection %q", got)
				}
				if got := selection(last.Cfg.OpticalSelection); got != "BLINK_REPEATING" {
					t.Errorf("the flash is not kept: optical selection %q", got)
				}
				if last.Cfg.Duration != tc.left {
					t.Errorf("the flash goes on for %v, want %v", last.Cfg.Duration, tc.left)
				}
				if last.Priority != hmenum.CommandPriorityCritical {
					t.Errorf("muting runs at priority %v, want critical like every stop", last.Priority)
				}

				dev.setAcoustic(false, true)
				h.stopIncident(firstIncident)
				if dev.turnOffCount() == 0 {
					t.Error("the end of the last incident did not switch the siren off")
				}
			})
		})
	}
}

// TestClaims_ALightNeverStretchesASiren verifies the direction the
// shared-channel rule must not take: a light claimed until the alarm ends
// shares the actuator with a switched siren, and the siren still stops
// when its paid time is up.
func TestClaims_ALightNeverStretchesASiren(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(
			sharedRow("siren", "eg", hmenum.AlarmOutputClassSwitchedSiren, "plug:1", OutputConfig{DurationSeconds: 60}),
			sharedRow("light", "eg", hmenum.AlarmOutputClassAlarmLight, "plug:1", OutputConfig{}),
		)
		h.fire(firstIncident, 300*time.Second, loudPolicy)
		h.advance(60 * time.Second)
		if n := actuatorAt(t, h, "plug:1").turnOffCount(); n != 1 {
			t.Fatalf("%d stop writes at the end of the siren's time, want 1", n)
		}
	})
}

// TestClaims_AdoptedSirenBelongsToItsIncident verifies that a siren found
// sounding and taken over as an incident is claimed like a fired one.
func TestClaims_AdoptedSirenBelongsToItsIncident(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(outputRow("out", hmenum.AlarmOutputClassAcousticSiren, OutputConfig{DurationSeconds: 120}))
		h.mgr.AdoptBounded(h.ctx, "eg", firstIncident, []string{"out"})
		h.stopIncident(secondIncident)
		if n := h.siren("out").turnOffCount(); n != 0 {
			t.Fatalf("another incident's end stopped the adopted siren %d times", n)
		}
		h.advance(120 * time.Second)
		if n := h.siren("out").turnOffCount(); n != 1 {
			t.Fatalf("%d stop writes at the end of the adopted siren's bound, want 1", n)
		}
	})
}

// TestStopIncident_LeavesAChannelAnotherZoneNeeds verifies that the
// arbitration between zones still applies after the claims are settled.
func TestStopIncident_LeavesAChannelAnotherZoneNeeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(
			sharedRow("eg-siren", "eg", hmenum.AlarmOutputClassAcousticSiren, "shared:1", OutputConfig{DurationSeconds: 120}),
			sharedRow("og-siren", "og", hmenum.AlarmOutputClassAcousticSiren, "shared:1", OutputConfig{DurationSeconds: 120}),
		)
		h.fire(firstIncident, 300*time.Second, loudPolicy)
		inc := newIncident(secondIncident, hmenum.AlarmModeFull)
		inc.ZoneID = "og"
		if err := h.mgr.FireCycle(h.ctx, "og", inc, engine.FireOptions{Policy: loudPolicy}); err != nil {
			t.Fatalf("FireCycle og: %v", err)
		}
		h.stopIncident(firstIncident)
		if n := sirenAt(t, h, "shared:1").turnOffCount(); n != 0 {
			t.Fatalf("zone og's siren was switched off %d times", n)
		}
	})
}

// TestWatchdog_AReplacedStopDoesNothing covers a stop callback already on
// its way when a newer fire takes the output over: running it would
// silence the newer alarm and drop its claim.
func TestWatchdog_AReplacedStopDoesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(outputRow("out", hmenum.AlarmOutputClassAcousticSiren, OutputConfig{DurationSeconds: 120}))
		h.fire(firstIncident, 300*time.Second, loudPolicy)
		h.mgr.mu.Lock()
		stale, inst := h.mgr.active["out"], h.mgr.byZone["eg"][0]
		h.mgr.mu.Unlock()
		h.fire(secondIncident, 300*time.Second, loudPolicy)

		h.mgr.runStop(inst, stale, h.mgr.sirenStopper(inst, true), time.Now())
		if n := h.siren("out").turnOffCount(); n != 0 {
			t.Fatalf("the replaced stop switched the siren off %d times", n)
		}
		h.stopIncident(firstIncident)
		if n := h.siren("out").turnOffCount(); n != 0 {
			t.Fatal("the second incident's claim was lost")
		}
	})
}
