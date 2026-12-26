// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

func freshAlarmIncidentStore(t *testing.T) *AlarmIncidentStore {
	t.Helper()
	return NewAlarmIncidentStore(openTestDB(t, "alarm_incidents.db"))
}

func baseAlarmIncident(zoneID string, startedAtMS int64) AlarmIncident {
	return AlarmIncident{
		ZoneID:            zoneID,
		Mode:              hmenum.AlarmModeFull,
		CauseJSON:         `{"sensor_id":"sensor-1"}`,
		StartedAtMS:       startedAtMS,
		TriggerDeadlineMS: startedAtMS + 60000,
		Silenced:          false,
		SilencedAtMS:      0,
		SilencedBy:        "",
		RetriggerCycles:   0,
		AcousticMS:        0,
		RestoreRefires:    0,
		ClosedAtMS:        0,
		CloseReason:       "",
	}
}

// TestAlarmIncidentStoreCreateGetRoundTrip verifies that every field of a
// newly created incident survives the Create -> Get round trip.
func TestAlarmIncidentStoreCreateGetRoundTrip(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	inc := baseAlarmIncident("zone-1", 1000)
	id, err := s.Create(ctx, inc)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id <= 0 {
		t.Fatalf("id=%d want >0", id)
	}

	got, ok, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get: want ok=true")
	}
	inc.ID = id
	if got != inc {
		t.Errorf("Get=%+v want %+v", got, inc)
	}
}

// TestAlarmIncidentStoreGetMissingReturnsFalse verifies that Get on an
// unknown id returns the zero value, false, nil.
func TestAlarmIncidentStoreGetMissingReturnsFalse(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	got, ok, err := s.Get(ctx, 999999)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if ok {
		t.Fatal("Get: want ok=false for missing id")
	}
	if got != (AlarmIncident{}) {
		t.Errorf("Get on miss returned non-zero incident: %+v", got)
	}
}

// TestAlarmIncidentStoreListOpenByZone verifies that ListOpenByZone
// returns every open incident of the zone, visible ones first and newest
// first within each group, and nothing that is closed or belongs to
// another zone.
func TestAlarmIncidentStoreListOpenByZone(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	if got, err := s.ListOpenByZone(ctx, "zone-1"); err != nil || len(got) != 0 {
		t.Fatalf("empty store: got %+v, err %v", got, err)
	}

	create := func(zone string, startedMS int64, hidden bool) int64 {
		t.Helper()
		inc := baseAlarmIncident(zone, startedMS)
		inc.Hidden = hidden
		id, err := s.Create(ctx, inc)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		return id
	}
	hiddenOld := create("zone-1", 1000, true)
	visibleOld := create("zone-1", 2000, false)
	closed := create("zone-1", 3000, false)
	visibleNew := create("zone-1", 4000, false)
	hiddenNew := create("zone-1", 5000, true)
	create("zone-2", 6000, false)
	create("zone-2", 6000, true)
	if err := s.Close(ctx, closed, 3500, "restored"); err != nil {
		t.Fatalf("Close: %v", err)
	}

	got, err := s.ListOpenByZone(ctx, "zone-1")
	if err != nil {
		t.Fatalf("ListOpenByZone: %v", err)
	}
	ids := make([]int64, 0, len(got))
	for i := range got {
		ids = append(ids, got[i].ID)
		if got[i].Hidden != (got[i].ID < 0) {
			t.Errorf("incident %d reads Hidden=%v", got[i].ID, got[i].Hidden)
		}
	}
	if want := []int64{visibleNew, visibleOld, hiddenNew, hiddenOld}; !slices.Equal(ids, want) {
		t.Errorf("open ids = %v, want %v", ids, want)
	}
}

// TestAlarmIncidentStoreHiddenLeavesVisibleIDsDense pins the property the
// hidden id space exists for: a hidden incident takes a negative id and
// leaves the table's own id sequence where it was, so the visible ids
// show no gap. The sequence counter is read directly as well, because a
// gap would otherwise only appear with the next visible incident.
func TestAlarmIncidentStoreHiddenLeavesVisibleIDsDense(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	hidden := []bool{true, false, true, true, false, true, false}
	want := []int64{-1, 1, -2, -3, 2, -4, 3}
	for i := range hidden {
		inc := baseAlarmIncident("zone-1", int64(1000+i))
		inc.Hidden = hidden[i]
		id, err := s.Create(ctx, inc)
		if err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
		if id != want[i] {
			t.Fatalf("Create %d (hidden=%v) returned id %d, want %d", i, hidden[i], id, want[i])
		}
		if seq := autoincrementSeq(t, s.db, "alarm_incidents"); seq != max(0, slices.Max(want[:i+1])) {
			t.Fatalf("after Create %d the sequence stands at %d", i, seq)
		}
	}

	// Purging every row must not disturb either numbering: the visible
	// sequence goes on where it was, the hidden one starts over.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM alarm_incidents`); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for _, tc := range []struct {
		hidden bool
		want   int64
	}{{true, -1}, {false, 4}} {
		inc := baseAlarmIncident("zone-1", 9000)
		inc.Hidden = tc.hidden
		id, err := s.Create(ctx, inc)
		if err != nil {
			t.Fatalf("Create after delete: %v", err)
		}
		if id != tc.want {
			t.Errorf("after delete: id %d (hidden=%v), want %d", id, tc.hidden, tc.want)
		}
	}
}

// TestAlarmIncidentStoreListByZoneSkipsHidden verifies that hidden
// incidents neither appear in the list nor use up its limit: a page that
// came back one short would give them away.
func TestAlarmIncidentStoreListByZoneSkipsHidden(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	for i, hidden := range []bool{false, true, false, true} {
		inc := baseAlarmIncident("zone-1", int64(1000+i))
		inc.Hidden = hidden
		if _, err := s.Create(ctx, inc); err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
	}
	for _, limit := range []int{0, 1, 2, 3} {
		got, err := s.ListByZone(ctx, "zone-1", limit)
		if err != nil {
			t.Fatalf("ListByZone(%d): %v", limit, err)
		}
		want := []int64{2, 1}
		if limit == 1 {
			want = want[:1]
		}
		ids := make([]int64, 0, len(got))
		for i := range got {
			ids = append(ids, got[i].ID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("ListByZone(limit %d) = %v, want %v", limit, ids, want)
		}
	}
}

// TestAlarmIncidentStoreHiddenCountersWork verifies that the by-id
// updates and the retention purge reach a hidden incident like any other.
func TestAlarmIncidentStoreHiddenCountersWork(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	inc := baseAlarmIncident("zone-1", 1000)
	inc.Hidden = true
	id, err := s.Create(ctx, inc)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.IncrementRestoreRefires(ctx, id); err != nil {
		t.Fatalf("IncrementRestoreRefires: %v", err)
	}
	if err := s.Close(ctx, id, 2000, "trigger_elapsed"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	got, ok, err := s.Get(ctx, id)
	if err != nil || !ok {
		t.Fatalf("Get: ok=%v err=%v", ok, err)
	}
	if !got.Hidden || got.RestoreRefires != 1 || got.ClosedAtMS != 2000 {
		t.Errorf("hidden incident reads back as %+v", got)
	}
	if n, err := s.PurgeClosedBefore(ctx, 3000); err != nil || n != 1 {
		t.Errorf("PurgeClosedBefore = %d, %v, want 1 row", n, err)
	}
}

// autoincrementSeq reads the id counter sqlite keeps for an AUTOINCREMENT
// table; 0 when the table has none yet.
func autoincrementSeq(t *testing.T, db *sql.DB, table string) int64 {
	t.Helper()
	var seq int64
	err := db.QueryRowContext(context.Background(),
		`SELECT COALESCE(MAX(seq), 0) FROM sqlite_sequence WHERE name = ?`, table).Scan(&seq)
	if err != nil {
		t.Fatalf("read sqlite_sequence: %v", err)
	}
	return seq
}

// TestAlarmIncidentStoreListByZone verifies ListByZone returns incidents of
// the given zone newest-first, and that limit caps the result.
func TestAlarmIncidentStoreListByZone(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	ids := make([]int64, 0, 3)
	for i := range 3 {
		id, err := s.Create(ctx, baseAlarmIncident("zone-1", int64(1000+i)))
		if err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
		ids = append(ids, id)
	}
	if _, err := s.Create(ctx, baseAlarmIncident("zone-2", 5000)); err != nil {
		t.Fatalf("Create zone-2: %v", err)
	}

	got, err := s.ListByZone(ctx, "zone-1", 0)
	if err != nil {
		t.Fatalf("ListByZone: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len=%d want 3", len(got))
	}
	for i, e := range got {
		want := ids[len(ids)-1-i]
		if e.ID != want {
			t.Errorf("got[%d].ID=%d want %d (newest-first)", i, e.ID, want)
		}
	}

	limited, err := s.ListByZone(ctx, "zone-1", 2)
	if err != nil {
		t.Fatalf("ListByZone limited: %v", err)
	}
	if len(limited) != 2 {
		t.Fatalf("limited len=%d want 2", len(limited))
	}
}

// TestAlarmIncidentStoreMarkSilencedFirstCallWins verifies that MarkSilenced
// sets the flag, timestamp, and actor, and that a second call with a
// different timestamp/actor does not overwrite the first — the CASE WHEN
// guard in the SQL protects the original silence attribution.
func TestAlarmIncidentStoreMarkSilencedFirstCallWins(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	id, err := s.Create(ctx, baseAlarmIncident("zone-1", 1000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := s.MarkSilenced(ctx, id, 1500, "operator-a"); err != nil {
		t.Fatalf("MarkSilenced 1: %v", err)
	}
	if err := s.MarkSilenced(ctx, id, 9999, "operator-b"); err != nil {
		t.Fatalf("MarkSilenced 2: %v", err)
	}

	got, ok, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get: want ok=true")
	}
	if !got.Silenced {
		t.Error("Silenced=false want true")
	}
	if got.SilencedAtMS != 1500 {
		t.Errorf("SilencedAtMS=%d want 1500 (first call wins)", got.SilencedAtMS)
	}
	if got.SilencedBy != "operator-a" {
		t.Errorf("SilencedBy=%q want operator-a (first call wins)", got.SilencedBy)
	}
}

// TestAlarmIncidentStoreAddAcousticMSAccumulates verifies that repeated
// AddAcousticMS calls sum into the cumulative ledger.
func TestAlarmIncidentStoreAddAcousticMSAccumulates(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	id, err := s.Create(ctx, baseAlarmIncident("zone-1", 1000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	for _, delta := range []int64{500, 1500, 2000} {
		if err := s.AddAcousticMS(ctx, id, delta); err != nil {
			t.Fatalf("AddAcousticMS(%d): %v", delta, err)
		}
	}

	got, ok, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get: want ok=true")
	}
	if got.AcousticMS != 4000 {
		t.Errorf("AcousticMS=%d want 4000", got.AcousticMS)
	}
}

// TestAlarmIncidentStoreIncrementRetriggerCycles verifies the counter
// increments by one per call.
func TestAlarmIncidentStoreIncrementRetriggerCycles(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	id, err := s.Create(ctx, baseAlarmIncident("zone-1", 1000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	for range 3 {
		if err := s.IncrementRetriggerCycles(ctx, id); err != nil {
			t.Fatalf("IncrementRetriggerCycles: %v", err)
		}
	}

	got, ok, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get: want ok=true")
	}
	if got.RetriggerCycles != 3 {
		t.Errorf("RetriggerCycles=%d want 3", got.RetriggerCycles)
	}
}

// TestAlarmIncidentStoreIncrementRestoreRefires verifies the counter
// increments by one per call.
func TestAlarmIncidentStoreIncrementRestoreRefires(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	id, err := s.Create(ctx, baseAlarmIncident("zone-1", 1000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	for range 2 {
		if err := s.IncrementRestoreRefires(ctx, id); err != nil {
			t.Fatalf("IncrementRestoreRefires: %v", err)
		}
	}

	got, ok, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get: want ok=true")
	}
	if got.RestoreRefires != 2 {
		t.Errorf("RestoreRefires=%d want 2", got.RestoreRefires)
	}
}

// TestAlarmIncidentStoreSetTriggerDeadline verifies the deadline is
// overwritten by each call (a new re-trigger cycle extends it).
func TestAlarmIncidentStoreSetTriggerDeadline(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	id, err := s.Create(ctx, baseAlarmIncident("zone-1", 1000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := s.SetTriggerDeadline(ctx, id, 5000); err != nil {
		t.Fatalf("SetTriggerDeadline: %v", err)
	}
	got, ok, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get: want ok=true")
	}
	if got.TriggerDeadlineMS != 5000 {
		t.Errorf("TriggerDeadlineMS=%d want 5000", got.TriggerDeadlineMS)
	}

	if err := s.SetTriggerDeadline(ctx, id, 8000); err != nil {
		t.Fatalf("SetTriggerDeadline 2: %v", err)
	}
	got, _, err = s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get 2: %v", err)
	}
	if got.TriggerDeadlineMS != 8000 {
		t.Errorf("TriggerDeadlineMS=%d want 8000 (must be overwritten)", got.TriggerDeadlineMS)
	}
}

// TestAlarmIncidentStoreCloseFirstCallWins verifies Close sets
// closed_at_ms/close_reason, and that a second Close call with a different
// reason is a no-op — the first close wins.
func TestAlarmIncidentStoreCloseFirstCallWins(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	id, err := s.Create(ctx, baseAlarmIncident("zone-1", 1000))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := s.Close(ctx, id, 5000, "restored"); err != nil {
		t.Fatalf("Close 1: %v", err)
	}
	if err := s.Close(ctx, id, 9999, "manual"); err != nil {
		t.Fatalf("Close 2: %v", err)
	}

	got, ok, err := s.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get: want ok=true")
	}
	if got.ClosedAtMS != 5000 {
		t.Errorf("ClosedAtMS=%d want 5000 (first close wins)", got.ClosedAtMS)
	}
	if got.CloseReason != "restored" {
		t.Errorf("CloseReason=%q want restored (first close wins)", got.CloseReason)
	}
}

// TestAlarmIncidentStorePurgeClosedBefore verifies PurgeClosedBefore
// deletes only closed incidents whose closed_at_ms is before cutoffMS,
// never touching open incidents, and returns the deleted count.
func TestAlarmIncidentStorePurgeClosedBefore(t *testing.T) {
	s := freshAlarmIncidentStore(t)
	ctx := context.Background()

	closedOld, err := s.Create(ctx, baseAlarmIncident("zone-1", 1000))
	if err != nil {
		t.Fatalf("Create closedOld: %v", err)
	}
	if err := s.Close(ctx, closedOld, 1500, "restored"); err != nil {
		t.Fatalf("Close closedOld: %v", err)
	}

	closedRecent, err := s.Create(ctx, baseAlarmIncident("zone-1", 2000))
	if err != nil {
		t.Fatalf("Create closedRecent: %v", err)
	}
	if err := s.Close(ctx, closedRecent, 5000, "restored"); err != nil {
		t.Fatalf("Close closedRecent: %v", err)
	}

	stillOpen, err := s.Create(ctx, baseAlarmIncident("zone-2", 3000))
	if err != nil {
		t.Fatalf("Create stillOpen: %v", err)
	}

	n, err := s.PurgeClosedBefore(ctx, 3000)
	if err != nil {
		t.Fatalf("PurgeClosedBefore: %v", err)
	}
	if n != 1 {
		t.Errorf("PurgeClosedBefore returned %d want 1", n)
	}

	_, ok, err := s.Get(ctx, closedOld)
	if err != nil {
		t.Fatalf("Get closedOld: %v", err)
	}
	if ok {
		t.Error("closedOld must be purged")
	}

	_, ok, err = s.Get(ctx, closedRecent)
	if err != nil {
		t.Fatalf("Get closedRecent: %v", err)
	}
	if !ok {
		t.Error("closedRecent must survive (closed_at_ms=5000 >= cutoff=3000)")
	}

	_, ok, err = s.Get(ctx, stillOpen)
	if err != nil {
		t.Fatalf("Get stillOpen: %v", err)
	}
	if !ok {
		t.Error("stillOpen must never be purged regardless of cutoff")
	}
}
