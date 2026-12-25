// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// recordSource adds one contributing data point to the running
// incident t: to its in-memory list and to the durable ledger.
//
// It reports whether the source was new. A repeat activation of the
// same data point within one incident returns false, so callers do not
// re-publish an unchanged list — a flapping contact must not turn into
// an event storm.
//
// The write is synchronous, matching the journal and the incident
// itself. That ordering is deliberate rather than incidental: trigger
// already persists the incident before firing outputs so a crash can
// only over-count, and the ledger row belongs to that same
// safety-first phase. Making this one write asynchronous would not
// remove the disk from the trigger path — the journal and the incident
// are still on it — it would only make the audit trail lossier than
// the counters it explains.
//
// The caller holds the lock.
func (e *Engine) recordSource(ctx context.Context, a *zone, t *track, cause incidentCause) bool {
	ref := cause.sourceRef(unixMS(time.Now()))
	if ref.Empty() {
		// Causes without a data point (central loss, an adopted siren)
		// carry no source identity; the incident's cause document
		// already records them.
		return false
	}
	if t.sourceSeen == nil {
		t.sourceSeen = map[string]bool{}
	}
	if t.sourceSeen[ref.Ref] {
		return false
	}
	t.sourceSeen[ref.Ref] = true
	t.sources = append(t.sources, ref)

	incidentID := t.incidentID()
	if e.ledger == nil || incidentID == 0 {
		// An unpersisted incident (a failed Create) still accumulates
		// in memory so the live event stays complete; only the durable
		// half is lost, and that failure is already journaled.
		return true
	}
	row := sqlitestore.AlarmIncidentSource{
		IncidentID:     incidentID,
		ZoneID:         a.id,
		Ref:            ref.Ref,
		CentralName:    ref.Central,
		InterfaceID:    ref.InterfaceID,
		ChannelAddress: ref.ChannelAddress,
		DeviceAddress:  ref.DeviceAddress,
		Parameter:      ref.Parameter,
		SensorID:       ref.SensorID,
		Name:           ref.Name,
		SensorType:     string(ref.SensorType),
		Class:          string(ref.Class),
		Cause:          cause.Kind,
		AtMS:           ref.AtMS,
	}
	if err := e.ledger.Append(ctx, row); err != nil {
		e.log.Log(ctx, t.failureLevel(), "alarm incident source append failed",
			"zone", a.id, "incident", incidentID, "ref", ref.Ref, "error", err)
	}
	return true
}

// recordKey adds a panic key to the open incident t and reports whether it
// is new there. As with a source, a repeat of the same key is the same
// call for help. The caller holds the lock.
func (e *Engine) recordKey(ctx context.Context, a *zone, t *track, cause incidentCause) bool {
	if cause.Kind != causeKindPanic || cause.SensorID != "" {
		return false
	}
	doc := decodeCause(t.incident.CauseJSON)
	if slices.ContainsFunc(doc.panicKeys(), func(k panicKey) bool { return k.Name == cause.SensorName }) {
		return false
	}
	doc.Keys = append(doc.Keys, panicKey{Name: cause.SensorName, Silent: cause.Silent})
	raw, err := json.Marshal(doc)
	if err != nil {
		// invariant: incidentCause always marshals.
		return true
	}
	t.incident.CauseJSON = string(raw)
	if t.incident.ID == 0 {
		return true
	}
	if err := e.incidents.UpdateCause(ctx, t.incident.ID, t.incident.CauseJSON); err != nil {
		e.log.Log(ctx, t.failureLevel(), "alarm incident panic key append failed",
			"zone", a.id, "incident", t.incident.ID, "error", err)
	}
	return true
}

// failureLevel is the log level of a failure about t. A hidden incident
// must not be found in the log of an installation that runs at its
// ordinary level.
func (t *track) failureLevel() slog.Level {
	if t.covert {
		return slog.LevelDebug
	}
	return slog.LevelError
}

// sourceContributed reports whether the sensor is already recorded as a
// source of the open incident.
func (t *track) sourceContributed(s *sensorState) bool {
	return t.incident != nil && t.sourceSeen[causeFromSensor("", s.row).sourceRef(0).Ref]
}

// restoreSources rehydrates the in-memory source accumulator of a
// restored incident from the durable ledger.
//
// Without it a daemon that restarts mid-incident resumes with an empty
// list: the restore re-fire ships no sources at all, and the next
// detector to fire becomes sources[0] — the headline sensor of every
// later trigger event, so MQTT and the SPA name a sensor that did not
// open the incident. The ledger is the same list, keyed by ref, so the
// dedupe set is rebuilt from it too.
//
// A read failure degrades to the empty accumulator (the pre-existing
// behaviour) rather than failing the restore: an unreadable audit row
// must never keep a triggered zone from coming back up.
//
// It returns the cause kind and the sensor of every source.
//
// The caller holds the lock.
func (e *Engine) restoreSources(ctx context.Context, a *zone, t *track) (causes []incidentCause) {
	t.resetSources()
	if e.ledger == nil || t.incidentID() == 0 {
		return nil
	}
	rows, err := e.ledger.ListByIncident(ctx, t.incident.ID)
	if err != nil {
		e.log.Log(ctx, t.failureLevel(), "alarm incident source restore failed",
			"zone", a.id, "incident", t.incident.ID, "error", err)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	t.sourceSeen = make(map[string]bool, len(rows))
	t.sources = make([]hmevent.SecuritySourceRef, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		if t.sourceSeen[row.Ref] {
			continue
		}
		t.sourceSeen[row.Ref] = true
		causes = append(causes, incidentCause{Kind: row.Cause, SensorID: row.SensorID})
		t.sources = append(t.sources, hmevent.SecuritySourceRef{
			Ref:            row.Ref,
			Central:        row.CentralName,
			InterfaceID:    row.InterfaceID,
			ChannelAddress: row.ChannelAddress,
			DeviceAddress:  row.DeviceAddress,
			Parameter:      row.Parameter,
			SensorID:       row.SensorID,
			Name:           row.Name,
			SensorType:     hmenum.AlarmSensorType(row.SensorType),
			Class:          hmenum.SecurityClass(row.Class),
			AtMS:           row.AtMS,
		})
	}
	return causes
}

// fireCycle hands one output cycle of the open incident t to the driver
// layer. It stamps the zone snapshot every cycle carries — the display
// name and the sources accumulated so far — and journals a driver failure.
//
// Every fire goes through here so the snapshot cannot be forgotten at
// one call site: the driver's notification sink runs under the engine
// lock and has no other way to learn either value ([FireOptions]).
//
// The caller holds the lock.
func (e *Engine) fireCycle(ctx context.Context, a *zone, t *track, opts FireOptions) {
	opts.ZoneName = a.name
	opts.Sources = t.sourcesCopy()
	if err := e.outputs.FireCycle(ctx, a.id, *t.incident, opts); err != nil {
		e.trackFault(ctx, a, t, "output_fire_failed", err)
	}
}

// publishSourcesChanged re-publishes the trigger event for a zone
// whose list of sources or panic keys grew while it was already triggered. The state
// machine deliberately does not re-trigger in that case, so this is
// the only signal a consumer gets that a second detector fired.
//
// The headline sensor stays the one that opened the incident; the
// growth is in Sources and PanicKeys. The caller holds the lock.
func (e *Engine) publishSourcesChanged(a *zone, t *track, causeKind string) {
	ev := triggerEvent(a, t, causeKind, time.Now())
	if len(ev.Sources) > 0 || len(ev.PanicKeys) > 0 {
		e.sink.Publish(ev)
	}
}

// OpenIncidents hands every open incident to take, each as the trigger
// event that describes it as a whole; Covert marks a hidden one. It is for a
// listener that starts while alarms are running, which is every listener
// after a restart. Nothing reaches the event sink until it returns, so what
// take is given is older than every event that follows.
//
// resumed tells an incident the engine found open when it started from one
// that began since. Starting can open one: an entry delay that ran out while
// the daemon was down, or a door found open. Its trigger event was sent
// before the listener was there, so take is the first to hear of it.
func (e *Engine) OpenIncidents(take func(ev hmevent.AlarmTriggeredEvent, resumed bool)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range e.sortedZoneIDs() {
		a := e.zones[id]
		for _, t := range a.openTracks() {
			id := t.incidentID()
			take(
				triggerEvent(a, t, decodeCause(t.incident.CauseJSON).Kind, time.UnixMilli(t.incident.StartedAtMS)),
				id != 0 && id == t.resumedIncidentID,
			)
		}
	}
}

// triggerEvent describes the open incident t with everything that has
// contributed to it so far. The caller holds the lock.
func triggerEvent(a *zone, t *track, causeKind string, at time.Time) hmevent.AlarmTriggeredEvent {
	cause := decodeCause(t.incident.CauseJSON)
	sources := t.sourcesCopy()
	first := hmevent.SecuritySourceRef{SensorID: cause.SensorID, Name: cause.SensorName}
	if len(sources) > 0 {
		first = sources[0]
	}
	return hmevent.AlarmTriggeredEvent{
		Base:       hmevent.NewBaseAt(at),
		ZoneID:     a.id,
		ZoneName:   a.name,
		IncidentID: t.incidentID(),
		SensorID:   first.SensorID,
		SensorName: first.Name,
		Cause:      causeKind,
		Mode:       a.mode,
		Sources:    sources,
		PanicKeys:  cause.panicKeyNames(),
		Covert:     t.covert,
	}
}

// IncidentSources returns the accumulated sources of a zone's running
// incident, oldest first. It returns nil for an unknown zone or one
// without a running incident.
//
// It is an inspection accessor, not the path any live surface takes,
// and deliberately so. The notification fan-out cannot call it: its
// sink runs with the engine lock already held, so every cycle carries
// its own snapshot instead ([FireOptions.Sources]). REST answers from
// the durable ledger, which also covers incidents that have closed.
func (e *Engine) IncidentSources(zoneID string) []hmevent.SecuritySourceRef {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.zones[zoneID]
	if !ok {
		return nil
	}
	if shown := a.shownTracks(); len(shown) > 0 {
		return shown[0].sourcesCopy()
	}
	return nil
}
