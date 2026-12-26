// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// This file covers the silent panic: that it notifies and does nothing
// else, and that below the full visibility nothing on site tells a zone
// with one from a quiet zone.

// seedSilentButtons enrolls silent panic buttons in zone "eg".
func (h *harness) seedSilentButtons(ids ...string) {
	h.t.Helper()
	for _, id := range ids {
		h.seedButton(id, hmenum.ParameterPressShort, hmenum.AlarmSensorTypePanic,
			engine.SensorConfig{AlwaysOn: true, PanicSilent: true})
	}
}

func (h *harness) press(ids ...string) {
	for _, id := range ids {
		h.eng.HandleSensorEvent(h.ctx, id, true)
	}
}

// covertLog renders the events of hidden incidents.
func (h *harness) covertLog() []string {
	h.sink.mu.Lock()
	defer h.sink.mu.Unlock()
	out := []string{}
	for _, e := range h.sink.events {
		switch ev := e.(type) {
		case hmevent.AlarmStateChangedEvent:
			if ev.Covert {
				out = append(out, fmt.Sprintf("%s>%s %d", ev.From, ev.To, ev.IncidentID))
			}
		case hmevent.AlarmTriggeredEvent:
			if ev.Covert {
				out = append(out, fmt.Sprintf("triggered %d %s %d", ev.IncidentID, ev.Cause, len(ev.Sources)))
			}
		}
	}
	return out
}

func (h *harness) wantCovert(want ...string) {
	h.t.Helper()
	if got := h.covertLog(); !slices.Equal(got, want) {
		h.t.Errorf("covert events = %q, want %q", got, want)
	}
}

// shown renders everything a person on site, a client or a reader of the
// journal gets to see since the recorders were last fresh.
func (h *harness) shown() []string {
	h.t.Helper()
	out := []string{}
	for _, e := range h.journal.all() {
		if !e.Hidden {
			out = append(out, fmt.Sprintf("journal %+v", e))
		}
	}
	h.sink.mu.Lock()
	for _, e := range h.sink.events {
		switch ev := e.(type) {
		case hmevent.AlarmStateChangedEvent:
			if ev.Covert {
				continue
			}
		case hmevent.AlarmTriggeredEvent:
			if ev.Covert {
				continue
			}
		}
		out = append(out, fmt.Sprintf("event %T %+v", e, e))
	}
	h.sink.mu.Unlock()
	for _, call := range h.outputs.callLog() {
		if !strings.HasPrefix(call, "fire -") {
			out = append(out, call)
		}
	}
	h.outputs.mu.Lock()
	out = append(out, fmt.Sprintf("stops %+v chirps %+v", h.outputs.stops, h.outputs.chirps))
	h.outputs.mu.Unlock()
	out = append(out, fmt.Sprintf("zones %+v", h.eng.Zones()))
	return out
}

// TestSilentPanicOnlyNotifies raises a silent panic both ways at every
// visibility, and restarts in the middle of it. It fires the notification
// outputs alone each time, and only the full level shows it.
func TestSilentPanicOnlyNotifies(t *testing.T) {
	for _, vis := range []hmenum.DuressVisibility{
		"", hmenum.DuressVisibilityHidden, hmenum.DuressVisibilityNotifyOnly, hmenum.DuressVisibilityFull,
	} {
		for name, raise := range map[string]func(h *harness) error{
			"sensor": func(h *harness) error { h.press("panic"); return nil },
			"verb":   func(h *harness) error { return h.eng.PanicTrigger(h.ctx, "eg", true, "tester", "test") },
		} {
			t.Run(string(vis)+" "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					h := newHarness(t)
					h.visibility = vis
					h.seedStandardZone()
					h.seedSilentButtons("panic")
					h.start()
					if err := raise(h); err != nil {
						t.Fatalf("raise the panic: %v", err)
					}

					id, state := int64(-1), hmenum.AlarmZoneStateDisarmed
					if vis == hmenum.DuressVisibilityFull {
						id, state = 1, hmenum.AlarmZoneStateTriggered
					}
					check := func() {
						t.Helper()
						h.wantState("eg", state)
						h.wantCalls(fmt.Sprintf("fire %d", id))
						if fire := h.outputs.lastFire(t); !fire.Opts.NotifyOnly || fire.Incident.Hidden != (id < 0) {
							t.Errorf("cycle = %+v of %+v, want it for notifications alone", fire.Opts, fire.Incident)
						}
						if open := h.openKinds(); len(open) != 1 || open[id] != "panic" {
							t.Errorf("open incidents = %v, want panic %d", open, id)
						}
						for _, e := range h.journal.all() {
							if e.Hidden != (id < 0) {
								t.Errorf("journal row %+v, want hidden=%v", e, id < 0)
							}
						}
					}
					check()
					for _, e := range h.sink.triggered() {
						if e.Covert != (id < 0) {
							t.Errorf("trigger event %+v, want covert=%v", e, id < 0)
						}
					}
					h.restart(time.Second)
					check()
				})
			})
		}
	}
}

// TestZoneWithAHiddenPanicLooksQuiet puts two zones through the same day,
// one of them with a silent panic running in it, and compares everything
// that shows: verb results, visible journal rows, events, stops, chirps
// and the zone itself. A single difference would give the panic away.
func TestZoneWithAHiddenPanicLooksQuiet(t *testing.T) {
	day := func(t *testing.T, panicking bool) (seen []string) {
		t.Helper()
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			required := true
			cfg := codePolicyZoneConfig(false, &required, nil)
			mode := cfg.Modes[hmenum.AlarmModeFull]
			mode.Outputs.ArmDisarmChirps, mode.Outputs.CountdownTicks = true, true
			cfg.Modes[hmenum.AlarmModeFull] = mode
			h.seedZone("eg", "Erdgeschoss", cfg)
			h.seedSensor("door", "eg", hmenum.AlarmSensorTypeDoor, engine.SensorConfig{
				Modes:        []hmenum.AlarmMode{hmenum.AlarmModeFull},
				UseExitDelay: true, UseEntryDelay: true, Chime: true,
			})
			h.seedSilentButtons("panic", "panic2")
			codes := newFakeCodeValidator(map[string]codeResult{"1234": {identity: "Anna"}})
			h.validator = codes
			h.start()

			raise := func(id string) {
				if panicking {
					h.press(id)
				}
			}
			result := func(verb string, err error) { seen = append(seen, fmt.Sprintf("%s: %v", verb, err)) }
			running := func(want bool) {
				t.Helper()
				if open := h.openKinds(); (open[-1] == "panic") != (want && panicking) {
					t.Errorf("open incidents = %v, want the panic among them: %v", open, want && panicking)
				}
			}
			door := func() {
				h.eng.HandleSensorEvent(h.ctx, "door", true)
				h.eng.HandleSensorEvent(h.ctx, "door", false)
			}

			raise("panic")
			result("acknowledge", h.eng.Acknowledge(h.ctx, "eg", "x", "ws"))
			result("silence", h.eng.Silence(h.ctx, "eg", "x", "mqtt"))
			h.eng.SilenceAll(h.ctx, "x", "mqtt")
			result("disarm with a wrong code", h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "0000"))
			result("disarm with a right code", h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "1234"))
			result("codes checked", fmt.Errorf("%d", codes.callCount()))
			running(true)
			door()
			result("walk test", h.eng.WalkTestStart(h.ctx, "eg", "x", "ws"))
			door()
			status, err := h.eng.WalkTestStop(h.ctx, "eg", "x", "ws")
			result(fmt.Sprintf("walk test %+v", status), err)
			result("reload", h.eng.Reload(h.ctx))
			seen = append(seen, h.shown()...)
			h.restart(5 * time.Second)

			ready, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "x", Source: "ws"})
			result(fmt.Sprintf("arm %+v", ready), err)
			result("disarm with a wrong code", h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "0000"))
			h.advance(30 * time.Second)
			door()
			raise("panic2")
			h.advance(15 * time.Second)
			seen = append(seen, h.shown()...)
			h.wantState("eg", hmenum.AlarmZoneStateTriggered)
			adopted, err := h.eng.AdoptSounding(h.ctx, "eg", []string{"siren"})
			result(fmt.Sprintf("adopt %v", adopted), err)
			result("silence", h.eng.Silence(h.ctx, "eg", "x", "mqtt"))
			h.restart(5 * time.Second)
			running(true)
			result("disarm with a right code", h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "1234"))
			running(true)
			result("disarm", h.eng.DisarmByOperator(h.ctx, "eg", "anna", engine.CodeSourceRESTOperator, "", true))
			running(false)

			raise("panic")
			h.advance(time.Hour)
			if open := h.openKinds(); len(open) != 0 {
				t.Errorf("incidents open after their bound: %v", open)
			}
			seen = append(seen, h.shown()...)
		})
		return seen
	}
	quiet, panicking := day(t, false), day(t, true)
	for i := range max(len(quiet), len(panicking)) {
		if i >= len(quiet) || i >= len(panicking) || quiet[i] != panicking[i] {
			t.Fatalf("line %d gives the panic away:\nwithout %q\nwith    %q", i, quiet[i:min(i+1, len(quiet))], panicking[i:min(i+1, len(panicking))])
		}
	}
	if len(quiet) < 40 {
		t.Fatalf("only %d lines compared", len(quiet))
	}
}

// TestWhoMayEndAHiddenPanic disarms a zone with a hidden panic in every
// state it can show, from every kind of source and with every kind of
// code. Only a person's own login or an enrolled key ends the panic. A code
// ends nothing, not even a right one: it is what somebody at the panel can
// be forced to give away. When the panic goes on, the caller, the journal
// and the events must be the ones of a zone without it, also across a
// restart, and the panic still ends at its bound.
func TestWhoMayEndAHiddenPanic(t *testing.T) {
	smoke := func(h *harness) { h.eng.HandleSensorEvent(h.ctx, "smoke", true) }
	arm := func(h *harness) { h.armFull() }
	byCode := func(source string) func(*harness, string) error {
		return func(h *harness, code string) error { return h.eng.DisarmWithCode(h.ctx, "eg", "", source, code) }
	}
	byOperator := func(source string, personal bool) func(*harness, string) error {
		return func(h *harness, code string) error {
			return h.eng.DisarmByOperator(h.ctx, "eg", "", source, code, personal)
		}
	}
	// A key sends no code. Its duress mark stands in for the duress code.
	byKey := func(source string) func(*harness, string) error {
		return func(h *harness, code string) error {
			return h.eng.DisarmByKey(h.ctx, "eg", "Anna", source, code == "9999")
		}
	}
	callers := []struct {
		name   string
		disarm func(h *harness, code string) error
		ends   bool
	}{
		{"mqtt", byCode("mqtt"), false},
		{"no source", byCode(""), false},
		{"rest with a stored token", byOperator(engine.CodeSourceRESTOperator, false), false},
		{"rest with a personal login", byOperator(engine.CodeSourceRESTOperator, true), true},
		{"ws with a stored token", byOperator(engine.CodeSourceWSOperator, false), false},
		{"ws with a personal login", byOperator(engine.CodeSourceWSOperator, true), true},
		{"keypad slot", byKey(engine.CodeSourceKeypad), true},
		{"remote key", byKey(engine.CodeSourceRemote), true},
		// The name of a trusted source alone is worth nothing.
		{"unproven rest", byCode(engine.CodeSourceRESTOperator), false},
		{"unproven hmcli", byCode(engine.CodeSourceHmcli), false},
		{"unproven keypad", byCode(engine.CodeSourceKeypad), false},
	}
	codes := map[string]string{"none": "", "valid": "1234", "wrong": "0000", "duress": "9999"}
	for _, zone := range []struct {
		name    string
		prepare func(h *harness)
	}{
		{"disarmed", func(*harness) {}},
		{"armed", arm},
		{"smoke", smoke},
		{"armed with smoke", func(h *harness) { arm(h); smoke(h) }},
		{"intrusion", func(h *harness) { arm(h); h.eng.HandleSensorEvent(h.ctx, "window", true) }},
	} {
		for _, caller := range callers {
			for code, digits := range codes {
				ends := caller.ends && code != "duress"
				t.Run(fmt.Sprintf("%s/%s/%s", zone.name, caller.name, code), func(t *testing.T) {
					run := func(panicking bool) (seen []string) {
						synctest.Test(t, func(t *testing.T) {
							h := newHarness(t)
							h.validator = newFakeCodeValidator(map[string]codeResult{
								"1234": {identity: "Anna"}, "9999": {identity: "Berta", duress: true},
							})
							h.seedStandardZone()
							h.seedSmoke()
							h.seedSilentButtons("panic")
							h.start()
							zone.prepare(h)
							if panicking {
								h.press("panic")
							}
							err := caller.disarm(h, digits)
							seen = append(h.shown(), fmt.Sprintf("disarm: %v", err))
							if err == nil {
								h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
							}
							if !panicking {
								return
							}
							over := func() bool {
								log := h.covertLog()
								return len(log) > 0 && strings.HasPrefix(log[len(log)-1], "triggered>")
							}
							if over() != ends || (h.openKinds()[-1] == "") != ends {
								t.Fatalf("panic ended = %v (%q), want %v", over(), h.covertLog(), ends)
							}
							if ends || err != nil {
								return
							}
							h.restart(time.Second)
							if over() || h.openKinds()[-1] != "panic" {
								t.Fatalf("the panic ended with a restart: %q", h.covertLog())
							}
							h.advance(5 * time.Minute)
							h.wantCovert("triggered>disarmed -1")
						})
						return seen
					}
					without, with := run(false), run(true)
					if !slices.Equal(without, with) {
						t.Errorf("the panic shows:\nwithout %q\nwith    %q", without, with)
					}
				})
			}
		}
	}
}

// TestLostModeEndsNoHiddenPanic takes the armed mode out of the
// configuration. The zone disarms itself, which is nobody's all-clear.
func TestLostModeEndsNoHiddenPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSilentButtons("panic")
		h.start()
		h.armFull()
		h.press("panic")
		cfg := defaultZoneConfig()
		delete(cfg.Modes, hmenum.AlarmModeFull)
		h.seedZone("eg", "Erdgeschoss", cfg)
		if err := h.eng.Reload(h.ctx); err != nil {
			t.Fatalf("reload: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		h.wantCovert("triggered -1 panic 1", "armed>triggered -1")
		h.advance(5 * time.Minute)
		h.wantCovert("triggered -1 panic 1", "armed>triggered -1", "triggered>disarmed -1")
	})
}

// TestPostTriggerDisarmEndsNoHiddenPanic lets an intrusion alarm run out
// in a zone that disarms itself afterwards.
func TestPostTriggerDisarmEndsNoHiddenPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		cfg := defaultZoneConfig()
		cfg.PostTrigger = hmenum.AlarmPostTriggerDisarm
		h.seedZone("eg", "Erdgeschoss", cfg)
		h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
		h.seedSilentButtons("panic")
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.advance(time.Second)
		h.press("panic")
		h.advance(59 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		h.wantCovert("triggered -1 panic 1")
	})
}

// TestSecondPressOfAHiddenPanic adds presses to a running silent panic. A
// repeat of the same button is one press; another silent button notifies
// again and is named; a loud one raises the alarm everybody sees, and the
// silent one goes on beside it.
func TestSecondPressOfAHiddenPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSilentButtons("panic", "panic2")
		h.seedButton("loud", hmenum.ParameterPressShort, hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true})
		h.start()
		h.press("panic", "panic")
		h.wantCalls("fire -1")
		h.press("panic2")
		h.wantCalls("fire -1", "fire -1")
		if fire := h.outputs.lastFire(t); !fire.Opts.NotifyOnly {
			t.Errorf("second cycle = %+v, want notifications only", fire.Opts)
		}
		h.wantCovert("triggered -1 panic 1", "disarmed>triggered -1", "triggered -1 panic 2")
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)

		h.press("loud")
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		h.wantCalls("fire -1", "fire -1", "fire 1")
		if fire := h.outputs.lastFire(t); fire.Opts.NotifyOnly {
			t.Errorf("loud cycle = %+v, want every output", fire.Opts)
		}
		for _, e := range h.sink.triggered() {
			if !e.Covert && (e.IncidentID != 1 || len(e.Sources) != 1 || e.Sources[0].Name != "loud") {
				t.Errorf("shown trigger event = %+v, want the loud button alone", e)
			}
		}
	})
}

// TestBreakInDuringAHiddenPanicAndAFire runs all three alarms a zone can
// have at once: the smoke alarm on show, the silent panic beside it, and
// the entry delay that runs out underneath.
func TestBreakInDuringAHiddenPanicAndAFire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.seedSilentButtons("panic")
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "door", true)
		h.press("panic")
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.advance(15 * time.Second)
		if open := h.openKinds(); len(open) != 3 || open[-1] != "panic" || open[1] != "hazard" || open[2] != "pending_elapsed" {
			t.Errorf("open incidents = %v, want the panic, the fire and the intrusion", open)
		}
		if snap := h.mustSnapshot("eg"); snap.IncidentID != 2 {
			t.Errorf("shown incident = %d, want the intrusion", snap.IncidentID)
		}
		// The panic ends first. It stops nothing, and says that the
		// intrusion alarm goes on.
		h.advance(45 * time.Second)
		h.wantCalls("fire -1", "fire 1", "fire 2", "stop 1")
		h.wantCovert("triggered -1 panic 1", "pending>triggered -1", "triggered>triggered -1")
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
	})
}

// TestHiddenPanicDuringAnIntrusionAnnouncesNoStart presses while the zone
// is in alarm. The zone does not change state, so no state event claims
// it did; the trigger event reports the panic.
func TestHiddenPanicDuringAnIntrusionAnnouncesNoStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSilentButtons("panic")
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.press("panic")
		h.wantCovert("triggered -1 panic 1")
		if err := h.eng.DisarmByOperator(h.ctx, "eg", "x", engine.CodeSourceWSOperator, "", true); err != nil {
			t.Fatalf("disarm: %v", err)
		}
		h.wantCovert("triggered -1 panic 1", "triggered>disarmed -1")
		if open := h.openKinds(); len(open) != 0 {
			t.Errorf("open incidents = %v, want none after a disarm with the right to do so", open)
		}
	})
}

// TestDroppedZoneTakesItsHiddenPanicAlong removes the configuration of a
// zone that shows disarmed while a silent panic runs in it.
func TestDroppedZoneTakesItsHiddenPanicAlong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSilentButtons("panic")
		h.start()
		h.press("panic")
		if err := h.zones.Delete(h.ctx, "eg"); err != nil {
			t.Fatalf("delete zone: %v", err)
		}
		if err := h.eng.Reload(h.ctx); err != nil {
			t.Fatalf("reload: %v", err)
		}
		if open := h.openKinds(); len(open) != 0 {
			t.Errorf("incidents left open: %v", open)
		}
		if n := h.pendingTimerCount(); n != 0 {
			t.Errorf("%d timers outlive the zone", n)
		}
		for _, e := range h.journal.all() {
			if !e.Hidden {
				t.Errorf("visible journal row %+v about a panic nobody saw", e)
			}
		}
	})
}

// TestStopLeavesNoHiddenTimer stops the engine during a silent panic.
func TestStopLeavesNoHiddenTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSilentButtons("panic")
		h.start()
		h.press("panic")
		h.eng.Stop(h.ctx)
		if n := h.pendingTimerCount(); n != 0 {
			t.Errorf("%d timers left after the stop", n)
		}
	})
}

// TestRestartDuringAHiddenPanic restarts beside each alarm that can be on
// show, inside the panic's window and after it. The panic comes back on
// its own bus only, ends there, and never causes a stop.
func TestRestartDuringAHiddenPanic(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  func(h *harness)
		downtime time.Duration
		calls    []string
		covert   []string
		open     int
	}{
		{"alone", func(*harness) {}, time.Second, []string{"fire -1"}, nil, 1},
		{"alone, over", func(*harness) {}, 5 * time.Minute, nil, []string{"triggered>disarmed -1"}, 0},
		{
			"beside a fire", func(h *harness) { h.eng.HandleSensorEvent(h.ctx, "smoke", true) },
			time.Second,
			[]string{"fire 1", "fire -1"},
			nil, 2,
		},
		{"beside an intrusion and a fire", func(h *harness) {
			h.eng.HandleSensorEvent(h.ctx, "window", true)
			h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		}, time.Second, []string{"fire 1", "fire 2", "fire -1"}, nil, 3},
		{"beside an intrusion and a fire, over", func(h *harness) {
			h.eng.HandleSensorEvent(h.ctx, "window", true)
			h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		}, 5 * time.Minute, []string{"stop all"}, []string{"triggered>armed -1"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedStandardZone()
				h.seedSmoke()
				h.seedSilentButtons("panic")
				h.start()
				if strings.Contains(tc.name, "intrusion") {
					h.armFull()
				}
				h.press("panic")
				tc.prepare(h)
				// A level raised meanwhile shows later panics, not this one.
				h.visibility = hmenum.DuressVisibilityFull
				h.restart(tc.downtime)
				h.wantCalls(tc.calls...)
				h.wantCovert(tc.covert...)
				if open := h.openKinds(); len(open) != tc.open || (tc.open > 0) != (open[-1] == "panic") {
					t.Errorf("open incidents = %v, want %d", open, tc.open)
				}
				if tc.open == 0 {
					return
				}
				inc, _, err := h.incidents.Get(h.ctx, -1)
				if err != nil || inc.RestoreRefires != 1 {
					t.Errorf("restore re-fires = %d (%v), want the notification accounted", inc.RestoreRefires, err)
				}
				// Known sources stay known.
				h.press("panic")
				if tc.open == 1 {
					h.wantCalls("fire -1", "fire 1")
				}
			})
		})
	}
}

// TestImplausibleClockResumesAHiddenPanic boots with a clock that cannot
// be right: the panic runs out what was left of it and notifies nobody a
// second time.
func TestImplausibleClockResumesAHiddenPanic(t *testing.T) {
	twoLives(t, func(h *harness) {
		h.seedStandardZone()
		h.seedSmoke()
		h.seedSilentButtons("panic")
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.advance(20 * time.Second)
		h.press("panic")
		h.advance(10 * time.Second)
	}, func(h *harness) {
		h.start()
		h.advance(49 * time.Second)
		h.wantCovert()
		h.advance(time.Second)
		h.wantCovert("triggered>armed -1")
		h.wantCalls("stop 1")
	})
}

// TestLostHiddenPanicIsReportedUnderCover removes the incident of a
// running silent panic from the database, and leaves an older one open.
func TestLostHiddenPanicIsReportedUnderCover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSilentButtons("panic")
		h.start()
		h.press("panic")
		if err := h.incidents.Close(h.ctx, -1, time.Now().UnixMilli(), "lost"); err != nil {
			t.Fatalf("close incident: %v", err)
		}
		h.restart(time.Second)
		if e := mustJournalEntry(t, h.journal, "incident_lost_on_restore"); !e.Hidden {
			t.Errorf("journal row %+v, want it hidden", e)
		}
		h.wantCalls()

		for range 2 {
			if _, err := h.incidents.Create(h.ctx, sqlitestore.AlarmIncident{
				ZoneID: "eg", Mode: hmenum.AlarmModeDisarmed, CauseJSON: `{"kind":"panic","silent":true}`, Hidden: true,
				StartedAtMS: time.Now().UnixMilli(), TriggerDeadlineMS: time.Now().Add(time.Minute).UnixMilli(),
			}); err != nil {
				t.Fatalf("create incident: %v", err)
			}
		}
		h.restart(time.Second)
		if open := h.openKinds(); len(open) != 1 || open[-3] != "panic" {
			t.Errorf("open incidents = %v, want the newer one", open)
		}
		if e := mustJournalEntry(t, h.journal, "orphan_incident_closed"); !e.Hidden || e.IncidentID != -2 {
			t.Errorf("journal row %+v, want it hidden and about the older one", e)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
	})
}

// TestHiddenPanicSurvivesAFailingDatabase refuses the incident row, the
// source row and the journal rows of a silent panic. It notifies all the
// same, stays off the surfaces without an id to tell it by, and no line
// of an ordinary log names the zone or the button.
func TestHiddenPanicSurvivesAFailingDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		var log bytes.Buffer
		h.logger = slog.New(slog.NewTextHandler(&log, nil))
		h.seedStandardZone()
		h.seedSilentButtons("panic", "panic2")
		h.start()
		refuse := func(table string) {
			if _, err := h.db.ExecContext(h.ctx, `CREATE TRIGGER refuse_`+table+` BEFORE INSERT ON `+table+`
				BEGIN SELECT RAISE(FAIL, 'disk full'); END`); err != nil {
				t.Fatalf("refuse inserts: %v", err)
			}
		}
		refuse("alarm_incident_sources")
		h.journal.err = errors.New("disk full")
		h.press("panic")
		h.wantCalls("fire -1")
		if err := h.eng.DisarmByOperator(h.ctx, "eg", "x", engine.CodeSourceHmcli, "", true); err != nil {
			t.Fatalf("disarm: %v", err)
		}
		refuse("alarm_incidents")
		h.press("panic2")
		h.wantCalls("fire -1", "fire 0")
		if fire := h.outputs.lastFire(t); !fire.Incident.Hidden {
			t.Errorf("incident without a row = %+v, want it hidden", fire.Incident)
		}
		h.advance(5 * time.Minute)
		h.wantCovert("triggered -1 panic 1", "disarmed>triggered -1", "triggered>disarmed -1",
			"triggered 0 panic 1", "disarmed>triggered 0", "triggered>disarmed 0")
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		for _, e := range h.journal.all() {
			if !e.Hidden {
				t.Errorf("visible journal row: %+v", e)
			}
		}
		if log.Len() > 0 {
			t.Errorf("the log tells about the panic: %s", log.String())
		}
	})
}

// TestHiddenPanicOnAFailingStateStore refuses the state row of the zone
// while a silent panic starts and ends. The failure is on record, but where
// the panic itself is: a visible entry would tell when the button was
// pressed.
func TestHiddenPanicOnAFailingStateStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		var log bytes.Buffer
		h.logger = slog.New(slog.NewTextHandler(&log, nil))
		h.seedStandardZone()
		h.seedSilentButtons("panic")
		h.start()
		if _, err := h.db.ExecContext(h.ctx, `CREATE TRIGGER refuse_state BEFORE UPDATE ON alarm_state
			BEGIN SELECT RAISE(FAIL, 'disk full'); END`); err != nil {
			t.Fatalf("refuse updates: %v", err)
		}
		h.press("panic")
		h.advance(5 * time.Minute)
		h.wantCovert("triggered -1 panic 1", "disarmed>triggered -1", "triggered>disarmed -1")
		hidden := 0
		for _, e := range h.journal.all() {
			if !e.Hidden {
				t.Errorf("visible journal row: %+v", e)
			} else if e.Event == "state_persist_failed" {
				hidden++
			}
		}
		if hidden != 2 {
			t.Errorf("%d hidden entries about the failure, want one for the start and one for the end", hidden)
		}
		if log.Len() > 0 {
			t.Errorf("the log tells about the panic: %s", log.String())
		}

		// The next change anybody can see reports the failure as always.
		h.armFull()
		if !h.journal.has("state_persist_failed") || log.Len() == 0 {
			t.Error("a visible change left the failure out")
		}
	})
}

// TestRestartKeepsAShownSilentPanicSilent restarts a silent panic at the
// full visibility together with whatever joined it. Alone it stays
// silent, also when the row was written before a cause said so; with a
// loud alarm in the same incident that one sounds again.
func TestRestartKeepsAShownSilentPanicSilent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before func(h *harness)
		silent bool
		policy engine.OutputPolicy
	}{
		{"alone", func(h *harness) { h.press("panic") }, true, engine.OutputPolicy{ExcludeOutdoor: true}},
		{"two silent buttons", func(h *harness) { h.press("panic", "panic2") }, true, engine.OutputPolicy{ExcludeOutdoor: true}},
		{"written without the mark", func(h *harness) {
			h.press("panic")
			if _, err := h.db.ExecContext(h.ctx,
				`UPDATE alarm_incidents SET cause_json = json_remove(cause_json, '$.silent')`); err != nil {
				h.t.Fatalf("rewrite cause: %v", err)
			}
		}, true, engine.OutputPolicy{ExcludeOutdoor: true}},
		{"joined by a loud button", func(h *harness) { h.press("panic", "loud") }, false, engine.OutputPolicy{ExcludeOutdoor: true}},
		{"joined by a fire", func(h *harness) { h.press("panic", "smoke") }, false, engine.OutputPolicy{SmokeSounders: true}},
		{"joining a fire", func(h *harness) { h.press("smoke", "panic") }, false, engine.OutputPolicy{SmokeSounders: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.visibility = hmenum.DuressVisibilityFull
				cfg := defaultZoneConfig()
				cfg.HazardOutputs = engine.OutputPolicy{SmokeSounders: true}
				cfg.PanicOutputs = engine.OutputPolicy{ExcludeOutdoor: true}
				h.seedZone("eg", "Erdgeschoss", cfg)
				h.seedSmoke()
				h.seedSilentButtons("panic", "panic2")
				h.seedButton("loud", hmenum.ParameterPressShort, hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true})
				h.start()
				tc.before(h)
				h.restart(time.Second)
				h.wantCalls("fire 1")
				if o := h.outputs.lastFire(t).Opts; o.NotifyOnly != tc.silent || o.Policy != tc.policy {
					t.Errorf("cycle = %+v, want notify-only=%v with %+v", o, tc.silent, tc.policy)
				}
			})
		})
	}
}
