// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package journal_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/alarm/journal"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// fakeStore is a minimal in-memory journal.Store for facade tests: it
// records every appended row and lets a test force an Append failure.
type fakeStore struct {
	entries     []sqlitestore.AlarmJournalEntry
	appendErr   error
	purgeCalled bool
	purgeCutoff int64
}

func (s *fakeStore) Append(_ context.Context, e sqlitestore.AlarmJournalEntry) (int64, error) {
	if s.appendErr != nil {
		return 0, s.appendErr
	}
	e.ID = int64(len(s.entries) + 1)
	s.entries = append(s.entries, e)
	return e.ID, nil
}

func (s *fakeStore) PurgeBefore(_ context.Context, cutoffMS int64) (int64, error) {
	s.purgeCalled = true
	s.purgeCutoff = cutoffMS
	return 0, nil
}

// journalTestStart is where each test's synctest bubble clock is moved to;
// a bubble starts at 2000-01-01 and stands still until something sleeps.
var journalTestStart = time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)

func TestAppend_StampsPersistsAndPublishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(journalTestStart))
		store := &fakeStore{}
		var published []hmevent.Event
		j := journal.New(store, func(e hmevent.Event) { published = append(published, e) }, nil)

		id, err := j.Append(context.Background(), engine.JournalEntry{
			ZoneID: "eg", Class: hmenum.AlarmJournalClassArm, Event: "armed", Actor: "tester",
			Details: map[string]any{"mode": "full"},
		})
		if err != nil {
			t.Fatalf("append: %v", err)
		}
		if len(store.entries) != 1 {
			t.Fatalf("stored entries = %d, want 1", len(store.entries))
		}
		got := store.entries[0]
		if got.TsMS != journalTestStart.UnixMilli() {
			t.Fatalf("TsMS = %d, want %d", got.TsMS, journalTestStart.UnixMilli())
		}
		var details map[string]string
		if err := json.Unmarshal([]byte(got.DetailsJSON), &details); err != nil {
			t.Fatalf("details json: %v", err)
		}
		if details["mode"] != "full" {
			t.Fatalf("details = %v, want mode=full", details)
		}

		if len(published) != 1 {
			t.Fatalf("published = %d events, want 1", len(published))
		}
		ev, ok := published[0].(hmevent.AlarmJournalAppendedEvent)
		if !ok {
			t.Fatalf("published event type = %T, want AlarmJournalAppendedEvent", published[0])
		}
		if ev.EntryID != id || ev.ZoneID != "eg" || ev.Event != "armed" {
			t.Fatalf("published event = %+v, want EntryID=%d ZoneID=eg Event=armed", ev, id)
		}
	})
}

func TestAppend_HiddenEntryPersistsButIsNotPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(journalTestStart))
		store := &fakeStore{}
		var published []hmevent.Event
		j := journal.New(store, func(e hmevent.Event) { published = append(published, e) }, nil)

		if _, err := j.Append(context.Background(), engine.JournalEntry{
			ZoneID: "eg", Class: hmenum.AlarmJournalClassTrigger, Event: "duress", Hidden: true,
		}); err != nil {
			t.Fatalf("append: %v", err)
		}
		if len(store.entries) != 1 {
			t.Fatalf("stored entries = %d, want 1", len(store.entries))
		}
		if !store.entries[0].Hidden {
			t.Fatal("stored entry not marked hidden")
		}
		if len(published) != 0 {
			t.Fatalf("published = %d events, want 0 for a hidden entry", len(published))
		}
	})
}

func TestAppend_StoreErrorPropagatesWithoutPublishing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(journalTestStart))
		store := &fakeStore{appendErr: errors.New("disk full")}
		var published []hmevent.Event
		j := journal.New(store, func(e hmevent.Event) { published = append(published, e) }, nil)

		if _, err := j.Append(context.Background(), engine.JournalEntry{ZoneID: "eg", Event: "armed"}); err == nil {
			t.Fatal("expected an error from a failing store")
		}
		if len(published) != 0 {
			t.Fatalf("published = %d events, want 0 on a store error", len(published))
		}
	})
}

func TestPurge_ComputesCutoffFromClockAndMaxAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(journalTestStart))
		store := &fakeStore{}
		j := journal.New(store, nil, nil)

		if _, err := j.Purge(context.Background(), 24*time.Hour); err != nil {
			t.Fatalf("purge: %v", err)
		}
		if !store.purgeCalled {
			t.Fatal("expected PurgeBefore to be called")
		}
		if want := journalTestStart.Add(-24 * time.Hour).UnixMilli(); store.purgeCutoff != want {
			t.Fatalf("cutoff = %d, want %d", store.purgeCutoff, want)
		}
	})
}

// TestRepeatedEntriesAreCounted pins that a run of equal entries is stored
// once per window with the number of the ones left out, that different entries
// are kept apart, and that entries without the mark are all stored.
func TestRepeatedEntriesAreCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		published := 0
		j := journal.New(store, func(hmevent.Event) { published++ }, nil)
		add := func(zone string, coalesce bool, details map[string]any) {
			t.Helper()
			if id, err := j.Append(t.Context(), engine.JournalEntry{
				ZoneID: zone, Event: "code_locked_out", Source: "mqtt", Coalesce: coalesce, Details: details,
			}); err != nil || id == 0 {
				t.Fatalf("append: id=%d err=%v", id, err)
			}
		}
		want := func(n int, last string) {
			t.Helper()
			if len(store.entries) != n || published != n {
				t.Fatalf("%d entries, %d events, want %d", len(store.entries), published, n)
			}
			if got := store.entries[n-1].DetailsJSON; got != last {
				t.Fatalf("details of the last entry = %s, want %s", got, last)
			}
		}
		for i := range 10_000 {
			add("eg", true, map[string]any{"remaining_s": i})
		}
		want(1, `{"remaining_s":0}`)
		add("og", true, nil)
		add("eg", true, map[string]any{"verb": "arm"})
		add("eg", false, nil)
		add("eg", false, nil)
		want(5, `{}`)

		lastRepeat := time.Now().UnixMilli()
		time.Sleep(time.Hour)
		add("eg", true, map[string]any{"remaining_s": 7})
		want(6, `{"remaining_s":7,"repeated":9999}`)
		add("eg", true, map[string]any{"remaining_s": 6})
		add("og", true, nil)
		lastRepeat += time.Hour.Milliseconds()
		want(7, `{}`)

		// Nothing equal follows: the next entry of any kind brings the count.
		time.Sleep(time.Hour)
		add("eg", false, nil)
		if got := store.entries[7]; got.DetailsJSON != `{"repeated":1}` || got.TsMS != lastRepeat {
			t.Fatalf("entry for the ones left out = %+v, want one at %d", got, lastRepeat)
		}
		want(9, `{}`)
	})
}
