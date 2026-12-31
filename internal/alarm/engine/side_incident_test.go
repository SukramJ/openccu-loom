// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// This file covers an always-on alarm running beside the arm-state
// machine: what the zone goes on doing underneath, what it shows
// meanwhile, and what each verb does to it.

// alarmSources are the two ways a loud always-on alarm starts.
var alarmSources = []struct {
	name string
	kind string
	fire func(h *harness)
}{
	{"smoke", "hazard", func(h *harness) { h.eng.HandleSensorEvent(h.ctx, "smoke", true) }},
	{"panic key", "panic", func(h *harness) {
		if err := h.eng.PanicTrigger(h.ctx, "eg", false, "tester", "test"); err != nil {
			h.t.Fatalf("panic trigger: %v", err)
		}
	}},
}

// seedSmoke enrolls a smoke detector in zone "eg".
func (h *harness) seedSmoke() {
	h.t.Helper()
	h.seedSensor("smoke", "eg", hmenum.AlarmSensorTypeHazard, engine.SensorConfig{AlwaysOn: true})
}

// openKinds returns the cause kind of every open incident of zone "eg",
// by incident id.
func (h *harness) openKinds() map[int64]string {
	h.t.Helper()
	open, err := h.incidents.ListOpenByZone(h.ctx, "eg")
	if err != nil {
		h.t.Fatalf("list open incidents: %v", err)
	}
	out := map[int64]string{}
	for i := range open {
		var cause alwaysOnCause
		if err := jsonUnmarshal(open[i].CauseJSON, &cause); err != nil {
			h.t.Fatalf("cause of incident %d: %v", open[i].ID, err)
		}
		out[open[i].ID] = cause.Kind
	}
	return out
}

// incidentOf returns the id of the open incident with the given cause
// kind.
func (h *harness) incidentOf(kind string) int64 {
	h.t.Helper()
	open := h.openKinds()
	for id, k := range open {
		if k == kind {
			return id
		}
	}
	h.t.Fatalf("no open %s incident among %v", kind, open)
	return 0
}

// stateLog renders the published state events as "from>to/mode".
func (h *harness) stateLog() []string {
	changes := h.sink.stateChanges()
	out := make([]string, 0, len(changes))
	for i := range changes {
		e := &changes[i]
		out = append(out, fmt.Sprintf("%s>%s/%s", e.From, e.To, e.Mode))
	}
	return out
}

func (h *harness) wantCalls(want ...string) {
	h.t.Helper()
	if got := h.outputs.callLog(); !slices.Equal(got, want) {
		h.t.Errorf("output calls = %v, want %v", got, want)
	}
}

// TestBreakInDuringAnAlwaysOnAlarmRaisesItsOwnAlarm starts a smoke or
// panic alarm in each armed-side state and breaks in while it runs. The
// intrusion is an alarm of its own, and the first alarm ending takes only
// its own outputs with it.
func TestBreakInDuringAnAlwaysOnAlarmRaisesItsOwnAlarm(t *testing.T) {
	stages := []struct {
		name    string
		prepare func(h *harness)
		breakIn func(h *harness)
		cause   string
		sensor  string
	}{
		{
			name: "entry delay",
			prepare: func(h *harness) {
				h.armFull()
				h.eng.HandleSensorEvent(h.ctx, "door", true)
				h.wantState("eg", hmenum.AlarmZoneStatePending)
			},
			breakIn: func(h *harness) { h.advance(15 * time.Second) },
			cause:   "pending_elapsed", sensor: "door",
		},
		{
			name: "exit delay",
			prepare: func(h *harness) {
				if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull}); err != nil {
					h.t.Fatalf("arm: %v", err)
				}
			},
			breakIn: func(h *harness) {
				h.advance(30 * time.Second)
				if !h.journal.has("armed") {
					h.t.Fatal("the exit delay did not complete during the alarm")
				}
				h.eng.HandleSensorEvent(h.ctx, "window", true)
			},
			cause: "sensor", sensor: "window",
		},
		{
			name:    "armed",
			prepare: func(h *harness) { h.armFull() },
			breakIn: func(h *harness) {
				h.advance(10 * time.Second)
				h.eng.HandleSensorEvent(h.ctx, "window", true)
			},
			cause: "sensor", sensor: "window",
		},
	}
	for _, stage := range stages {
		for _, src := range alarmSources {
			t.Run(stage.name+"/"+src.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					h := newHarness(t)
					h.seedStandardZone()
					h.seedSmoke()
					h.start()
					stage.prepare(h)

					src.fire(h)
					h.wantState("eg", hmenum.AlarmZoneStateTriggered)
					first := h.incidentOf(src.kind)

					stage.breakIn(h)
					second := h.incidentOf(stage.cause)
					if open := h.openKinds(); len(open) != 2 {
						t.Fatalf("open incidents = %v, want the %s and the intrusion", open, src.name)
					}
					snap := h.mustSnapshot("eg")
					if snap.IncidentID != second || snap.Mode != hmenum.AlarmModeFull {
						t.Errorf("snapshot names incident %d in mode %s, want the intrusion %d in full", snap.IncidentID, snap.Mode, second)
					}
					trig := h.sink.triggered()
					last := trig[len(trig)-1]
					if last.IncidentID != second || last.Cause != stage.cause || last.SensorID != stage.sensor {
						t.Errorf("last trigger event = %+v, want the intrusion by %s", last, stage.sensor)
					}
					if len(last.Sources) != 1 || last.Sources[0].SensorID != stage.sensor {
						t.Errorf("sources of the intrusion = %+v, want %s alone", last.Sources, stage.sensor)
					}

					h.advance(50 * time.Second)
					h.wantCalls(fmt.Sprintf("fire %d", first), fmt.Sprintf("fire %d", second), fmt.Sprintf("stop %d", first))
					h.wantState("eg", hmenum.AlarmZoneStateTriggered)
					h.advance(time.Minute)
					h.wantState("eg", hmenum.AlarmZoneStateArmed)
					if open := h.openKinds(); len(open) != 0 {
						t.Errorf("incidents left open: %v", open)
					}
				})
			})
		}
	}
}

// TestAlwaysOnAlarmsShareOneIncident starts a panic during an intrusion
// and lets the smoke detector join. The panic is an alarm of its own; the
// smoke is a further source of it and does not extend its window.
func TestAlwaysOnAlarmsShareOneIncident(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.seedSensor("panic", "eg", hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true})
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		intrusion := h.incidentOf("sensor")
		h.advance(10 * time.Second)
		h.eng.HandleSensorEvent(h.ctx, "panic", true)
		alarm := h.incidentOf("panic")
		h.advance(30 * time.Second)
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)

		if open := h.openKinds(); len(open) != 2 {
			t.Fatalf("open incidents = %v, want the intrusion and the panic", open)
		}
		if h.mustSnapshot("eg").IncidentID != intrusion {
			t.Errorf("the panel names incident %d, want the intrusion %d", h.mustSnapshot("eg").IncidentID, intrusion)
		}
		trig := h.sink.triggered()
		if len(trig) != 3 {
			t.Fatalf("%d trigger events, want intrusion, panic and the joined source", len(trig))
		}
		if e := trig[0]; len(e.Sources) != 1 || e.Sources[0].SensorID != "window" {
			t.Errorf("intrusion sources = %+v, want the window alone", e.Sources)
		}
		joined := trig[2]
		if joined.IncidentID != alarm || joined.Cause != "panic" || len(joined.Sources) != 2 {
			t.Errorf("joined event = %+v, want the panic with two sources", joined)
		}

		// 60 s after the panic, not after the smoke.
		h.advance(30 * time.Second)
		if open := h.openKinds(); open[alarm] != "" {
			t.Errorf("the panic is still open after its window: %v", open)
		}
	})
}

// TestHazardWhileDisarmedPublishesTheSameEventsAsEver pins the whole
// outward sequence of the plain case.
func TestHazardWhileDisarmedPublishesTheSameEventsAsEver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.advance(engine.DefaultTriggerSeconds * time.Second)

		var got []string
		h.sink.mu.Lock()
		for _, e := range h.sink.events {
			switch e := e.(type) {
			case hmevent.AlarmTriggeredEvent:
				got = append(got, fmt.Sprintf("triggered %d %s %s/%s %d", e.IncidentID, e.Cause, e.SensorID, e.Mode, len(e.Sources)))
			case hmevent.AlarmStateChangedEvent:
				got = append(got, fmt.Sprintf("%s>%s/%s %d by %s from %s", e.From, e.To, e.Mode, e.IncidentID, e.ChangedBy, e.Source))
			}
		}
		h.sink.mu.Unlock()
		want := []string{
			"triggered 1 hazard smoke/disarmed 1",
			"disarmed>triggered/disarmed 1 by smoke from engine",
			"triggered>disarmed/disarmed 0 by engine from engine",
		}
		if !slices.Equal(got, want) {
			t.Errorf("events =\n%q\nwant\n%q", got, want)
		}
		if ev := h.journal.events(); !slices.Equal(ev, []string{"triggered", "always_on_elapsed"}) {
			t.Errorf("journal = %v", ev)
		}
	})
}

// shortAlarmZone is the standard zone with an alarm shorter than the
// entry delay, and with countdown tones.
func (h *harness) shortAlarmZone() {
	h.t.Helper()
	cfg := defaultZoneConfig()
	full := cfg.Modes[hmenum.AlarmModeFull]
	full.TriggerSeconds = 5
	full.Outputs.CountdownTicks = true
	cfg.Modes[hmenum.AlarmModeFull] = full
	h.seedStandardZone()
	h.seedZone("eg", "Erdgeschoss", cfg)
	h.seedSmoke()
}

// TestCountdownIsNotShownDuringAnAlarm runs a smoke alarm inside the entry
// delay. The zone shows triggered without a countdown, the warning tones
// go on, and the countdown comes back with what is left of it.
func TestCountdownIsNotShownDuringAnAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.shortAlarmZone()
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "door", true)
		frames, tones := len(h.sink.countdowns()), len(chirpKinds(h.outputs))

		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		for range 4 {
			h.advance(time.Second)
		}
		if n := len(h.sink.countdowns()) - frames; n != 0 {
			t.Errorf("%d countdown frames during the alarm, want none", n)
		}
		if n := len(chirpKinds(h.outputs)) - tones; n != 4 {
			t.Errorf("%d warning tones during the alarm, want 4", n)
		}
		if snap := h.mustSnapshot("eg"); snap.TimerKind != "" || snap.TimerRemaining != 0 {
			t.Errorf("snapshot shows countdown %q with %s left", snap.TimerKind, snap.TimerRemaining)
		}

		h.advance(time.Second)
		snap := h.mustSnapshot("eg")
		if snap.State != hmenum.AlarmZoneStatePending || snap.TimerKind != engine.TimerKindEntry || snap.TimerRemaining != 10*time.Second {
			t.Errorf("after the alarm: %s with %q, %s left; want pending with 10s of the entry delay", snap.State, snap.TimerKind, snap.TimerRemaining)
		}
		h.advance(time.Second)
		if len(h.sink.countdowns()) == frames {
			t.Error("no countdown frame after the alarm")
		}
		want := []string{"armed>pending/full", "pending>triggered/full", "triggered>pending/full"}
		if got := h.stateLog(); !slices.Equal(got[len(got)-3:], want) {
			t.Errorf("state events = %v, want them to end with %v", got, want)
		}
	})
}

// TestModeChangeUnderAnAlarmIsPublished lets an intrusion end with a
// disarm while a panic is still shown: the state stays triggered, but the
// mode it is reported with changes.
func TestModeChangeUnderAnAlarmIsPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		cfg := defaultZoneConfig()
		cfg.PostTrigger = hmenum.AlarmPostTriggerDisarm
		h.seedStandardZone()
		h.seedZone("eg", "Erdgeschoss", cfg)
		h.seedSmoke()
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.advance(30 * time.Second)
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)

		want := []string{"armed>triggered/full", "triggered>triggered/disarmed", "triggered>disarmed/disarmed"}
		if got := h.stateLog(); !slices.Equal(got[len(got)-3:], want) {
			t.Errorf("state events = %v, want them to end with %v", got, want)
		}
	})
}

// TestDisarmDuringAHazardNeedsTheCode covers a zone whose machine is
// disarmed while it shows a smoke alarm: ending the alarm is no idle
// disarm, so the zone's code policy applies.
func TestDisarmDuringAHazardNeedsTheCode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		required := true
		h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(false, &required, nil))
		h.seedSmoke()
		codes := newFakeCodeValidator(map[string]codeResult{"1234": {identity: "Anna"}})
		h.startWithValidator(codes)
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "0000"); !errors.Is(err, engine.ErrInvalidCode) {
			t.Fatalf("disarm with a wrong code: %v, want ErrInvalidCode", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "1234"); err != nil {
			t.Fatalf("disarm: %v", err)
		}
		if n := codes.duressProbeCount(); n != 0 {
			t.Errorf("%d look-ups of the idle disarm, want the codes checked for real only", n)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		h.wantCalls("fire 1", "stop all")
		if open := h.openKinds(); len(open) != 0 {
			t.Errorf("incidents left open: %v", open)
		}
	})
}

// openBoth opens an intrusion and, on top, a smoke alarm.
func (h *harness) openBoth() (intrusion, smoke int64) {
	h.t.Helper()
	h.armFull()
	h.eng.HandleSensorEvent(h.ctx, "window", true)
	h.eng.HandleSensorEvent(h.ctx, "smoke", true)
	return h.incidentOf("sensor"), h.incidentOf("hazard")
}

// TestDisarmEndsEveryAlarm disarms a zone with two alarms.
func TestDisarmEndsEveryAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		intrusion, smoke := h.openBoth()
		h.disarm()
		if open := h.openKinds(); len(open) != 0 {
			t.Errorf("incidents left open: %v", open)
		}
		h.wantCalls(fmt.Sprintf("fire %d", intrusion), fmt.Sprintf("fire %d", smoke), "stop all")
		if n := h.pendingTimerCount(); n != 0 {
			t.Errorf("%d timers left running", n)
		}
	})
}

// TestSilenceCoversEveryShownAlarm silences a zone with two alarms. Both
// incidents are marked and journalled, and neither the re-trigger cycle of
// the intrusion nor a further source of the smoke alarm fires again. The
// further source is recorded all the same.
func TestSilenceCoversEveryShownAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		cfg := defaultZoneConfig()
		full := cfg.Modes[hmenum.AlarmModeFull]
		full.MaxRetriggerCycles = 3
		cfg.Modes[hmenum.AlarmModeFull] = full
		h.seedStandardZone()
		h.seedZone("eg", "Erdgeschoss", cfg)
		h.seedSmoke()
		h.seedButton("button", hmenum.ParameterPressShort, hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true})
		h.start()
		intrusion, smoke := h.openBoth()
		if err := h.eng.Silence(h.ctx, "eg", "tester", "test"); err != nil {
			t.Fatalf("silence: %v", err)
		}
		silenced := h.journal.entriesOfClass(hmenum.AlarmJournalClassSilence)
		rows := make([]int64, 0, len(silenced))
		for _, e := range silenced {
			rows = append(rows, e.IncidentID)
		}
		if !slices.Equal(rows, []int64{intrusion, smoke}) {
			t.Errorf("silence rows for incidents %v, want %d and %d", rows, intrusion, smoke)
		}
		for _, id := range []int64{intrusion, smoke} {
			if inc, _, err := h.incidents.Get(h.ctx, id); err != nil || !inc.Silenced {
				t.Errorf("incident %d is not marked silenced (%v)", id, err)
			}
		}

		h.eng.HandleSensorEvent(h.ctx, "button", true)
		trig := h.sink.triggered()
		if last := trig[len(trig)-1]; last.IncidentID != smoke || len(last.Sources) != 2 {
			t.Errorf("the press during the silenced alarm is not recorded: %+v", last)
		}
		if !h.journal.coalesced("always_on_activation") {
			t.Error("the press during the silenced alarm is not journalled, or each press on its own")
		}
		h.advance(time.Minute)
		if n := h.outputs.fireCount(); n != 2 {
			t.Errorf("%d output cycles, want the two before the silence", n)
		}
	})
}

// TestAlarmAfterASilenceSounds opens a smoke alarm on top of a silenced
// intrusion. It is a new alarm, and the zone does not show as silenced.
func TestAlarmAfterASilenceSounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		if err := h.eng.Silence(h.ctx, "eg", "tester", "test"); err != nil {
			t.Fatalf("silence: %v", err)
		}
		if !h.mustSnapshot("eg").IncidentSilenced {
			t.Error("the silenced intrusion does not show as silenced")
		}
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		if n := h.outputs.fireCount(); n != 2 {
			t.Errorf("%d output cycles, want the intrusion's and the smoke alarm's", n)
		}
		if h.mustSnapshot("eg").IncidentSilenced {
			t.Error("the zone shows as silenced while the smoke alarm sounds")
		}
	})
}

// TestAcknowledgeNamesTheShownIncident acknowledges with one and with two
// alarms open.
func TestAcknowledgeNamesTheShownIncident(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		acknowledged := func() int64 {
			t.Helper()
			h.journal.reset()
			if err := h.eng.Acknowledge(h.ctx, "eg", "tester", "test"); err != nil {
				t.Fatalf("acknowledge: %v", err)
			}
			return h.journal.all()[0].IncidentID
		}
		if err := h.eng.Acknowledge(h.ctx, "eg", "tester", "test"); !errors.Is(err, engine.ErrNoIncident) {
			t.Fatalf("acknowledge without an alarm: %v, want ErrNoIncident", err)
		}
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		if got, want := acknowledged(), h.incidentOf("hazard"); got != want {
			t.Errorf("acknowledged incident %d, want the smoke alarm %d", got, want)
		}
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		if got, want := acknowledged(), h.incidentOf("sensor"); got != want {
			t.Errorf("acknowledged incident %d, want the intrusion %d", got, want)
		}
	})
}

// TestAZoneThatShowsAnAlarmStartsNothing runs the verbs that need a quiet
// zone against a disarmed one with a smoke alarm.
func TestAZoneThatShowsAnAlarmStartsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.seedSensor("bell", "eg", hmenum.AlarmSensorTypeDoor, engine.SensorConfig{
			Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}, Chime: true,
		})
		h.start()
		if err := h.eng.WalkTestStart(h.ctx, "eg", "tester", "test"); err != nil {
			t.Fatalf("walk test: %v", err)
		}
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)

		h.eng.HandleSensorEvent(h.ctx, "bell", true)
		if st, _ := h.eng.WalkTestStatus("eg"); st.Seen != 0 {
			t.Errorf("the walk test counted %d sensors during the alarm", st.Seen)
		}
		if hasChirp(h.outputs, engine.ChirpChime) {
			t.Error("the door chime sounded during the alarm")
		}
		if _, err := h.eng.WalkTestStop(h.ctx, "eg", "tester", "test"); err != nil {
			t.Fatalf("walk test stop: %v", err)
		}
		if err := h.eng.WalkTestStart(h.ctx, "eg", "tester", "test"); !errors.Is(err, engine.ErrInvalidState) {
			t.Errorf("walk test during the alarm: %v, want ErrInvalidState", err)
		}
		if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, Force: true}); !errors.Is(err, engine.ErrInvalidState) {
			t.Errorf("arm during the alarm: %v, want ErrInvalidState", err)
		}
		if adopted, err := h.eng.AdoptSounding(h.ctx, "eg", []string{"siren"}); err != nil || adopted {
			t.Errorf("adopted = %v (%v): the sounding siren belongs to the smoke alarm", adopted, err)
		}
	})
}

// TestAutoRearmWaitsForTheAlarmToEnd lets the quiet period run out during
// a smoke alarm. The zone re-arms once it has been quiet afterwards.
func TestAutoRearmWaitsForTheAlarmToEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		seedAutoRearmZone(h)
		h.seedSmoke()
		h.start()
		triggerAndDisarm(h)
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.eng.HandleSensorEvent(h.ctx, "smoke", false)
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		if !h.journal.has("auto_rearm_deferred") {
			t.Fatalf("the quiet period did not restart; journal = %v", h.journal.events())
		}
		for range engine.DefaultTriggerSeconds/30 - 1 {
			h.wantState("eg", hmenum.AlarmZoneStateTriggered)
			h.advance(30 * time.Second)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArming)
	})
}

// TestDroppedZoneTakesItsAlarmAlong removes a disarmed zone from the
// configuration while its smoke alarm runs.
func TestDroppedZoneTakesItsAlarmAlong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		// The rows of a deleted zone cascade, so the incident is looked at
		// through what the engine did to it.
		if err := h.zones.Delete(h.ctx, "eg"); err != nil {
			t.Fatalf("delete zone: %v", err)
		}
		if err := h.eng.Reload(h.ctx); err != nil {
			t.Fatalf("reload: %v", err)
		}
		if !h.journal.has("zone_removed_while_armed") {
			t.Errorf("journal = %v, want the removal of an alarming zone in it", h.journal.events())
		}
		h.wantCalls("fire 1", "stop all")
		if n := h.pendingTimerCount(); n != 0 {
			t.Errorf("%d timers outlive the zone", n)
		}
	})
}

// TestStopLeavesNoAlarmTimer stops the engine during a smoke alarm.
func TestStopLeavesNoAlarmTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.eng.Stop(h.ctx)
		if n := h.pendingTimerCount(); n != 0 {
			t.Errorf("%d timers left after the stop", n)
		}
	})
}

// TestUnpersistedAlarmsDoNotCutEachOtherOff runs two alarms the database
// refused to take, so neither has an id. The end of the first must not
// stop the second, which the driver layer could not tell from it.
func TestUnpersistedAlarmsDoNotCutEachOtherOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.start()
		h.armFull()
		if _, err := h.db.ExecContext(h.ctx, `CREATE TRIGGER refuse BEFORE INSERT ON alarm_incidents
			BEGIN SELECT RAISE(FAIL, 'disk full'); END`); err != nil {
			t.Fatalf("refuse inserts: %v", err)
		}
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.advance(30 * time.Second)
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		h.wantCalls("fire 0", "fire 0")
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		h.wantCalls("fire 0", "fire 0", "stop 0")
	})
}

// TestSmokeDuringTheDuressProbeIsNotDisarmedOnIt starts a smoke alarm
// while the disarm of the still quiet zone looks its code up. The look-up
// verified nothing, so ending the alarm resolves the code for real.
func TestSmokeDuringTheDuressProbeIsNotDisarmedOnIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		v := &duressBlockingValidator{entered: make(chan struct{}), release: make(chan struct{})}
		h.startWithValidator(v)

		disarmed := make(chan error, 1)
		go func() { disarmed <- h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "1234") }()
		<-v.entered
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		close(v.release)
		if err := <-disarmed; err != nil {
			t.Fatalf("disarm: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if v.validateCount() != 1 {
			t.Errorf("the code was validated %d times, want once", v.validateCount())
		}
	})
}

// TestStateEventNamesTheEndedIncidents lets an intrusion alarm run out while
// a smoke alarm keeps the zone triggered. No state event tells of that
// moment, so the next one has to name both incidents with their sources.
// A hidden panic is named on its own event alone.
func TestStateEventNamesTheEndedIncidents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.seedSmoke()
		h.seedSilentButtons("panic")
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.advance(30 * time.Second)
		h.eng.HandleSensorEvent(h.ctx, "smoke", true)
		h.press("panic")
		h.advance(40 * time.Second)
		if h.openKinds()[1] != "" || h.openKinds()[2] == "" {
			t.Fatalf("open incidents = %v, want the smoke alarm without the intrusion", h.openKinds())
		}
		if err := h.eng.DisarmByOperator(h.ctx, "eg", "x", engine.CodeSourceWSOperator, "", true); err != nil {
			t.Fatalf("disarm: %v", err)
		}
		// A later event has nothing left to name.
		h.eng.HandleSensorEvent(h.ctx, "window", false)
		h.armFull()
		var got []string
		for _, e := range h.sink.events {
			sc, ok := e.(hmevent.AlarmStateChangedEvent)
			if !ok {
				continue
			}
			for _, end := range sc.Ended {
				got = append(got, fmt.Sprintf("%s>%s covert %v: %d %s %s", sc.From, sc.To, sc.Covert, end.IncidentID, end.Cause, end.Sources[0].SensorID))
			}
		}
		want := []string{
			"triggered>disarmed covert false: 1 sensor window",
			"triggered>disarmed covert false: 2 hazard smoke",
			"triggered>disarmed covert true: -1 panic panic",
		}
		if !slices.Equal(got, want) {
			t.Errorf("ended incidents = %q, want %q", got, want)
		}
	})
}
