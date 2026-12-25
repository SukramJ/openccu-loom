// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"testing"
	"time"

	gosql "database/sql"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/store/session"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestSeamEffect_IncidentRecorder_ReachesTheStoreForALaterCentral asserts
// what the audit.incident_recorder seam's Why claims: that a central's
// diagnoses land as timeline rows where GET /incidents reads them, and that
// each row reaches the webhook bridge as an IncidentRecordedEvent.
//
// The central is registered AFTER the wiring runs. A seam that walked the
// registry once at wiring time would pass a test that registered first and
// fail every operator who adopts a CCU at runtime, so registering late is
// the only ordering that tells the two apart. The diagnosis comes from the
// central's own recorder, fed the signal the CCU's error callback feeds it,
// so the row is attributable to the timeline and to nothing else: no other
// path writes a row with a diagnosis code.
func TestSeamEffect_IncidentRecorder_ReachesTheStoreForALaterCentral(t *testing.T) {
	db := openMigratedTestDB(t, "seam_effect_incident.db")
	reg := central.NewRegistry()

	store, teardown := wireIncidentRecorder(context.Background(), db, reg, discardTestLogger())
	t.Cleanup(teardown)
	if store == nil {
		t.Fatal("wireIncidentRecorder returned no store — there would be nothing to read back")
	}

	const name = "late-central"
	iface := central.WireInterfaceID(name, hmenum.InterfaceHmIPRF)
	unit, err := central.New(central.Config{Name: name, Reports: discardReports{}})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if unit.Cache == nil || unit.Diagnoses == nil {
		t.Fatal("the central has no cache coordinator or diagnosis recorder — the seam's " +
			"collaborators have nowhere to attach, so this test would measure the fixture")
	}
	published := make(chan hmevent.IncidentRecordedEvent, 4)
	unit.EventBus.Subscribe(func(e hmevent.IncidentRecordedEvent) { published <- e })
	if err := reg.Register(unit); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	unit.Diagnoses.ObserveTopology(diagnosis.Topology{
		Host:       "ccu.invalid",
		Interfaces: []diagnosis.InterfaceTopology{{ID: iface, ListenerBound: true}},
	})
	unit.Diagnoses.ObserveCCUError(iface, -2, "seam effect probe")
	open := unit.Diagnoses.Open()
	if len(open) != 1 || open[0].ReportID == "" {
		t.Fatalf("precondition: open diagnoses = %+v, want one with a report", open)
	}

	var rows []sqlitestore.Incident
	deadline := time.Now().Add(5 * time.Second)
	for len(rows) == 0 && time.Now().Before(deadline) {
		rows, err = store.GetAllIncidents(context.Background(), name)
		if err != nil {
			t.Fatalf("read incidents: %v", err)
		}
		if len(rows) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("store holds %d row(s), want 1 — the diagnosis opened but no timeline row "+
			"reached the store the REST surface reads", len(rows))
	}
	if r := rows[0]; r.Type != hmenum.IncidentTypeDiagnosisOpened || r.Code != open[0].Code ||
		r.ReportID != open[0].ReportID || r.InterfaceID != iface {
		t.Errorf("timeline row = %+v, want diagnosis_opened with code %q, report %q on %s",
			r, open[0].Code, open[0].ReportID, iface)
	}
	select {
	case e := <-published:
		if e.Code != open[0].Code || e.ReportID != open[0].ReportID {
			t.Errorf("published incident = %+v, want code %q and report %q", e, open[0].Code, open[0].ReportID)
		}
	case <-time.After(5 * time.Second):
		t.Error("no IncidentRecordedEvent reached the central's bus — the webhook bridge never hears of the row")
	}
}

// discardReports is a report sink that keeps nothing: the recorder still
// hands out report ids, which is all the timeline carries.
type discardReports struct{}

func (discardReports) Keep(diagnosis.Cut) {}

// TestSeamEffect_SessionRecorderPersistence_SurvivesALaterCentral asserts
// the audit.session_recorder_persistence seam's Why: that a central's
// recorded session is written somewhere a support bundle can find it after
// a restart.
//
// The store is seeded directly and read back through the central, because
// that is the direction the Why is about. A store written but never read
// back leaves the bundle just as empty, and ReloadRecorderFromPersistence
// returns without doing anything when no store was wired — nothing else
// sets that field, so a session that comes back is attributable to this
// seam and to nothing else.
func TestSeamEffect_SessionRecorderPersistence_SurvivesALaterCentral(t *testing.T) {
	db := openMigratedTestDB(t, "seam_effect_session.db")
	reg := central.NewRegistry()

	teardown := wireSessionRecorderPersistence(db, reg, discardTestLogger())
	t.Cleanup(teardown)

	unit := registerSeamEffectCentral(t, reg, "late-central")
	if unit.Recorder == nil {
		t.Fatal("the registered central has no session recorder — the seam has nothing to " +
			"persist, so this test would measure the fixture")
	}

	seedPersistedSession(t, db, "late-central")

	unit.ReloadRecorderFromPersistence(context.Background())
	if len(unit.Recorder.GetSessions()) == 0 {
		t.Error("a persisted session did not come back through the central: no store reached " +
			"its recorder, so what the CCU said is written nowhere and a support bundle " +
			"taken after a restart has no trace of it")
	}
}

// TestSeamEffect_SessionRecorderPersistence_IsAttributableToTheSeam is the
// negative control: with the wiring not run, the same seeded session must
// NOT come back. Without it, the assertion above would also pass on a
// recorder that loaded from somewhere else.
func TestSeamEffect_SessionRecorderPersistence_IsAttributableToTheSeam(t *testing.T) {
	db := openMigratedTestDB(t, "seam_effect_session_control.db")
	reg := central.NewRegistry()

	unit := registerSeamEffectCentral(t, reg, "late-central")
	seedPersistedSession(t, db, "late-central")

	unit.ReloadRecorderFromPersistence(context.Background())
	if len(unit.Recorder.GetSessions()) != 0 {
		t.Error("the session came back without the seam being wired — something else reads " +
			"the store, so the test above proves nothing about this seam")
	}
}

// seedPersistedSession writes one row straight into the persistence store,
// standing in for a session recorded before the restart.
func seedPersistedSession(t *testing.T, db *gosql.DB, centralName string) {
	t.Helper()

	store := sqlitestore.NewSessionRecorderStore(db)
	err := store.PersistAll(context.Background(), centralName, "default", []session.PersistRow{{
		CentralName:  centralName,
		Slug:         "default",
		RPCType:      string(session.RPCTypeXML),
		Method:       "listDevices",
		FrozenParams: "[]",
		ResponseJSON: "[]",
		RecordedAt:   time.Now(),
		TTLSeconds:   3600,
	}})
	if err != nil {
		t.Fatalf("seed persisted session: %v", err)
	}
}

// registerSeamEffectCentral registers a central after the wiring under
// test has already run, which is the ordering every per-central seam has
// to survive.
func registerSeamEffectCentral(t *testing.T, reg *central.Registry, name string) *central.Unit {
	t.Helper()

	unit, err := central.New(central.Config{Name: name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	return unit
}
