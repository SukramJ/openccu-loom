// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// A zone whose stored configuration cannot be read is left out of a start and
// resumes with its repair. The tests in this file expect of the repair what a
// restart with a readable configuration gives.

const breakPanicZone = `UPDATE alarm_zones SET config_json = '{"modes":'`

// repairZone gives the zone back the configuration it had, the way the
// management surface does.
func (s *panicStack) repairZone(config string) {
	s.t.Helper()
	if _, err := s.db.Exec(`UPDATE alarm_zones SET config_json = ?`, config); err != nil {
		s.t.Fatalf("repair the zone: %v", err)
	}
	if err := s.alarmSvc.Reload(s.t.Context()); err != nil {
		s.t.Fatalf("reload: %v", err)
	}
}

// zoneConfigJSON is the stored configuration of the zone.
func (s *panicStack) zoneConfigJSON() (config string) {
	s.t.Helper()
	if err := s.db.QueryRow(`SELECT config_json FROM alarm_zones`).Scan(&config); err != nil {
		s.t.Fatalf("read the zone: %v", err)
	}
	return config
}

// TestAnAlarmResumedByARepairIsKnownButNotReportedAgain leaves out the zone
// of a running smoke alarm that a panic key joined. With the repair the zone
// shows the alarm and its source, and nobody is told again.
func TestAnAlarmResumedByARepairIsKnownButNotReportedAgain(t *testing.T) {
	t.Parallel()
	opts := panicStackOptions{visibility: hmenum.DuressVisibilityFull, smoke: true}
	s := newPanicStack(t, opts)
	s.contact(motionChan, true)
	s.await("the smoke alarm", func() bool { return s.triggers.Load() == 1 })
	if err := s.alarmSvc.Engine().PanicTrigger(t.Context(), panicZone, false, "Fernbedienung", engine.CodeSourceRemote); err != nil {
		t.Fatalf("panic key: %v", err)
	}
	config := s.zoneConfigJSON()
	opts.after, opts.sql = s, breakPanicZone
	s = newPanicStack(t, opts)
	s.repairZone(config)
	for range 2 {
		s.settle()
		var snap hmapi.SecuritySnapshot
		s.get("/security", &snap)
		if !s.panicClass(snap).Active {
			t.Error("the panic is over after the repair")
		}
		z := snap.Zones[0]
		if z.State != string(hmenum.AlarmZoneStateTriggered) || z.IncidentID != 1 || len(z.ByClass["smoke"]) != 1 {
			t.Errorf("zone = %+v, want it triggered by the smoke detector", z)
		}
		if got := s.reports(); len(got) != 0 {
			t.Errorf("reported again after the repair: %q", got)
		}
		// A further change of the configuration finds the alarm known.
		s.repairZone(config)
	}
}

// TestAnIncidentOpenedByARepairIsReported lets an entry delay run out while
// the zone is left out. The repair opens the intrusion, and nobody has
// reported it yet.
func TestAnIncidentOpenedByARepairIsReported(t *testing.T) {
	t.Parallel()
	opts := panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, button: true}
	s := newPanicStack(t, opts)
	s.armFull()
	s.contact(doorChan, true)
	s.await("the entry delay", func() bool { return s.zoneState() == hmenum.AlarmZoneStatePending })
	config := s.zoneConfigJSON()
	opts.after, opts.sql = s, breakPanicZone
	s = newPanicStack(t, opts)
	time.Sleep(2100 * time.Millisecond)
	s.repairZone(config)
	s.settle()
	if s.zoneState() != hmenum.AlarmZoneStateTriggered {
		t.Fatalf("the zone is %s after the repair, want triggered", s.zoneState())
	}
	if got, want := s.reports(), []string{"event intrusion"}; !slices.Equal(got, want) {
		t.Errorf("reports after the repair = %q, want %q", got, want)
	}
}

// TestAHiddenPanicResumedByARepairStaysHidden resumes a hidden panic with the
// repair. No shown surface may name it, and it is not reported a second time.
func TestAHiddenPanicResumedByARepairStaysHidden(t *testing.T) {
	t.Parallel()
	opts := panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, button: true, silent: true}
	s := newPanicStack(t, opts)
	s.press()
	s.await("the alarm engine to take the press", func() bool { return s.triggers.Load() == 1 })
	config := s.zoneConfigJSON()
	opts.after, opts.sql = s, breakPanicZone
	s = newPanicStack(t, opts)
	s.repairZone(config)
	s.settle()
	open, err := sqlitestore.NewAlarmIncidentStore(s.db).ListOpenByZone(t.Context(), panicZone)
	if err != nil || len(open) != 1 || !open[0].Hidden {
		t.Fatalf("open incidents after the repair = %+v (%v), want the hidden one", open, err)
	}
	var snap hmapi.SecuritySnapshot
	s.get("/security", &snap)
	if s.panicClass(snap).Active || s.triggers.Load() != 0 || len(s.reports()) != 0 {
		t.Errorf("the hidden panic was announced again: reports = %q, snapshot = %+v", s.reports(), snap)
	}
	for _, z := range snap.Zones {
		if z.State == string(hmenum.AlarmZoneStateTriggered) || z.IncidentID != 0 || len(z.Sources) != 0 {
			t.Errorf("the hidden panic shows in the zone: %+v", z)
		}
	}
}
