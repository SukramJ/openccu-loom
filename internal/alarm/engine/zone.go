// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"time"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// sensorState is the in-memory runtime view of one enrolled sensor.
type sensorState struct {
	row sqlitestore.AlarmSensorRow
	cfg SensorConfig
	// momentary marks a sensor on a button-press parameter. A press has no
	// end: the CCU sends true for every press and never false, so the
	// sensor has pulses instead of a state and active stays false. Kept as
	// a state, the first press would hold the sensor active until the
	// daemon restarts, and every later press would be no change.
	momentary bool

	// active is the last observed activation value; activeKnown
	// reports whether any value has been observed yet.
	active      bool
	activeKnown bool
	// available mirrors reachability; sensors start available until
	// told otherwise.
	available bool
	// sabotage / lowBattery mirror the device health flags.
	sabotage   bool
	lowBattery bool

	// hold-time debounce: a fresh activation waits this timer out
	// before it reaches the state machine; clearing cancels it. seq
	// guards against stale fires. Deliberately not restart-persisted —
	// the window is seconds-short.
	holdCancel func()
	holdSeq    uint64
}

// newSensorState builds the runtime view of a freshly enrolled sensor.
func newSensorState(row *sqlitestore.AlarmSensorRow, cfg SensorConfig) *sensorState {
	s := &sensorState{available: true}
	s.enroll(row, cfg)
	return s
}

// enroll takes over an enrollment, new or changed, and keeps the runtime
// state the sensor already has.
func (s *sensorState) enroll(row *sqlitestore.AlarmSensorRow, cfg SensorConfig) {
	s.row = *row
	s.cfg = cfg
	s.momentary = IsMomentary(row.Parameter)
	if s.momentary {
		s.active, s.activeKnown = false, false
	}
	if s.cfg.AlwaysOn {
		// A hold still running from before the change would put the sensor
		// through the arm-state path.
		s.cancelHold()
	}
}

// cancelHold stops a running hold-time debounce timer.
func (s *sensorState) cancelHold() {
	if s.holdCancel != nil {
		s.holdCancel()
		s.holdCancel = nil
	}
	s.holdSeq++
}

// track is one incident a zone is running, together with what belongs to
// that incident alone.
type track struct {
	incident *sqlitestore.AlarmIncident

	// sources accumulates every data point that has contributed to the
	// running incident, oldest first. It mirrors the persisted ledger
	// so the trigger path can publish the full list without reading the
	// database back. Reset when the incident closes.
	sources []hmevent.SecuritySourceRef
	// sourceSeen deduplicates sources within the running incident: a
	// detector that re-activates must not appear twice.
	sourceSeen map[string]bool
	// silencedIncidentID mirrors the silenced flag of the open
	// incident into the state row (context_json): a second,
	// independent persistence path so a failed incident write cannot
	// cost the silence across a restart (S3 durability).
	silencedIncidentID int64
	// resumedIncidentID is the incident the engine found open when it
	// started, 0 when there was none; see [Engine.OpenIncidents].
	resumedIncidentID int64
	// covert marks the slot of incidents no ordinary surface may show.
	// Everything written or published about one is hidden: its row, its
	// journal entries and its events. It is a property of the slot, so it
	// also holds for an incident whose row could not be created.
	covert bool
}

// resumed reports whether the engine found the open incident when it
// started, rather than opening it since.
func (t *track) resumed() bool {
	id := t.incidentID()
	return id != 0 && id == t.resumedIncidentID
}

// zone is the in-memory runtime state of one alarm zone: its parsed
// configuration, its member sensors, and the state-machine position
// including the single active state timer.
type zone struct {
	id      string
	name    string
	cfg     ZoneConfig
	sensors map[string]*sensorState

	state    hmenum.AlarmZoneState
	mode     hmenum.AlarmMode
	bypassed map[string]bool
	// The embedded track is the incident of the arm-state machine.
	track
	// visible is the always-on incident every surface shows.
	visible sideSlot
	// hidden is a silent panic the visibility setting keeps off every
	// surface. It changes nothing a surface or a verb could reveal it by.
	hidden sideSlot
	// ended collects the shown incidents that closed since the last
	// published state event, which names them.
	ended []hmevent.AlarmIncidentEnd

	// openAtArm records the member sensors that were active when the
	// arm completed. A restore uses it to tell "was already open when
	// armed" from "opened while the daemon was down"; live closings
	// remove entries.
	openAtArm map[string]bool
	// pendingCause is the sensor that routed the zone into pending.
	pendingCause string

	// The single active state timer (exit delay, entry delay, or
	// trigger time). seq guards against stale fires after cancel.
	timerKind      string
	timerDeadline  time.Time
	timerRemaining time.Duration
	timerCancel    func()
	timerSeq       uint64

	// preAlarm reports that the open incident is still in its pre-alarm
	// phase (only pre-alarm output classes have fired). It survives a
	// restart via context_json; a restore treats it as a full trigger.
	preAlarm bool

	// arm-after-closing debounce timer.
	debounceCancel func()
	debounceSeq    uint64

	// auto-rearm timer: runs while disarmed after a post-trigger
	// disarm, re-arming to autoRearmMode after a quiet period. It is a
	// separate timer from the state timer (the zone is disarmed, which
	// has no state countdown) and survives a restart via timers_json +
	// context_json.
	autoRearmCancel   func()
	autoRearmSeq      uint64
	autoRearmDeadline time.Time
	autoRearmMode     hmenum.AlarmMode

	// countdown tick chain (1 Hz while arming/pending).
	tickCancel func()
	tickSeq    uint64

	// groupHits records recent activations per cross-zoning group:
	// group name → sensor ID → activation time. Entries beyond the
	// cross-zone window are pruned lazily on the next hit.
	// Deliberately not restart-persisted — the window is
	// seconds-short.
	groupHits map[string]map[string]time.Time

	// readiness is the last published per-mode verdict.
	readiness map[hmenum.AlarmMode]hmevent.AlarmModeReadiness

	// walk is the running walk-test session, nil when none.
	walk *walkSession
}

// newZone builds the runtime view of a configured zone: disarmed, without
// sensors and without an incident.
func newZone(id, name string, cfg ZoneConfig) *zone {
	return &zone{
		id:        id,
		name:      name,
		cfg:       cfg,
		sensors:   map[string]*sensorState{},
		state:     hmenum.AlarmZoneStateDisarmed,
		mode:      hmenum.AlarmModeDisarmed,
		bypassed:  map[string]bool{},
		openAtArm: map[string]bool{},
		visible:   sideSlot{timerKind: TimerKindSideVisible},
		hidden:    sideSlot{track: track{covert: true}, timerKind: TimerKindSideHidden},
	}
}

// sourcesCopy returns a defensive copy of the incident's source list.
// Callers publish it onto the event bus, where a shared backing array
// would let a later append mutate an already-delivered event.
func (t *track) sourcesCopy() []hmevent.SecuritySourceRef {
	if len(t.sources) == 0 {
		return nil
	}
	out := make([]hmevent.SecuritySourceRef, len(t.sources))
	copy(out, t.sources)
	return out
}

// resetSources clears the accumulator when an incident closes, so the
// next incident starts from an empty list.
func (t *track) resetSources() {
	t.sources = nil
	t.sourceSeen = nil
}

// incidentID returns the id of the open incident, 0 when there is none
// or when it could not be persisted.
func (t *track) incidentID() int64 {
	if t.incident == nil {
		return 0
	}
	return t.incident.ID
}

// zoneContext is the persisted runtime-context document stored in
// alarm_state.context_json. Keep the field names stable.
type zoneContext struct {
	OpenAtArm    []string `json:"open_at_arm,omitempty"`
	PendingCause string   `json:"pending_cause,omitempty"`
	// SilencedIncidentID is the redundant silence marker (S3): the
	// open incident this zone has silenced, 0 when none.
	SilencedIncidentID int64 `json:"silenced_incident_id,omitempty"`
	// SilencedVisibleID is the same marker for the always-on incident.
	SilencedVisibleID int64 `json:"silenced_visible_incident_id,omitempty"`
	// PreTriggerState / PreTriggerMode are read, never written: a
	// daemon that let an always-on incident interrupt the state machine
	// left here what the zone was doing (see fromInterruptedState).
	PreTriggerState hmenum.AlarmZoneState `json:"pre_trigger_state,omitempty"`
	PreTriggerMode  hmenum.AlarmMode      `json:"pre_trigger_mode,omitempty"`
	// PreAlarm persists that the open incident is in its pre-alarm
	// phase.
	PreAlarm bool `json:"pre_alarm,omitempty"`
	// AutoRearmMode persists the mode a pending auto-rearm will arm.
	AutoRearmMode hmenum.AlarmMode `json:"auto_rearm_mode,omitempty"`
}

// resetToDisarmed puts the zone into the disarmed shape: disarmed
// state and mode plus the full residue set an armed or triggered
// episode can leave behind. It is the single definition of what
// "returned to disarmed" means, because the residue fields are
// persisted (encodeContext writes pendingCause and preAlarm into
// context_json). Timers are the caller's business — a post-trigger
// disarm cancels the state timers and then schedules the auto-rearm.
func (a *zone) resetToDisarmed() {
	a.state = hmenum.AlarmZoneStateDisarmed
	a.mode = hmenum.AlarmModeDisarmed
	a.bypassed = map[string]bool{}
	a.openAtArm = map[string]bool{}
	a.pendingCause = ""
	a.preAlarm = false
}

// cancelTimers stops the state timer, the debounce timer, and the
// countdown tick chain.
func (a *zone) cancelTimers() {
	if a.timerCancel != nil {
		a.timerCancel()
		a.timerCancel = nil
	}
	a.timerKind = ""
	a.timerSeq++
	a.cancelDebounce()
	a.cancelTicks()
}

// cancelTicks stops only the countdown tick chain.
func (a *zone) cancelTicks() {
	if a.tickCancel != nil {
		a.tickCancel()
		a.tickCancel = nil
	}
	a.tickSeq++
}

// cancelDebounce stops only the arm-after-closing debounce timer.
func (a *zone) cancelDebounce() {
	if a.debounceCancel != nil {
		a.debounceCancel()
		a.debounceCancel = nil
	}
	a.debounceSeq++
}

// cancelAutoRearm stops any pending auto-rearm timer and forgets its
// target mode. It is kept separate from cancelTimers so a post-trigger
// disarm can schedule the auto-rearm right after cancelling the state
// timers.
func (a *zone) cancelAutoRearm() {
	if a.autoRearmCancel != nil {
		a.autoRearmCancel()
		a.autoRearmCancel = nil
	}
	a.autoRearmSeq++
	a.autoRearmMode = ""
}

// encodeBypass serializes the bypass set for alarm_state.bypass_json.
func (a *zone) encodeBypass() string {
	ids := make([]string, 0, len(a.bypassed))
	for id := range a.bypassed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	b, err := json.Marshal(ids)
	if err != nil {
		// invariant: a []string always marshals.
		return "[]"
	}
	return string(b)
}

// decodeBypass parses alarm_state.bypass_json; corrupt content
// degrades to an empty set.
func decodeBypass(raw string) map[string]bool {
	out := map[string]bool{}
	if raw == "" {
		return out
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return out
	}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// encodeContext serializes the runtime context for
// alarm_state.context_json.
func (a *zone) encodeContext() string {
	doc := zoneContext{
		PendingCause:       a.pendingCause,
		SilencedIncidentID: a.silencedIncidentID,
		SilencedVisibleID:  a.visible.silencedIncidentID,
		PreAlarm:           a.preAlarm,
		AutoRearmMode:      a.autoRearmMode,
	}
	for id := range a.openAtArm {
		doc.OpenAtArm = append(doc.OpenAtArm, id)
	}
	sort.Strings(doc.OpenAtArm)
	b, err := json.Marshal(doc)
	if err != nil {
		// invariant: zoneContext always marshals.
		return "{}"
	}
	return string(b)
}

// decodeContext parses alarm_state.context_json; corrupt content
// degrades to an empty context.
func decodeContext(raw string) zoneContext {
	var doc zoneContext
	if raw == "" {
		return doc
	}
	_ = json.Unmarshal([]byte(raw), &doc)
	return doc
}

// ZoneSnapshot is a read-only view of one zone's runtime state for
// surfaces and tests.
type ZoneSnapshot struct {
	ID               string
	Name             string
	State            hmenum.AlarmZoneState
	Mode             hmenum.AlarmMode
	Bypassed         []string
	IncidentID       int64
	IncidentSilenced bool
	Readiness        map[hmenum.AlarmMode]hmevent.AlarmModeReadiness
	// TimerKind and TimerRemaining describe the active countdown
	// ("" / 0 when none). Remaining is relative to the snapshot time.
	TimerKind      string
	TimerRemaining time.Duration
	// TimerTotal is the countdown's full length as the engine armed it —
	// what a progress display divides TimerRemaining by.
	//
	// It is carried here because it is not derivable from the zone config: an
	// entry delay honours a per-sensor override (ModeConfig.entryDelay), so a
	// consumer reading the zone's EntryDelaySeconds computes a total the
	// engine never used, and the bar it draws runs at the wrong rate or jumps.
	TimerTotal time.Duration
}

// snapshot builds a ZoneSnapshot; the caller holds the engine lock.
func (a *zone) snapshot(now time.Time) ZoneSnapshot {
	view := a.view()
	snap := ZoneSnapshot{
		ID:    a.id,
		Name:  a.name,
		State: view.state,
		Mode:  view.mode,
	}
	for id := range a.bypassed {
		snap.Bypassed = append(snap.Bypassed, id)
	}
	sort.Strings(snap.Bypassed)
	if shown := a.shownTracks(); len(shown) > 0 {
		snap.IncidentID = shown[0].incident.ID
		// Silenced means nothing sounds any more, which one silenced
		// incident of two does not say.
		snap.IncidentSilenced = !slices.ContainsFunc(shown, func(t *track) bool { return !t.incident.Silenced })
	}
	// A countdown the machine runs under an always-on alarm is not
	// reported: the zone shows triggered, and a panel with both would
	// contradict itself.
	if a.timerCancel != nil && view.state == a.state {
		snap.TimerKind = a.timerKind
		snap.TimerTotal = a.timerRemaining
		if r := a.timerDeadline.Sub(now); r > 0 {
			snap.TimerRemaining = r
		}
	}
	if len(a.readiness) > 0 {
		snap.Readiness = make(map[hmenum.AlarmMode]hmevent.AlarmModeReadiness, len(a.readiness))
		maps.Copy(snap.Readiness, a.readiness)
	}
	return snap
}
