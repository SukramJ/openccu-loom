// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package engine

import (
	"context"
	"encoding/json"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// sideSlot holds an always-on (hazard/panic) incident. It runs beside
// the arm-state machine instead of inside it: opening and ending it
// touches neither the machine state nor its countdown, so a zone keeps
// protecting against an intrusion while its smoke alarm sounds.
type sideSlot struct {
	track

	// timerKind names the slot's timer in the persisted state row.
	timerKind string
	// The slot's own trigger window. seq guards against stale fires.
	timerDeadline time.Time
	timerCancel   func()
	timerSeq      uint64
}

// cancelTimer stops the slot's trigger window.
func (s *sideSlot) cancelTimer() {
	if s.timerCancel != nil {
		s.timerCancel()
		s.timerCancel = nil
	}
	s.timerSeq++
}

// zoneView is what a surface shows of a zone.
type zoneView struct {
	state hmenum.AlarmZoneState
	mode  hmenum.AlarmMode
}

// view returns the displayed position of the zone. An always-on incident
// shows as triggered whatever the machine state is; the mode is always
// the machine's.
func (a *zone) view() zoneView {
	if a.visible.incident != nil {
		return zoneView{state: hmenum.AlarmZoneStateTriggered, mode: a.mode}
	}
	return zoneView{state: a.state, mode: a.mode}
}

// shownTracks returns the open incidents a surface shows, the intrusion
// first.
func (a *zone) shownTracks() []*track {
	var out []*track
	if a.incident != nil {
		out = append(out, &a.track)
	}
	if a.visible.incident != nil {
		out = append(out, &a.visible.track)
	}
	return out
}

// shownIncidentID returns the id of the incident a surface names, 0 when
// none is open.
func (a *zone) shownIncidentID() int64 {
	if shown := a.shownTracks(); len(shown) > 0 {
		return shown[0].incident.ID
	}
	return 0
}

// trackOf returns the incident an activation of s belongs to, whether or
// not it is open.
func (a *zone) trackOf(s *sensorState) *track {
	if s.cfg.AlwaysOn {
		return &a.visible.track
	}
	return &a.track
}

// classPolicy returns the output policy of an always-on class.
func (a *zone) classPolicy(causeKind string) OutputPolicy {
	if causeKind == causeKindPanic {
		return a.cfg.PanicOutputs
	}
	return a.cfg.HazardOutputs
}

// decodeCause parses a persisted cause document; corrupt content
// degrades to an empty cause.
func decodeCause(raw string) incidentCause {
	var c incidentCause
	_ = json.Unmarshal([]byte(raw), &c)
	return c
}

// alwaysOn reports whether the cause opens a side incident.
func (c incidentCause) alwaysOn() bool {
	return c.Kind == causeKindHazard || c.Kind == causeKindPanic
}

// PanicTrigger fires a panic incident on zoneID independent of its arm
// state (notes/concepts/alarm-concept.md §7). silent suppresses acoustic outputs
// (silent panic / duress panic). by/source attribute the trigger. It is
// the verb behind keypad/remote panic keys and the MQTT TRIGGER payload.
func (e *Engine) PanicTrigger(ctx context.Context, zoneID string, silent bool, by, source string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.started {
		return ErrInvalidState
	}
	a, ok := e.zones[zoneID]
	if !ok {
		return ErrUnknownZone
	}
	policy := a.cfg.PanicOutputs
	if silent {
		policy.Silent = true
	}
	e.alwaysOnFire(ctx, a, policy, incidentCause{Kind: causeKindPanic, SensorName: by}, by, source)
	e.refreshReadiness(a)
	return nil
}

// alwaysOnFromSensor routes an always-on hazard/panic sensor activation
// to the class output policy. The caller holds the lock.
func (e *Engine) alwaysOnFromSensor(ctx context.Context, a *zone, s *sensorState) {
	causeKind := causeKindHazard
	if s.row.SensorType == hmenum.AlarmSensorTypePanic {
		causeKind = causeKindPanic
	}
	policy := a.classPolicy(causeKind)
	if causeKind == causeKindPanic && s.cfg.PanicSilent {
		policy.Silent = true
	}
	e.alwaysOnFire(ctx, a, policy, causeFromSensor(causeKind, s.row), s.row.Name, "engine")
}

// alwaysOnFire opens the zone's side incident, or layers the activation
// onto the one that is open. The caller holds the lock.
func (e *Engine) alwaysOnFire(ctx context.Context, a *zone, policy OutputPolicy, cause incidentCause, by, source string) {
	s := &a.visible
	if s.incident != nil {
		e.layerSide(ctx, a, s, policy, cause, by, source)
		return
	}

	now := time.Now()
	from := a.view()
	dur := a.cfg.Modes[a.mode].triggerDuration()
	e.openIncident(ctx, a, &s.track, cause, now, dur)
	e.scheduleSideTimer(a, s, dur)
	e.persist(ctx, a)
	e.recordSource(ctx, a, &s.track, cause)
	e.fireCycle(ctx, a, &s.track, FireOptions{Policy: policy})
	e.journalEntry(ctx, a, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "triggered",
		Actor: by, Source: source, IncidentID: s.incident.ID,
		Details: map[string]any{"cause": cause.Kind, "sensor_id": cause.SensorID, "mode": string(a.mode)},
	})
	e.sink.Publish(hmevent.AlarmTriggeredEvent{
		Base:   hmevent.NewBaseAt(now),
		ZoneID: a.id, ZoneName: a.name,
		IncidentID: s.incident.ID,
		SensorID:   cause.SensorID, SensorName: cause.SensorName,
		Cause: cause.Kind, Mode: a.mode,
		Sources: s.sourcesCopy(),
	})
	e.publishState(a, from, by, source)
}

// layerSide adds a further activation to an open side incident: the
// class outputs fire once more unless the incident is silenced, and the
// source is recorded. The trigger window is not extended. The caller
// holds the lock.
func (e *Engine) layerSide(ctx context.Context, a *zone, s *sideSlot, policy OutputPolicy, cause incidentCause, by, source string) {
	if !s.incident.Silenced {
		e.fireCycle(ctx, a, &s.track, FireOptions{Policy: policy})
	}
	e.journalEntry(ctx, a, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "always_on_activation",
		Actor: by, Source: source, IncidentID: s.incident.ID,
		Details: map[string]any{"cause": cause.Kind, "sensor_id": cause.SensorID},
	})
	if e.recordSource(ctx, a, &s.track, cause) {
		e.publishSourcesChanged(a, &s.track, decodeCause(s.incident.CauseJSON).Kind)
	}
}

// scheduleSideTimer replaces the slot's trigger window. The caller holds
// the lock. The callback runs on the engine lifetime context.
//
//nolint:contextcheck // timer fires deliberately detach from the scheduling caller's ctx (see lifeCtx)
func (e *Engine) scheduleSideTimer(a *zone, s *sideSlot, d time.Duration) {
	s.cancelTimer()
	seq := s.timerSeq
	s.timerDeadline = time.Now().Add(d)
	s.timerCancel = e.sched.Schedule(d, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.started || s.timerSeq != seq || s.incident == nil {
			return
		}
		s.timerCancel = nil
		e.stopIncidentOutputs(e.lifeCtx, a, s.incident.ID)
		e.endSide(e.lifeCtx, a, s, "engine")
	})
}

// endSide ends a side incident whose trigger window is over and returns
// the display to the machine state, which went on underneath. Stopping
// the outputs is the caller's part. The caller holds the lock.
func (e *Engine) endSide(ctx context.Context, a *zone, s *sideSlot, actor string) {
	from := a.view()
	incID := s.incident.ID
	e.closeSide(ctx, a, s, closeReasonPostTrigger)
	e.journalEntry(ctx, a, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "always_on_elapsed", IncidentID: incID,
	})
	e.persist(ctx, a)
	e.publishState(a, from, actor, "engine")
}

// closeSide closes the incident of a slot, if one is open, and empties
// the slot. The caller holds the lock.
func (e *Engine) closeSide(ctx context.Context, a *zone, s *sideSlot, reason string) {
	s.cancelTimer()
	e.closeIncident(ctx, a, &s.track, reason)
}

// stopIncidentOutputs stops what one incident turned on. The caller
// holds the lock.
func (e *Engine) stopIncidentOutputs(ctx context.Context, a *zone, incidentID int64) {
	if incidentID == 0 && a.incident != nil && a.visible.incident != nil &&
		a.incident.ID == a.visible.incident.ID {
		// Neither incident could be persisted, so the driver layer cannot
		// tell them apart and would cut off the one that goes on. Its
		// outputs end with that one or with their own bound.
		return
	}
	if err := e.outputs.StopIncident(ctx, a.id, incidentID); err != nil {
		e.journalFault(ctx, a, "output_stop_failed", err, incidentID)
	}
}
