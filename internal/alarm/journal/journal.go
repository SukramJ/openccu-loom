// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package journal is the domain facade over the alarm-journal store:
// it stamps and serializes engine journal entries, persists them, and
// publishes the journal-appended event. The journal is append-only
// from the engine's perspective; deletion happens only through the
// privileged retention path.
package journal

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// Store is the persistence surface the facade needs. Satisfied by
// *sqlitestore.AlarmJournalStore.
type Store interface {
	Append(ctx context.Context, e sqlitestore.AlarmJournalEntry) (int64, error)
	PurgeBefore(ctx context.Context, cutoffMS int64) (int64, error)
}

// coalesceWindow is how long equal entries marked Coalesce are counted
// instead of stored. Retention goes by age alone, so without it whoever can
// send commands decides how large the journal gets.
const coalesceWindow = 15 * time.Minute

// Detail keys with a meaning to the coalescing.
const (
	// detailRepeated tells how many equal entries an entry stands for on top
	// of the stored ones.
	detailRepeated = "repeated"
	// detailRemaining counts down and makes no two entries different.
	detailRemaining = "remaining_s"
)

// Journal persists alarm-journal entries and publishes their events.
// It implements the engine's Journal port.
type Journal struct {
	store   Store
	publish func(hmevent.Event)
	log     *slog.Logger

	mu   sync.Mutex
	runs map[string]*run
}

// run is a series of equal entries of which only the first is stored.
type run struct {
	entry    engine.JournalEntry
	id       int64
	until    time.Time
	repeated int
	last     time.Time
}

// New constructs the facade. publish may be nil (no event fan-out).
func New(store Store, publish func(hmevent.Event), logger *slog.Logger) *Journal {
	if logger == nil {
		logger = slog.Default()
	}
	return &Journal{store: store, publish: publish, log: logger, runs: map[string]*run{}}
}

// Append implements engine.Journal: it stamps the entry, serializes
// the details, persists, and publishes. Hidden entries (duress
// privacy) are persisted but never published to the event fan-out.
//
// Of equal entries marked Coalesce only the first within [coalesceWindow] is
// stored, and its id is returned for the others. The next entry after that
// says how many were left out. When none follows, the next entry of another
// kind or the next [Journal.Purge] stores one for them; a count that neither
// has stored yet is lost when the process ends.
func (j *Journal) Append(ctx context.Context, e engine.JournalEntry) (int64, error) {
	now := time.Now()
	key := ""
	if e.Coalesce && !e.Hidden {
		key = runKey(e)
	}
	id, repeated, over := j.count(key, now)
	j.storeRepeated(ctx, over)
	if id != 0 {
		return id, nil
	}
	if repeated > 0 {
		e.Details = withRepeated(e.Details, repeated)
	}
	id, err := j.append(ctx, e, now)
	if err != nil || key == "" {
		return id, err
	}
	j.mu.Lock()
	j.runs[key] = &run{entry: e, id: id, until: now.Add(coalesceWindow)}
	j.mu.Unlock()
	return id, nil
}

// runKey is equal for entries that say the same.
func runKey(e engine.JournalEntry) string {
	details := maps.Clone(e.Details)
	delete(details, detailRemaining)
	raw, err := json.Marshal([]any{e.ZoneID, e.Class, e.Event, e.Actor, e.Source, e.IncidentID, details})
	if err != nil {
		return "" // stored on its own
	}
	return string(raw)
}

// count adds an entry to the open run of key and returns the id of the stored
// entry it belongs to. Without an open run it returns 0 and how many entries
// the last one of key left out. over are the other runs that have ended with
// entries left out.
func (j *Journal) count(key string, now time.Time) (id int64, repeated int, over []*run) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for k, r := range j.runs {
		if now.Before(r.until) {
			continue
		}
		delete(j.runs, k)
		switch {
		case k == key:
			repeated = r.repeated
		case r.repeated > 0:
			over = append(over, r)
		}
	}
	if r := j.runs[key]; key != "" && r != nil {
		r.repeated++
		r.last = now
		return r.id, 0, over
	}
	return 0, repeated, over
}

// storeRepeated stores one entry for each run, at the time of its last one.
func (j *Journal) storeRepeated(ctx context.Context, over []*run) {
	for _, r := range over {
		e := r.entry
		e.Details = withRepeated(e.Details, r.repeated)
		delete(e.Details, detailRemaining)
		if _, err := j.append(ctx, e, r.last); err != nil {
			j.log.Error("alarm journal append failed", "event", e.Event, "repeated", r.repeated, "error", err)
		}
	}
}

func withRepeated(details map[string]any, n int) map[string]any {
	out := make(map[string]any, len(details)+1)
	maps.Copy(out, details)
	out[detailRepeated] = n
	return out
}

// append stores and publishes one entry with the time at.
func (j *Journal) append(ctx context.Context, e engine.JournalEntry, at time.Time) (int64, error) {
	details := "{}"
	if len(e.Details) > 0 {
		if b, err := json.Marshal(e.Details); err == nil {
			details = string(b)
		} else {
			j.log.Error("alarm journal details not serializable", "event", e.Event, "error", err)
		}
	}
	id, err := j.store.Append(ctx, sqlitestore.AlarmJournalEntry{
		TsMS:        at.UnixMilli(),
		ZoneID:      e.ZoneID,
		Class:       e.Class,
		Event:       e.Event,
		Actor:       e.Actor,
		Source:      e.Source,
		IncidentID:  e.IncidentID,
		Hidden:      e.Hidden,
		DetailsJSON: details,
	})
	if err != nil {
		return 0, err
	}
	if j.publish != nil && !e.Hidden {
		j.publish(hmevent.AlarmJournalAppendedEvent{
			Base:    hmevent.NewBaseAt(at),
			EntryID: id,
			ZoneID:  e.ZoneID,
			Class:   e.Class,
			Event:   e.Event,
			Actor:   e.Actor,

			IncidentID: e.IncidentID,
		})
	}
	return id, nil
}

// Purge deletes entries older than maxAge and returns the number of
// deleted rows. This is the privileged retention path.
func (j *Journal) Purge(ctx context.Context, maxAge time.Duration) (int64, error) {
	_, _, over := j.count("", time.Now())
	j.storeRepeated(ctx, over)
	cutoff := time.Now().Add(-maxAge).UnixMilli()
	return j.store.PurgeBefore(ctx, cutoff)
}
