// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

const brokenZoneConfig = `{"modes":`

// storeZoneConfig overwrites the stored configuration of zone "eg".
func (h *harness) storeZoneConfig(config string) {
	h.t.Helper()
	if err := h.zones.Upsert(h.ctx, sqlitestore.AlarmZoneRow{ID: "eg", Name: "Erdgeschoss", ConfigJSON: config}); err != nil {
		h.t.Fatalf("store zone: %v", err)
	}
}

func (h *harness) reload() {
	h.t.Helper()
	if err := h.eng.Reload(h.ctx); err != nil {
		h.t.Fatalf("Reload: %v", err)
	}
}

// zoneFaults counts the reports of an unreadable zone, and fails on a report
// about one of its sensors: the zone says it all.
func (h *harness) zoneFaults() int {
	h.t.Helper()
	n := 0
	for _, e := range h.journal.entriesOfClass(hmenum.AlarmJournalClassFault) {
		switch e.Event {
		case "zone_config_unparseable":
			n++
		case "sensor_config_unparseable":
			h.t.Errorf("a sensor of the zone was reported on its own: %+v", e)
		}
	}
	return n
}

// TestAnUnreadableZoneKeepsItsStateUntilItIsRepaired leaves a zone out of a
// start, in every state it can be in, and expects the state back with the
// repaired configuration.
func TestAnUnreadableZoneKeepsItsStateUntilItIsRepaired(t *testing.T) {
	for _, state := range []hmenum.AlarmZoneState{
		hmenum.AlarmZoneStateDisarmed, hmenum.AlarmZoneStateArmed, hmenum.AlarmZoneStateTriggered,
	} {
		t.Run(string(state), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedStandardZone()
				h.start()
				if state != hmenum.AlarmZoneStateDisarmed {
					h.armFull()
				}
				if state == hmenum.AlarmZoneStateTriggered {
					h.eng.HandleSensorEvent(h.ctx, "window", true)
				}
				h.wantState("eg", state)
				if err := h.sensors.Upsert(h.ctx, sqlitestore.AlarmSensorRow{
					ID: "terrace", ZoneID: "eg", CentralName: "ccu-test", ChannelAddress: "t:1", Parameter: "STATE",
					SensorType: hmenum.AlarmSensorTypeDoor, ConfigJSON: `{"modes":`,
				}); err != nil {
					t.Fatalf("seed sensor: %v", err)
				}
				h.storeZoneConfig(brokenZoneConfig)

				h.restart(time.Second)
				h.reload()
				if n := h.zoneFaults(); n != 1 {
					t.Errorf("reported %d times over a start and a reload, want once", n)
				}
				if _, ok := h.eng.Zone("eg"); ok {
					t.Error("the engine runs a zone whose configuration it cannot read")
				}

				if err := h.sensors.Delete(h.ctx, "terrace"); err != nil {
					t.Fatalf("delete sensor: %v", err)
				}
				h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
				h.reload()
				h.wantState("eg", state)
				if state == hmenum.AlarmZoneStateTriggered && h.outputs.fireCount() != 1 {
					t.Errorf("fired %d times, want the alarm resumed", h.outputs.fireCount())
				}
				if state == hmenum.AlarmZoneStateArmed {
					h.eng.HandleSensorEvent(h.ctx, "window", true)
					h.wantState("eg", hmenum.AlarmZoneStateTriggered)
				}

				// Broken once more, it is a new fault.
				h.storeZoneConfig(brokenZoneConfig)
				h.reload()
				if n := h.zoneFaults(); n != 2 {
					t.Errorf("reported %d times after it broke again, want 2", n)
				}
			})
		})
	}
}

// TestARunningZoneProtectsOnWithAnUnreadableConfiguration breaks the stored
// configuration of an armed zone. The engine goes on with the one it has:
// the zone still triggers, its siren still ends, and it can be disarmed.
func TestARunningZoneProtectsOnWithAnUnreadableConfiguration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.start()
		h.armFull()
		h.storeZoneConfig(brokenZoneConfig)
		h.reload()
		h.reload()
		if n := h.zoneFaults(); n != 1 {
			t.Errorf("reported %d times over two reloads, want once", n)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		h.reload()
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)
		h.advance(time.Minute)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		if h.outputs.stopCount() == 0 {
			t.Error("the siren was not stopped at the end of the trigger time")
		}
		if err := h.eng.Disarm(h.ctx, "eg", "tester", "rest"); err != nil {
			t.Errorf("Disarm: %v", err)
		}
	})
}

// TestAnUnreadableZoneCanBeSilenced silences a zone that was left out while
// its siren may still sound, for the zone and for the whole house. The
// silence holds when the repair resumes the alarm.
func TestAnUnreadableZoneCanBeSilenced(t *testing.T) {
	for _, all := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.seedStandardZone()
			h.start()
			h.armFull()
			h.eng.HandleSensorEvent(h.ctx, "window", true)
			h.storeZoneConfig(brokenZoneConfig)
			h.restart(time.Second)

			if all {
				h.eng.SilenceAll(h.ctx, "tester", "rest")
			} else if err := h.eng.Silence(h.ctx, "eg", "tester", "rest"); err != nil {
				t.Fatalf("Silence: %v", err)
			}
			if !slices.Contains(h.outputs.callLog(), "stop all") {
				t.Errorf("calls = %v, want the outputs of the zone stopped", h.outputs.callLog())
			}
			h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
			h.reload()
			h.wantState("eg", hmenum.AlarmZoneStateTriggered)
			if n := h.outputs.fireCount(); n != 0 {
				t.Errorf("fired %d times after the silence, want none", n)
			}
		})
	}
}

// TestRemovingAnUnreadableZoneRemovesItsState deletes a zone that was left
// out, together with what the store still holds of its alarm.
func TestRemovingAnUnreadableZoneRemovesItsState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		h.start()
		h.armFull()
		h.eng.HandleSensorEvent(h.ctx, "window", true)
		h.storeZoneConfig(brokenZoneConfig)
		h.restart(time.Second)
		if err := h.zones.Delete(h.ctx, "eg"); err != nil {
			t.Fatalf("delete: %v", err)
		}
		h.reload()
		if _, ok, err := h.states.Get(h.ctx, "eg"); err != nil || ok {
			t.Errorf("state row left: %v (%v)", ok, err)
		}
		if inc, ok := h.openIncident("eg"); ok {
			t.Errorf("incident left open: %+v", inc)
		}
	})
}
