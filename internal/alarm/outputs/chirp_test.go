// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestChirp_ArmSquawkPlaysToneOnChirpOutputOnly: an arm squawk plays the
// configured confirmation tone at low priority, bounded to the fixed chirp
// duration, and only on chirp-class outputs.
func TestChirp_ArmSquawkPlaysToneOnChirpOutputOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()

		if err := h.mgr.Chirp(h.ctx, "eg", engine.ChirpRequest{Kind: engine.ChirpArmSquawk}); err != nil {
			t.Fatalf("Chirp: %v", err)
		}

		calls := h.siren("chirp").turnOnCallsSnapshot()
		if len(calls) != 1 {
			t.Fatalf("chirp TurnOn calls = %d, want 1", len(calls))
		}
		call := calls[0]
		if call.Cfg.Duration != time.Second {
			t.Fatalf("chirp duration = %v, want 1s", call.Cfg.Duration)
		}
		if call.Cfg.AcousticTone != "EXTERNALLY_ARMED" {
			t.Fatalf("chirp tone = %q, want EXTERNALLY_ARMED", call.Cfg.AcousticTone)
		}
		// The selection pointer is the field that reaches the wire; the
		// tone field alone is validation-only.
		if call.Cfg.AcousticSelection == nil || *call.Cfg.AcousticSelection != "EXTERNALLY_ARMED" {
			t.Fatalf("chirp AcousticSelection = %v, want EXTERNALLY_ARMED pointer", call.Cfg.AcousticSelection)
		}
		if call.Priority != hmenum.CommandPriorityLow {
			t.Fatalf("chirp priority = %v, want Low", call.Priority)
		}
		if n := h.siren("sirA").turnOnCount(); n != 0 {
			t.Fatalf("sirA TurnOn calls = %d, want 0 (arm squawk targets chirp outputs only)", n)
		}
	})
}

// TestChirp_RateLimitDropsSecondEmissionWithinGap: a second chirp on the
// same output within the minimum gap is dropped.
func TestChirp_RateLimitDropsSecondEmissionWithinGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()

		req := engine.ChirpRequest{Kind: engine.ChirpArmSquawk}
		if err := h.mgr.Chirp(h.ctx, "eg", req); err != nil {
			t.Fatalf("Chirp #1: %v", err)
		}
		if err := h.mgr.Chirp(h.ctx, "eg", req); err != nil {
			t.Fatalf("Chirp #2: %v", err)
		}

		if n := h.siren("chirp").turnOnCount(); n != 1 {
			t.Fatalf("chirp TurnOn calls = %d, want 1 (second emission within the gap is dropped)", n)
		}
	})
}

// TestChirp_CountdownTickPatternThinsAsRemainingShrinks: the
// countdown-tick pattern is due on multiples of ten above ten seconds
// remaining, then on even seconds within the final ten, and dropped
// otherwise.
func TestChirp_CountdownTickPatternThinsAsRemainingShrinks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		tick := func(remaining time.Duration) {
			t.Helper()
			if err := h.mgr.Chirp(h.ctx, "eg", engine.ChirpRequest{Kind: engine.ChirpCountdownTick, Remaining: remaining}); err != nil {
				t.Fatalf("Chirp(remaining=%v): %v", remaining, err)
			}
		}

		tick(30 * time.Second) // due: multiple of ten
		if n := h.siren("chirp").turnOnCount(); n != 1 {
			t.Fatalf("after 30s tick: TurnOn calls = %d, want 1", n)
		}

		h.advance(3 * time.Second)
		tick(27 * time.Second) // dropped: not a multiple of ten
		if n := h.siren("chirp").turnOnCount(); n != 1 {
			t.Fatalf("after 27s tick: TurnOn calls = %d, want 1 (dropped)", n)
		}

		h.advance(3 * time.Second)
		tick(8 * time.Second) // due: within final ten, even second
		if n := h.siren("chirp").turnOnCount(); n != 2 {
			t.Fatalf("after 8s tick: TurnOn calls = %d, want 2", n)
		}

		h.advance(1 * time.Second)
		tick(7 * time.Second) // dropped: odd second
		if n := h.siren("chirp").turnOnCount(); n != 2 {
			t.Fatalf("after 7s tick: TurnOn calls = %d, want 2 (dropped)", n)
		}
	})
}

// TestChirp_SuppressedWhileZoneActivationInFlight: any chirp for an zone
// with a pending alarm activation is dropped — chirp radio budget never
// competes with a stop.
func TestChirp_SuppressedWhileZoneActivationInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()

		opts := engine.FireOptions{Policy: engine.OutputPolicy{ExcludeOutdoor: true}}
		if err := h.mgr.FireCycle(h.ctx, "eg", newIncident(21, hmenum.AlarmModeFull), opts); err != nil {
			t.Fatalf("FireCycle: %v", err)
		}

		if err := h.mgr.Chirp(h.ctx, "eg", engine.ChirpRequest{Kind: engine.ChirpArmSquawk}); err != nil {
			t.Fatalf("Chirp: %v", err)
		}
		if n := h.siren("chirp").turnOnCount(); n != 0 {
			t.Fatalf("chirp TurnOn calls = %d, want 0 while an activation is in flight", n)
		}
	})
}

// TestChirp_MP3OutputPlaysSoundfileInsteadOfSiren: a chirp output
// configured with a soundfile index plays the MP3 chirp instead of writing
// a siren tone.
func TestChirp_MP3OutputPlaysSoundfileInsteadOfSiren(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedOutputs(outputRow("chirpMp3", hmenum.AlarmOutputClassChirp, OutputConfig{SoundfileIndex: 5, Volume: new(0.7)}))

		if err := h.mgr.Chirp(h.ctx, "eg", engine.ChirpRequest{Kind: engine.ChirpArmSquawk}); err != nil {
			t.Fatalf("Chirp: %v", err)
		}

		calls := h.sound("chirpMp3").playCallsSnapshot()
		if len(calls) != 1 {
			t.Fatalf("PlayChirp calls = %d, want 1", len(calls))
		}
		if calls[0].Index != 5 {
			t.Fatalf("soundfile index = %d, want 5", calls[0].Index)
		}
		if calls[0].Volume != 0.7 {
			t.Fatalf("volume = %v, want 0.7", calls[0].Volume)
		}
		if calls[0].Priority != hmenum.CommandPriorityLow {
			t.Fatalf("priority = %v, want Low", calls[0].Priority)
		}
		if n := h.siren("chirpMp3").turnOnCount(); n != 0 {
			t.Fatalf("siren TurnOn calls = %d, want 0 (MP3 path must not also write the siren)", n)
		}
	})
}

// TestChirp_PreAlarmSoundsOnItsChirpOutputs starts a pre-alarm and expects
// one tone on every chirp output that takes part in it: the resident has to
// hear it before the sirens go off. It sounds right after a countdown tick
// as well, and gives way to an alarm that is already sounding.
func TestChirp_PreAlarmSoundsOnItsChirpOutputs(t *testing.T) {
	tone := OutputConfig{ChirpTickTone: "EVENT"}
	for _, tc := range []struct {
		name   string
		cfg    OutputConfig
		opts   engine.FireOptions
		before func(h *harness)
		want   int
	}{
		{name: "sounds", cfg: tone, opts: engine.FireOptions{PreAlarm: true}, want: 1},
		{name: "right after a countdown tick", cfg: tone, opts: engine.FireOptions{PreAlarm: true}, before: func(h *harness) {
			_ = h.mgr.Chirp(h.ctx, "eg", engine.ChirpRequest{Kind: engine.ChirpEntryWarning, Remaining: 2 * time.Second})
			h.advance(time.Second)
		}, want: 2},
		{name: "no tone set", cfg: OutputConfig{ChirpArmTone: "EVENT"}, opts: engine.FireOptions{PreAlarm: true}},
		{name: "output of another mode", cfg: OutputConfig{ChirpTickTone: "EVENT", Modes: []hmenum.AlarmMode{hmenum.AlarmModePerimeter}}, opts: engine.FireOptions{PreAlarm: true}},
		{name: "silent mode", cfg: tone, opts: engine.FireOptions{PreAlarm: true, Policy: engine.OutputPolicy{Silent: true}}},
		{name: "silent panic", cfg: tone, opts: engine.FireOptions{PreAlarm: true, NotifyOnly: true}},
		{name: "full alarm", cfg: tone, opts: engine.FireOptions{}},
		{name: "another alarm sounding", cfg: tone, opts: engine.FireOptions{PreAlarm: true}, before: func(h *harness) {
			h.seedOutputs(outputRow("siren", hmenum.AlarmOutputClassAcousticSiren, OutputConfig{DurationSeconds: 60}))
			if err := h.mgr.FireCycle(h.ctx, "eg", newIncident(1, hmenum.AlarmModeFull), engine.FireOptions{}); err != nil {
				t.Fatalf("FireCycle: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedOutputs(outputRow("chirp", hmenum.AlarmOutputClassChirp, tc.cfg))
				if tc.before != nil {
					tc.before(h)
				}
				if err := h.mgr.FireCycle(h.ctx, "eg", newIncident(2, hmenum.AlarmModeFull), tc.opts); err != nil {
					t.Fatalf("FireCycle: %v", err)
				}
				if n := h.siren("chirp").turnOnCount(); n != tc.want {
					t.Errorf("tones = %d, want %d", n, tc.want)
				}
			})
		})
	}
}
