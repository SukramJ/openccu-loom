// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// UnreadableZone is a stored zone whose configuration cannot be read.
type UnreadableZone struct {
	Name string
	// Running is the configuration the engine goes on with, nil when it
	// never had one: the zone is left out then, and protects nothing.
	Running *ZoneConfig
}

// UnreadableZones returns the zones with an unreadable configuration by ID.
func (e *Engine) UnreadableZones() map[string]UnreadableZone {
	e.mu.Lock()
	defer e.mu.Unlock()
	return maps.Clone(e.unreadableZones)
}

// noteUnreadableZone adds a zone to the unreadable ones of a load, and logs
// and journals it once until it is repaired. The caller holds the lock.
//
// A zone the engine already runs keeps its configuration: dropping it would
// disarm the house, and end an alarm, over a damaged row. A start has nothing
// to go on with, so the zone is left out and its persisted state waits for
// the repair.
func (e *Engine) noteUnreadableZone(ctx context.Context, into map[string]UnreadableZone, row *sqlitestore.AlarmZoneRow, cause error) {
	entry := UnreadableZone{Name: row.Name}
	consequence := "alarm zone config unparseable — the zone does not protect until it is repaired"
	if a, ok := e.zones[row.ID]; ok {
		cfg := a.cfg
		entry.Running = &cfg
		consequence = "alarm zone config unparseable — the zone goes on with its previous config, but will not protect after a restart"
	}
	into[row.ID] = entry
	if _, known := e.unreadableZones[row.ID]; known {
		return
	}
	e.log.Error(consequence, "zone", row.ID, "name", row.Name, "error", cause)
	if _, err := e.journal.Append(ctx, JournalEntry{
		ZoneID: row.ID, Class: hmenum.AlarmJournalClassFault,
		Event: "zone_config_unparseable", Details: map[string]any{"error": cause.Error()},
	}); err != nil {
		e.log.Error("alarm journal append failed", "error", err)
	}
}

// leftOut tells whether a zone is stored but not run, because its
// configuration cannot be read. The caller holds the lock.
func (e *Engine) leftOut(zoneID string) bool {
	_, running := e.zones[zoneID]
	_, unreadable := e.unreadableZones[zoneID]
	return unreadable && !running
}

// StoredAlarm tells what the store holds of a zone the engine had to leave
// out: whether a siren found sounding there belongs to an alarm, and to which
// incident, 0 when none is open. It does in a zone that was not disarmed or
// has an open incident, unless that one was silenced. State nobody can read
// counts as an alarm.
func (e *Engine) StoredAlarm(ctx context.Context, zoneID string) (alarming bool, incidentID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	open, err := e.incidents.ListOpenByZone(ctx, zoneID)
	if err != nil {
		e.log.Error("alarm incidents of an unreadable zone not loaded", "zone", zoneID, "error", err)
	}
	silenced := false
	for i := range open {
		switch {
		case open[i].Hidden:
		case open[i].Silenced:
			silenced = true
		default:
			return true, open[i].ID
		}
	}
	if silenced {
		return false, 0
	}
	row, ok, err := e.stateStore.Get(ctx, zoneID)
	if err != nil {
		e.log.Error("alarm state of an unreadable zone not loaded", "zone", zoneID, "error", err)
		return true, 0
	}
	return ok && row.State != hmenum.AlarmZoneStateDisarmed && row.State != "", 0
}

// silenceLeftOut silences a zone the engine had to leave out: its siren can
// still sound from before the restart. No code is asked for, because the
// configuration that could require one cannot be read. The stored incidents
// are marked, so that a repair does not fire them again. The caller holds
// the lock.
func (e *Engine) silenceLeftOut(ctx context.Context, zoneID, by, source string) {
	entry := JournalEntry{
		ZoneID: zoneID, Class: hmenum.AlarmJournalClassSilence, Event: "silence_requested",
		Actor: by, Source: source, Coalesce: true,
	}
	if by == "" {
		by = source
	}
	open, err := e.incidents.ListOpenByZone(ctx, zoneID)
	if err != nil {
		e.log.Error("alarm incidents of an unreadable zone not loaded", "zone", zoneID, "error", err)
	}
	for i := range open {
		if open[i].Hidden || open[i].Silenced {
			continue
		}
		if err := e.incidents.MarkSilenced(ctx, open[i].ID, unixMS(time.Now()), by); err != nil {
			e.log.Error("alarm silence not persisted", "zone", zoneID, "incident", open[i].ID, "error", err)
		}
	}
	// The output manager reports a failed stop itself.
	if err := e.outputs.StopAll(ctx, zoneID, 0); err != nil {
		e.log.Error("alarm outputs of an unreadable zone not stopped", "zone", zoneID, "error", err)
	}
	if _, err := e.journal.Append(ctx, entry); err != nil {
		e.log.Error("alarm journal append failed", "error", err)
	}
}

// probeLeftOut looks at a code that came with a disarm or silence of a zone
// the engine had to leave out, for one reason: duress. The code decides
// nothing there, so the look-up is the one of a disarm in a disarmed zone: a
// wrong code costs nothing, and the answer to the caller stays the same.
//
// repaired tells that the zone came back while the code was looked at. Then
// nothing was reported, and the verb has to start over with it. The caller
// must not hold the lock; see [Engine.resolveCode].
func (e *Engine) probeLeftOut(ctx context.Context, zoneID, verb, by, source, code string) (repaired bool) {
	e.mu.Lock()
	leftOut := e.leftOut(zoneID)
	e.mu.Unlock()
	if !leftOut {
		return false
	}
	identity, duress := e.probeDuress(ctx, zoneID, verb, code, source)
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, repaired = e.zones[zoneID]; repaired || !duress {
		return repaired
	}
	if by == "" {
		by = identity
	}
	e.duressLeftOut(ctx, zoneID, verb, by, source)
	return false
}

// duressLeftOut is fireDuress for a zone the engine had to leave out. Nothing
// but the hidden report names the owner of the code: an ordinary code is not
// looked up there, so a name in a shown entry would give the duress away. The
// caller holds the lock.
func (e *Engine) duressLeftOut(ctx context.Context, zoneID, verb, by, source string) {
	ev := hmevent.AlarmDuressEvent{
		ZoneID: zoneID, ZoneName: e.unreadableZones[zoneID].Name,
		Verb: verb, By: by, Source: source,
	}
	open, err := e.incidents.ListOpenByZone(ctx, zoneID)
	if err != nil {
		e.log.Error("alarm incidents of an unreadable zone not loaded", "zone", zoneID, "error", err)
	}
	for i := range open {
		if !open[i].Hidden {
			ev.IncidentID = open[i].ID
			break
		}
	}
	e.reportDuress(ctx, ev)
}

// loadLeftOut adds the persisted state of a zone to resumed when the engine
// had to leave the zone out. The caller holds the lock.
func (e *Engine) loadLeftOut(ctx context.Context, zoneID string, resumed map[string]sqlitestore.AlarmStateRow) error {
	if !e.leftOut(zoneID) {
		return nil
	}
	state, ok, err := e.stateStore.Get(ctx, zoneID)
	if err != nil {
		return fmt.Errorf("engine: reload state of %q: %w", zoneID, err)
	}
	if ok {
		resumed[zoneID] = state
	}
	return nil
}

// dropRemovedLeftOut drops the zones that were left out and are no longer
// stored. The caller holds the lock.
func (e *Engine) dropRemovedLeftOut(ctx context.Context, stored []sqlitestore.AlarmZoneRow) {
	for id := range e.unreadableZones {
		if e.leftOut(id) && !slices.ContainsFunc(stored, func(row sqlitestore.AlarmZoneRow) bool { return row.ID == id }) {
			e.dropLeftOut(ctx, id)
		}
	}
}

// dropLeftOut removes what the store holds of a zone that was deleted while
// the engine had to leave it out. The caller holds the lock.
func (e *Engine) dropLeftOut(ctx context.Context, zoneID string) {
	open, err := e.incidents.ListOpenByZone(ctx, zoneID)
	if err != nil {
		e.log.Error("alarm incidents of a removed zone not loaded", "zone", zoneID, "error", err)
	}
	for i := range open {
		if err := e.incidents.Close(ctx, open[i].ID, unixMS(time.Now()), closeReasonLost); err != nil {
			e.log.Error("alarm incident of a removed zone not closed", "zone", zoneID, "error", err)
		}
	}
	if err := e.stateStore.Delete(ctx, zoneID); err != nil {
		e.log.Error("alarm state delete failed", "zone", zoneID, "error", err)
	}
}
