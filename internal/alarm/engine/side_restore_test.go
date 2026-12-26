// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// This file covers a restart while an always-on alarm runs, alone or
// beside an intrusion, and the state rows of a daemon that let such an
// alarm interrupt the state machine.

// TestRestartKeepsBothAlarms restarts at different points of an intrusion
// and a smoke alarm that overlap by half a minute. What is still inside
// its window fires again first; what ended meanwhile is stopped after
// that, so it cannot switch off a siren the other one needs.
func TestRestartKeepsBothAlarms(t *testing.T) {
	const both, smokeOnly, none = 5 * time.Second, 40 * time.Second, 5 * time.Minute
	cases := []struct {
		name     string
		downtime time.Duration
		silenced bool
		calls    []string
		state    hmenum.AlarmZoneState
		open     []string
	}{
		{"both inside", both, false, []string{"fire 1", "fire 2"}, hmenum.AlarmZoneStateTriggered, []string{"hazard", "sensor"}},
		{"intrusion over", smokeOnly, false, []string{"fire 2", "stop 1"}, hmenum.AlarmZoneStateTriggered, []string{"hazard"}},
		{"both over", none, false, []string{"stop all"}, hmenum.AlarmZoneStateArmed, nil},
		{"both silenced", both, true, []string{"stop all"}, hmenum.AlarmZoneStateTriggered, []string{"hazard", "sensor"}},
		{"silenced, intrusion over", smokeOnly, true, []string{"stop all"}, hmenum.AlarmZoneStateTriggered, []string{"hazard"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedStandardZone()
				h.seedSmoke()
				h.start()
				h.armFull()
				h.eng.HandleSensorEvent(h.ctx, "window", true)
				h.advance(30 * time.Second)
				h.eng.HandleSensorEvent(h.ctx, "smoke", true)
				if tc.silenced {
					if err := h.eng.Silence(h.ctx, "eg", "tester", "test"); err != nil {
						t.Fatalf("silence: %v", err)
					}
				}
				h.restart(tc.downtime)

				h.wantCalls(tc.calls...)
				h.wantState("eg", tc.state)
				open := slices.Sorted(maps.Values(h.openKinds()))
				if !slices.Equal(open, tc.open) {
					t.Errorf("open incidents = %v, want %v", open, tc.open)
				}
				h.advance(time.Minute)
				h.wantState("eg", hmenum.AlarmZoneStateArmed)
				if open := h.openKinds(); len(open) != 0 {
					t.Errorf("incidents left open: %v", open)
				}
			})
		})
	}
}

// TestRestartKeepsWhatRunsUnderTheAlarm restarts during a smoke alarm in
// each state the zone can be in underneath.
func TestRestartKeepsWhatRunsUnderTheAlarm(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(h *harness)
		after   hmenum.AlarmZoneState
		timer   string
		left    time.Duration
	}{
		{"disarmed", func(*harness) {}, hmenum.AlarmZoneStateDisarmed, "", 0},
		{"armed", func(h *harness) { h.armFull() }, hmenum.AlarmZoneStateArmed, "", 0},
		{"arming", func(h *harness) {
			if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull}); err != nil {
				h.t.Fatalf("arm: %v", err)
			}
		}, hmenum.AlarmZoneStateArming, engine.TimerKindExit, 30 * time.Second},
		{"pending", func(h *harness) {
			h.armFull()
			h.eng.HandleSensorEvent(h.ctx, "door", true)
		}, hmenum.AlarmZoneStatePending, engine.TimerKindEntry, 15 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.shortAlarmZone()
				h.start()
				tc.prepare(h)
				h.eng.HandleSensorEvent(h.ctx, "smoke", true)
				smoke := h.incidentOf("hazard")
				h.restart(2 * time.Second)

				h.wantState("eg", hmenum.AlarmZoneStateTriggered)
				h.wantCalls(fmt.Sprintf("fire %d", smoke))
				if fire := h.outputs.lastFire(t); !fire.Opts.Restored || len(fire.Opts.Sources) != 1 {
					t.Errorf("restored cycle = %+v, want it marked and with its source", fire.Opts)
				}
				if tc.after == hmenum.AlarmZoneStateDisarmed {
					h.advance(engine.DefaultTriggerSeconds*time.Second - 2*time.Second)
				} else {
					h.advance(3 * time.Second)
				}
				snap := h.mustSnapshot("eg")
				if snap.State != tc.after || snap.TimerKind != tc.timer {
					t.Errorf("after the alarm: %s with timer %q, want %s with %q", snap.State, snap.TimerKind, tc.after, tc.timer)
				}
				if tc.left != 0 && snap.TimerRemaining != tc.left-5*time.Second {
					t.Errorf("%s left of the delay, want %s", snap.TimerRemaining, tc.left-5*time.Second)
				}
			})
		})
	}
}

// TestRestoredAlarmSoundsForEveryClassInIt restarts while a smoke alarm
// carries a panic as a second source. Both classes sound again.
func TestRestoredAlarmSoundsForEveryClassInIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		cfg := defaultZoneConfig()
		cfg.HazardOutputs = engine.OutputPolicy{SmokeSounders: true}
		cfg.PanicOutputs = engine.OutputPolicy{ExcludeOutdoor: true}
		h.seedZone("eg", "Erdgeschoss", cfg)
		h.seedSmoke()
		h.seedSensor("panic", "eg", hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true})
		h.start()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.eng.HandleSensorEvent(h.ctx, "panic", true)
		h.restart(time.Second)

		h.wantCalls("fire 1", "fire 1")
		if n := len(h.outputs.fires); n == 2 {
			if p := h.outputs.fires[0].Opts.Policy; p != cfg.HazardOutputs {
				t.Errorf("first cycle fires with %+v, want the hazard policy", p)
			}
			if p := h.outputs.fires[1].Opts.Policy; p != cfg.PanicOutputs {
				t.Errorf("second cycle fires with %+v, want the panic policy", p)
			}
		}
		inc, _, err := h.incidents.Get(h.ctx, 1)
		if err != nil || inc.RestoreRefires != 1 {
			t.Errorf("restore re-fires = %d (%v), want one for the restart", inc.RestoreRefires, err)
		}
	})
}

// TestAPanicKeyJoinsARunningAlarm raises a panic by key during a smoke
// alarm. A key is no data point, but its call is news like that of a
// button: the event goes out again, once per key, and after a restart the
// panic outputs sound together with the smoke ones.
func TestAPanicKeyJoinsARunningAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		cfg := defaultZoneConfig()
		cfg.HazardOutputs = engine.OutputPolicy{SmokeSounders: true}
		cfg.PanicOutputs = engine.OutputPolicy{ExcludeOutdoor: true}
		h.seedZone("eg", "Erdgeschoss", cfg)
		h.seedSmoke()
		h.start()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		for _, key := range []string{"Fernbedienung", "Fernbedienung", ""} {
			if err := h.eng.PanicTrigger(h.ctx, "eg", false, key, engine.CodeSourceRemote); err != nil {
				t.Fatalf("panic: %v", err)
			}
		}
		events := h.sink.triggered()
		got := make([]string, 0, len(events))
		for _, e := range events {
			got = append(got, fmt.Sprintf("%d %s %s %d %q", e.IncidentID, e.Cause, e.SensorName, len(e.Sources), e.PanicKeys))
		}
		want := []string{`1 hazard smoke 1 []`, `1 hazard smoke 1 ["Fernbedienung"]`, `1 hazard smoke 1 ["Fernbedienung" ""]`}
		if !slices.Equal(got, want) {
			t.Errorf("trigger events = %q, want %q", got, want)
		}

		h.restart(time.Second)
		policies := make([]engine.OutputPolicy, 0, 2)
		for _, fire := range h.outputs.fires {
			policies = append(policies, fire.Opts.Policy)
		}
		if !slices.Equal(policies, []engine.OutputPolicy{cfg.HazardOutputs, cfg.PanicOutputs}) {
			t.Errorf("cycles after the restart = %+v, want the smoke and the panic outputs", policies)
		}
		if err := h.eng.PanicTrigger(h.ctx, "eg", false, "Fernbedienung", engine.CodeSourceRemote); err != nil {
			t.Fatalf("panic: %v", err)
		}
		if again := h.sink.triggered(); len(again) != 0 {
			t.Errorf("the same key is news again after the restart: %+v", again)
		}
	})
}

// TestRestartsDegradeAnAlwaysOnAlarm restarts until the loop breaker
// takes the sirens out of the cycle.
func TestRestartsDegradeAnAlwaysOnAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		for restart := range engine.DefaultRestartLoopBreakerK + 1 {
			h.restart(time.Second)
			if got, want := h.outputs.lastFire(t).Opts.Degraded, restart == engine.DefaultRestartLoopBreakerK; got != want {
				t.Fatalf("restart %d: degraded = %v, want %v", restart+1, got, want)
			}
		}
	})
}

// TestHeldButtonStaysOnePressAcrossARestart repeats a press the incident
// already knew before the restart, for each way a press opens one.
func TestHeldButtonStaysOnePressAcrossARestart(t *testing.T) {
	for _, tc := range []struct {
		typ hmenum.AlarmSensorType
		cfg engine.SensorConfig
	}{
		{hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true}},
		{hmenum.AlarmSensorTypeHazard, engine.SensorConfig{AlwaysOn: true}},
		{hmenum.AlarmSensorTypeDoor, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}}},
	} {
		t.Run(string(tc.typ), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
				h.seedButton("button", hmenum.ParameterPressLong, tc.typ, tc.cfg)
				h.start()
				h.armFull()
				h.eng.HandleSensorEvent(h.ctx, "button", true)
				h.restart(time.Second)
				rows := len(h.journal.all())
				h.eng.HandleSensorEvent(h.ctx, "button", true)
				h.wantCalls("fire 1")
				if got := h.journal.all(); len(got) != rows {
					t.Errorf("the repeat wrote journal rows: %+v", got[rows:])
				}
			})
		})
	}
}

// TestAPressBelongsToItsOwnAlarm repeats the press of a panic button and
// of a door button while both alarms run, and once more after the panic
// ended: a press is a repeat only within the alarm it is part of.
func TestAPressBelongsToItsOwnAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
		h.seedButton("panic", hmenum.ParameterPressShort, hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true})
		h.seedButton("bell", hmenum.ParameterPressShort, hmenum.AlarmSensorTypeDoor, engine.SensorConfig{
			Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull},
		})
		press := func(ids ...string) {
			for _, id := range ids {
				h.eng.HandleSensorEvent(h.ctx, id, true)
			}
		}
		h.start()
		h.armFull()
		press("panic")
		h.advance(30 * time.Second)
		press("bell", "panic", "bell")
		h.wantCalls("fire 1", "fire 2")
		h.advance(30 * time.Second)
		press("panic", "bell")
		h.wantCalls("fire 1", "fire 2", "stop 1", "fire 3")
	})
}

// TestImplausibleClockResumesTheAlarmWithoutACycle boots with a clock that
// cannot be right: the alarm runs out what was left of it, silently.
func TestImplausibleClockResumesTheAlarmWithoutACycle(t *testing.T) {
	twoLives(t, func(h *harness) {
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.advance(20 * time.Second)
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.advance(10 * time.Second)
	}, func(h *harness) {
		h.start()
		h.wantCalls()
		// 30 s are left of the intrusion, 50 s of the smoke alarm.
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		if open := h.openKinds(); len(open) != 1 || open[2] != "hazard" {
			h.t.Errorf("open incidents after 30s = %v, want the smoke alarm", open)
		}
		h.advance(20 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		h.wantCalls("stop 1", "stop 2")
	})
}

// TestImplausibleClockSilencesOneAlarmOnly boots with a clock that cannot be
// right while a silenced smoke alarm and an intrusion are running. The
// intrusion does not fire again, so nothing tells which device still belongs
// to it, and a stop for the silenced alarm would silence it as well.
func TestImplausibleClockSilencesOneAlarmOnly(t *testing.T) {
	twoLives(t, func(h *harness) {
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		if err := h.eng.Silence(h.ctx, "eg", "x", "hmcli"); err != nil {
			h.t.Fatalf("silence: %v", err)
		}
		h.advance(10 * time.Second)
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.advance(10 * time.Second)
	}, func(h *harness) {
		h.start()
		h.wantCalls()
		// The end of the smoke alarm stops nothing the intrusion may use
		// either way; the end of the intrusion does.
		h.advance(5 * time.Minute)
		h.wantCalls("stop 1", "stop 2")
	})
}

// TestLostAlarmIsReported removes the incident of a running smoke alarm
// from the database. The zone goes back to what it was doing and says so.
func TestLostAlarmIsReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		if err := h.incidents.Close(h.ctx, 1, time.Now().UnixMilli(), "lost"); err != nil {
			t.Fatalf("close incident: %v", err)
		}
		h.restart(time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		if !h.journal.has("incident_lost_on_restore") {
			t.Errorf("journal = %v, want the lost incident in it", h.journal.events())
		}
		h.wantCalls("stop all")
	})
}

// TestNewestOfSeveralAlarmsIsKept restores two open always-on incidents,
// which only a crash can leave.
func TestNewestOfSeveralAlarmsIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.start()
		h.eng.Stop(h.ctx)
		for range 2 {
			if _, err := h.incidents.Create(h.ctx, sqlitestore.AlarmIncident{
				ZoneID: "eg", Mode: hmenum.AlarmModeDisarmed, CauseJSON: `{"kind":"panic"}`,
				StartedAtMS: time.Now().UnixMilli(), TriggerDeadlineMS: time.Now().Add(time.Minute).UnixMilli(),
			}); err != nil {
				t.Fatalf("create incident: %v", err)
			}
		}
		h.freshPorts()
		h.start()
		if open := h.openKinds(); len(open) != 1 || open[2] != "panic" {
			t.Errorf("open incidents = %v, want the newer one", open)
		}
		if inc, _, _ := h.incidents.Get(h.ctx, 1); inc.CloseReason != "incident_lost" {
			t.Errorf("the older incident closed as %q, want incident_lost", inc.CloseReason)
		}
		h.wantCalls("fire 2")
	})
}

// TestRowOfAnInterruptedStateMachine restores the state rows a daemon
// wrote when a smoke alarm still took the place of the arm state. The
// rows are copies of what such a daemon stored, two seconds into the
// alarm. The zone goes on with what it was doing; a countdown the old row
// does not carry restarts in full on the way out and alarms on the way in.
func TestRowOfAnInterruptedStateMachine(t *testing.T) {
	cases := []struct {
		state, mode string
		context     string
		// open and calls describe the zone right after the restore.
		open  []string
		calls []string
		// then is the state once the smoke alarm is over.
		then hmenum.AlarmZoneState
		left time.Duration
	}{
		{
			state: "disarmed", mode: "disarmed",
			context: `{"pre_trigger_state":"disarmed","pre_trigger_mode":"disarmed"}`,
			open:    []string{"hazard"}, calls: []string{"fire 1"},
			then: hmenum.AlarmZoneStateDisarmed,
		},
		{
			state: "armed", mode: "full",
			context: `{"pre_trigger_state":"armed","pre_trigger_mode":"full"}`,
			open:    []string{"hazard"}, calls: []string{"fire 1"},
			then: hmenum.AlarmZoneStateArmed,
		},
		{
			state: "arming", mode: "full",
			context: `{"pre_trigger_state":"arming","pre_trigger_mode":"full"}`,
			open:    []string{"hazard"}, calls: []string{"fire 1"},
			then: hmenum.AlarmZoneStateArming, left: 10 * time.Second,
		},
		{
			state: "pending", mode: "full",
			context: `{"pending_cause":"door","pre_trigger_state":"pending","pre_trigger_mode":"full"}`,
			open:    []string{"hazard", "pending_elapsed"}, calls: []string{"fire 2", "fire 1"},
			then: hmenum.AlarmZoneStateTriggered,
		},
	}
	for _, tc := range cases {
		for _, silenced := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/silenced=%v", tc.state, silenced), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					h := newHarness(t)
					h.seedStandardZone()
					h.seedSmoke()
					h.interruptedRow(tc.mode, tc.context, silenced)
					h.start()

					h.wantState("eg", hmenum.AlarmZoneStateTriggered)
					calls := tc.calls
					if silenced {
						// Only the smoke alarm was silenced, not the entry.
						calls = []string{"stop all"}
						if len(tc.calls) == 2 {
							calls = []string{"fire 2", "stop 1"}
						}
					}
					h.wantCalls(calls...)
					open := slices.Sorted(maps.Values(h.openKinds()))
					if !slices.Equal(open, tc.open) {
						t.Errorf("open incidents = %v, want %v", open, tc.open)
					}

					h.advance(20 * time.Second)
					snap := h.mustSnapshot("eg")
					if snap.State != tc.then || string(snap.Mode) != tc.mode {
						t.Errorf("after the alarm: %s in %s, want %s in %s", snap.State, snap.Mode, tc.then, tc.mode)
					}
					if tc.left != 0 && snap.TimerRemaining != tc.left {
						t.Errorf("%s left of the exit delay, want %s", snap.TimerRemaining, tc.left)
					}
					row, _, err := h.states.Get(h.ctx, "eg")
					if err != nil || decodePreTriggerState(t, row.ContextJSON) != "" {
						t.Errorf("context = %s (%v), want no interrupted state in it", row.ContextJSON, err)
					}
				})
			})
		}
	}
}

// interruptedRow stores a zone interrupted by a smoke alarm that has 20
// seconds left, as the daemon before the side incidents did.
func (h *harness) interruptedRow(mode, contextJSON string, silenced bool) {
	h.t.Helper()
	now := time.Now().UnixMilli()
	deadline := now + 20_000
	id, err := h.incidents.Create(h.ctx, sqlitestore.AlarmIncident{
		ZoneID: "eg", Mode: hmenum.AlarmMode(mode),
		CauseJSON: `{"kind":"hazard","sensor_id":"smoke","sensor_name":"smoke","central":"ccu-test",` +
			`"sensor_type":"hazard","interface_id":"HmIP-RF","channel_address":"smoke:1","parameter":"STATE"}`,
		StartedAtMS: now - 40_000, TriggerDeadlineMS: deadline,
	})
	if err != nil {
		h.t.Fatalf("create incident: %v", err)
	}
	if silenced {
		contextJSON = fmt.Sprintf(`{"silenced_incident_id":%d,`, id) + contextJSON[1:]
	}
	if err := h.states.Upsert(h.ctx, sqlitestore.AlarmStateRow{
		ZoneID: "eg", State: hmenum.AlarmZoneStateTriggered, Mode: hmenum.AlarmMode(mode),
		BypassJSON: "[]", IncidentID: id,
		TimersJSON: fmt.Sprintf(`[{"kind":"trigger_time","deadline_ms":%d,"remaining_ms":20000,"persisted_at_ms":%d,"boot_count":1}]`,
			deadline, now),
		ContextJSON: contextJSON, UpdatedAtMS: now,
	}); err != nil {
		h.t.Fatalf("store state row: %v", err)
	}
}

// TestInterruptedRowWithoutItsIncident restores such a row after its
// incident got lost.
func TestInterruptedRowWithoutItsIncident(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.interruptedRow("full", `{"pre_trigger_state":"armed","pre_trigger_mode":"full"}`, false)
		if err := h.incidents.Close(h.ctx, 1, time.Now().UnixMilli(), "lost"); err != nil {
			t.Fatalf("close incident: %v", err)
		}
		h.start()
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		if !h.journal.has("incident_lost_on_restore") {
			t.Errorf("journal = %v, want the lost incident in it", h.journal.events())
		}
		h.wantCalls("stop all")
	})
}

// TestInterruptedRowUnderAnImplausibleClock takes the rest of the alarm
// from the timer the old row kept.
func TestInterruptedRowUnderAnImplausibleClock(t *testing.T) {
	twoLives(t, func(h *harness) {
		h.seedStandardZone()
		h.seedSmoke()
		h.interruptedRow("full", `{"pre_trigger_state":"armed","pre_trigger_mode":"full"}`, false)
	}, func(h *harness) {
		h.start()
		h.wantCalls()
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		h.advance(20 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
	})
}
