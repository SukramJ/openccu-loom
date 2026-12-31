// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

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

// openTracks returns every open incident, the hidden one last.
func (a *zone) openTracks() []*track {
	out := a.shownTracks()
	if a.hidden.incident != nil {
		out = append(out, &a.hidden.track)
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
func (e *Engine) trackOf(a *zone, s *sensorState) *track {
	if s.cfg.AlwaysOn {
		return &e.slotFor(a, silentPanic(s.row.SensorType, s.cfg)).track
	}
	return &a.track
}

// slotFor returns the slot an always-on activation belongs to.
func (e *Engine) slotFor(a *zone, silent bool) *sideSlot {
	if silent && e.hideSilent {
		return &a.hidden
	}
	return &a.visible
}

// sideCycle returns the output cycle of an always-on activation.
func (a *zone) sideCycle(causeKind string, silent bool) FireOptions {
	policy := a.cfg.HazardOutputs
	if causeKind == causeKindPanic {
		policy = a.cfg.PanicOutputs
	}
	return FireOptions{Policy: policy, NotifyOnly: silent}
}

// decodeCause parses a persisted cause document; corrupt content
// degrades to an empty cause.
func decodeCause(raw string) incidentCause {
	var c incidentCause
	_ = json.Unmarshal([]byte(raw), &c)
	return c
}

// alwaysOn reports whether the cause opens a side incident.
func (c incidentCause) alwaysOn() bool { return AlwaysOnCause(c.Kind) }

// AlwaysOnCause reports whether the cause token of an alarm event belongs
// to a hazard or panic incident, which runs beside the arm-state machine,
// and not to an intrusion.
func AlwaysOnCause(kind string) bool {
	return kind == causeKindHazard || kind == causeKindPanic
}

// PanicTrigger fires a panic incident on zoneID independent of its arm
// state (notes/concepts/alarm-concept.md §7). silent makes it a silent panic, which
// only notifies. by/source attribute the trigger. It is
// the verb behind a bound remote panic key and the MQTT TRIGGER payload.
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
	e.alwaysOnFire(ctx, a, incidentCause{Kind: causeKindPanic, SensorName: by, Silent: silent}, by, source)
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
	cause := causeFromSensor(causeKind, s.row)
	cause.Silent = silentPanic(s.row.SensorType, s.cfg)
	e.alwaysOnFire(ctx, a, cause, s.row.Name, "engine")
}

// alwaysOnFire opens the side incident the activation belongs to, or
// layers the activation onto it when it is open. The caller holds the
// lock.
func (e *Engine) alwaysOnFire(ctx context.Context, a *zone, cause incidentCause, by, source string) {
	s := e.slotFor(a, cause.Silent)
	if s.incident != nil {
		e.layerSide(ctx, a, s, cause, by, source)
		return
	}

	now := time.Now()
	from := a.view()
	dur := a.cfg.Modes[a.mode].triggerDuration()
	e.openIncident(ctx, a, &s.track, cause, now, dur)
	e.scheduleSideTimer(a, s, dur)
	e.persistTrack(ctx, a, &s.track)
	e.recordSource(ctx, a, &s.track, cause)
	e.fireCycle(ctx, a, &s.track, a.sideCycle(cause.Kind, cause.Silent))
	e.trackEntry(ctx, a, &s.track, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "triggered",
		Actor: by, Source: source,
		Details: map[string]any{"cause": cause.Kind, "sensor_id": cause.SensorID, "mode": string(a.mode)},
	})
	e.sink.Publish(hmevent.AlarmTriggeredEvent{
		Base:   hmevent.NewBaseAt(now),
		ZoneID: a.id, ZoneName: a.name,
		IncidentID: s.incident.ID,
		SensorID:   cause.SensorID, SensorName: cause.SensorName,
		Cause: cause.Kind, Mode: a.mode,
		Sources: s.sourcesCopy(), PanicKeys: cause.panicKeyNames(),
		Covert: s.covert,
	})
	if s.covert {
		// Above a running intrusion alarm the start is no transition.
		// Leaving it out gives an event from triggered to triggered one
		// meaning: the hidden incident ended, the intrusion goes on.
		if a.state != hmenum.AlarmZoneStateTriggered {
			e.publishCovertState(a, a.state, hmenum.AlarmZoneStateTriggered, s.incident.ID, by, source, nil)
		}
		return
	}
	e.publishState(a, from, by, source)
}

// publishCovertState announces the start (to triggered) or the end (from
// triggered) of a hidden incident on the bus of its own. The zone does
// not move with it, so the other side of the transition is the machine
// state. The caller holds the lock.
func (e *Engine) publishCovertState(a *zone, from, to hmenum.AlarmZoneState, incidentID int64, by, source string,
	ended []hmevent.AlarmIncidentEnd,
) {
	e.sink.Publish(hmevent.AlarmStateChangedEvent{
		Base:   hmevent.NewBaseAt(time.Now()),
		ZoneID: a.id, ZoneName: a.name,
		From: from, To: to, Mode: a.mode,
		ChangedBy: by, Source: source, IncidentID: incidentID,
		Covert: true, Ended: ended,
	})
}

// layerSide adds a further activation to an open side incident: the
// class outputs fire once more unless the incident is silenced, and the
// source or the panic key is recorded. The trigger window is not extended. The caller
// holds the lock.
func (e *Engine) layerSide(ctx context.Context, a *zone, s *sideSlot, cause incidentCause, by, source string) {
	if !s.incident.Silenced {
		e.fireCycle(ctx, a, &s.track, a.sideCycle(cause.Kind, cause.Silent))
	}
	e.trackEntry(ctx, a, &s.track, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "always_on_activation",
		Actor: by, Source: source, Coalesce: true,
		Details: map[string]any{"cause": cause.Kind, "sensor_id": cause.SensorID},
	})
	if e.recordSource(ctx, a, &s.track, cause) || e.recordKey(ctx, a, &s.track, cause) {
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
		if !s.covert {
			// A hidden incident switched nothing on, and a stop would
			// reach outputs that belong to nobody: it would show.
			e.stopIncidentOutputs(e.lifeCtx, a, s.incident.ID)
		}
		e.endSide(e.lifeCtx, a, s, "engine")
	})
}

// endSide ends a side incident whose trigger window is over and returns
// the display to the machine state, which went on underneath. Stopping
// the outputs is the caller's part. The caller holds the lock.
func (e *Engine) endSide(ctx context.Context, a *zone, s *sideSlot, actor string) {
	if s.covert {
		e.endHidden(ctx, a, closeReasonPostTrigger, "always_on_elapsed", actor, "engine")
		return
	}
	from := a.view()
	incID := s.incident.ID
	e.closeSide(ctx, a, s, closeReasonPostTrigger)
	e.journalEntry(ctx, a, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "always_on_elapsed", IncidentID: incID,
	})
	e.persist(ctx, a)
	e.publishState(a, from, actor, "engine")
}

// endHidden ends the hidden incident, if one is open. Its outputs were
// notifications, so there is nothing to stop. The caller holds the lock.
func (e *Engine) endHidden(ctx context.Context, a *zone, reason, event, by, source string) {
	s := &a.hidden
	if s.incident == nil {
		return
	}
	ended := s.ending()
	e.trackEntry(ctx, a, &s.track, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: event, Actor: by, Source: source,
	})
	e.closeSide(ctx, a, s, reason)
	e.persistTrack(ctx, a, &s.track)
	e.publishCovertState(a, hmenum.AlarmZoneStateTriggered, a.state, ended.IncidentID, by, source,
		[]hmevent.AlarmIncidentEnd{ended})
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
