// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// This file covers sensors on a button-press parameter. The CCU reports a
// press as true and never reports its end, and the channel model keeps the
// last press as its value; fakeReader stands in for that model.

// seedButton enrolls a sensor on parameter and lets the reader report it
// pressed from then on, as the model does after the first press.
func (h *harness) seedButton(id string, parameter hmenum.Parameter, typ hmenum.AlarmSensorType, cfg engine.SensorConfig) {
	h.t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		h.t.Fatalf("marshal sensor config: %v", err)
	}
	now := testStart.UnixMilli()
	if err := h.sensors.Upsert(h.ctx, sqlitestore.AlarmSensorRow{
		ID: id, ZoneID: "eg", CentralName: "ccu-test", InterfaceID: "HmIP-RF",
		ChannelAddress: id + ":1", Parameter: string(parameter), SensorType: typ,
		Name: id, ConfigJSON: string(raw), CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		h.t.Fatalf("seed button: %v", err)
	}
	h.reader.set(id, true)
}

func (h *harness) disarm() {
	h.t.Helper()
	if err := h.eng.Disarm(h.ctx, "eg", "tester", "test"); err != nil {
		h.t.Fatalf("disarm: %v", err)
	}
	h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
}

// TestButtonSensorFiresOnEveryPress presses three times in one daemon run,
// across arming and a configuration reload. No press blocks the next
// arming, and each of them raises an alarm.
func TestButtonSensorFiresOnEveryPress(t *testing.T) {
	armed := []hmenum.AlarmMode{hmenum.AlarmModeFull}
	for _, tc := range []struct {
		typ hmenum.AlarmSensorType
		cfg engine.SensorConfig
	}{
		{hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true}},
		{hmenum.AlarmSensorTypeHazard, engine.SensorConfig{AlwaysOn: true}},
		{hmenum.AlarmSensorTypeDoor, engine.SensorConfig{Modes: armed}},
	} {
		t.Run(string(tc.typ), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
				h.seedButton("button", hmenum.ParameterPressShort, tc.typ, tc.cfg)
				h.start()

				for press := 1; press <= 3; press++ {
					h.armFull()
					h.eng.HandleSensorEvent(h.ctx, "button", true)
					h.wantState("eg", hmenum.AlarmZoneStateTriggered)
					if n := h.outputs.fireCount(); n != press {
						t.Fatalf("after press %d: %d output cycles, want %d", press, n, press)
					}
					h.disarm()
					if err := h.eng.Reload(h.ctx); err != nil {
						t.Fatalf("reload: %v", err)
					}
				}
			})
		})
	}
}

// TestHeldButtonIsOnePress sends the repeats of a held button into the
// incident its first press opened: no second output cycle, no journal row.
// The next press after the incident counts again.
func TestHeldButtonIsOnePress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
		h.seedButton("button", hmenum.ParameterPressLong, hmenum.AlarmSensorTypePanic, engine.SensorConfig{AlwaysOn: true})
		h.start()

		h.eng.HandleSensorEvent(h.ctx, "button", true)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		rows := len(h.journal.all())
		for range 4 {
			h.eng.HandleSensorEvent(h.ctx, "button", true)
		}
		if n := h.outputs.fireCount(); n != 1 {
			t.Errorf("%d output cycles for one held press, want 1", n)
		}
		if got := h.journal.all(); len(got) != rows {
			t.Errorf("the repeats wrote journal rows: %+v", got[rows:])
		}

		h.disarm()
		h.eng.HandleSensorEvent(h.ctx, "button", true)
		if n := h.outputs.fireCount(); n != 2 {
			t.Errorf("%d output cycles after a new press, want 2", n)
		}
	})
}

// TestButtonPressIsNoOpenContact reports a press while disarmed, armed and
// across a restart. A pressed button is not an open window: it blocks no
// arming, and the value the model still holds is not an activation that
// happened during the downtime.
func TestButtonPressIsNoOpenContact(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
		h.seedButton("button", hmenum.ParameterPressShort, hmenum.AlarmSensorTypeDoor, engine.SensorConfig{
			Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull},
		})
		h.start()

		h.eng.HandleSensorEvent(h.ctx, "button", true)
		h.armFull()
		h.restart(0)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		h.eng.ReevaluateSensors(h.ctx)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)

		// The end of a press, should a device ever report one, is nothing.
		h.eng.HandleSensorEvent(h.ctx, "button", false)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		h.eng.HandleSensorEvent(h.ctx, "button", true)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
	})
}

// TestStoredHoldTimeOnAButtonIsIgnored fires at once although the stored
// row asks for a hold time, which no press could outlast.
func TestStoredHoldTimeOnAButtonIsIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
		h.seedButton("button", hmenum.ParameterPressShort, hmenum.AlarmSensorTypeDoor, engine.SensorConfig{
			Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}, HoldTimeSeconds: 30,
		})
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "button", true)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
	})
}

// TestWalkTestSeesAButton counts a pressed button as walked.
func TestWalkTestSeesAButton(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
		h.seedButton("button", hmenum.ParameterPressShort, hmenum.AlarmSensorTypeDoor, engine.SensorConfig{
			Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull},
		})
		h.start()
		if err := h.eng.WalkTestStart(h.ctx, "eg", "tester", "test"); err != nil {
			t.Fatalf("start walk test: %v", err)
		}
		h.eng.HandleSensorEvent(h.ctx, "button", true)
		st, err := h.eng.WalkTestStatus("eg")
		if err != nil || st.Seen != 1 {
			t.Errorf("walk test = %+v, %v; want the button seen", st, err)
		}
	})
}
