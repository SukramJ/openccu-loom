// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// resumedTimerFloor is the shortest delay a countdown resumed at boot
// is rescheduled with: an already-elapsed deadline still fires, but one
// tick later, so the restore path never schedules a zero-length timer.
const resumedTimerFloor = time.Second

// flooredRemaining applies resumedTimerFloor. The restore paths that
// resume a countdown share it; the paths that escalate on an elapsed
// deadline (restorePending, restoreTriggered) deliberately do not floor.
func flooredRemaining(d time.Duration) time.Duration {
	if d <= 0 {
		return resumedTimerFloor
	}
	return d
}

// Start loads the configured zones and sensors, bumps the boot
// counter, and restores every persisted zone state per the restart
// table of notes/concepts/alarm-concept.md §10.2. It is not idempotent — call
// once per engine lifetime.
func (e *Engine) Start(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return errors.New("engine: already started")
	}
	// ctx bounds the engine lifetime: timer-driven work (countdown
	// expiries, debounce completions) derives from it, never from the
	// request that scheduled the countdown.
	e.lifeCtx = ctx

	nowMS := unixMS(time.Now())
	boot, err := e.runtime.IncrementBootCount(ctx, nowMS)
	if err != nil {
		// A missing boot count degrades loop-breaker precision, not
		// safety: restore re-fires still count via the incident row.
		e.log.Error("alarm boot counter unavailable", "error", err)
	}
	e.bootCount = boot

	if err := e.loadConfig(ctx); err != nil {
		return err
	}
	for _, id := range e.sortedZoneIDs() {
		a := e.zones[id]
		// Seed every zone's sensor values before its state is restored.
		// A sensor whose value is unknown is invisible to the blocker
		// policy — it only classifies a *known* active sensor — so a
		// zone that boots without the seed reports ready to arm while a
		// contact stands open, and stays wrong until that contact
		// happens to push. The armed-side restore paths re-read the
		// same values; this pass is what covers the disarmed ones.
		e.refreshSensorValues(ctx, a)
		row, ok, err := e.stateStore.Get(ctx, id)
		if err != nil {
			// A partial start must not leave live countdowns behind:
			// earlier zones may already have scheduled timers that
			// would fire on an engine nobody owns.
			e.teardownLocked()
			return fmt.Errorf("engine: load persisted state for %q: %w", id, err)
		}
		if ok {
			e.restoreZone(ctx, a, row)
		} else {
			e.persist(ctx, a)
		}
		e.refreshReadiness(a)
	}
	e.started = true
	return nil
}

// teardownLocked cancels the timers a failed Start has scheduled and drops
// the runtime zones. The caller holds the lock.
func (e *Engine) teardownLocked() {
	for _, a := range e.zones {
		a.cancelTimers()
		a.cancelAutoRearm()
		a.visible.cancelTimer()
		a.hidden.cancelTimer()
	}
	e.zones = map[string]*zone{}
	e.sensorIndex = map[string]string{}
}

// loadConfig builds the runtime zones from the stores. The caller
// holds the lock.
func (e *Engine) loadConfig(ctx context.Context) error {
	zoneRows, err := e.zonesStore.GetAll(ctx)
	if err != nil {
		return fmt.Errorf("engine: load zones: %w", err)
	}
	sensorRows, err := e.sensorsStore.GetAll(ctx)
	if err != nil {
		return fmt.Errorf("engine: load sensors: %w", err)
	}
	e.zones = map[string]*zone{}
	e.sensorIndex = map[string]string{}
	e.unreadableSensors = nil
	unreadable := map[string]string{}
	for i := range zoneRows {
		row := &zoneRows[i]
		cfg, err := ParseZoneConfig(row.ConfigJSON)
		if err != nil {
			// One poisoned row must not brick every other zone: skip
			// it loudly (S7) — the zone simply does not exist until
			// its configuration is repaired.
			e.log.Error("alarm zone config unparseable — zone skipped", "zone", row.ID, "error", err)
			if _, jerr := e.journal.Append(ctx, JournalEntry{
				ZoneID: row.ID, Class: hmenum.AlarmJournalClassFault,
				Event: "zone_config_unparseable", Details: map[string]any{"error": err.Error()},
			}); jerr != nil {
				e.log.Error("alarm journal append failed", "error", jerr)
			}
			continue
		}
		e.zones[row.ID] = newZone(row.ID, row.Name, cfg)
	}
	for i := range sensorRows {
		row := &sensorRows[i]
		a, ok := e.zones[row.ZoneID]
		if !ok {
			// A sensor of a deleted zone is a configuration leftover;
			// visible in logs, not fatal.
			e.log.Warn("alarm sensor references unknown zone", "sensor", row.ID, "zone", row.ZoneID)
			continue
		}
		cfg, err := LoadSensorConfig(row)
		if err != nil {
			unreadable[row.ID] = row.ZoneID
			e.reportUnreadableSensor(ctx, row, err)
			continue
		}
		a.sensors[row.ID] = newSensorState(row, cfg)
		e.sensorIndex[row.ID] = row.ZoneID
	}
	e.unreadableSensors = unreadable
	return nil
}

// reportUnreadableSensor logs and journals a stored sensor whose
// configuration cannot be read, once until it is repaired. The caller holds
// the lock.
func (e *Engine) reportUnreadableSensor(ctx context.Context, row *sqlitestore.AlarmSensorRow, cause error) {
	if _, known := e.unreadableSensors[row.ID]; known {
		return
	}
	e.log.Error("alarm sensor config unparseable — the sensor does not protect until it is repaired",
		"sensor", row.ID, "zone", row.ZoneID, "error", cause)
	if _, err := e.journal.Append(ctx, JournalEntry{
		ZoneID: row.ZoneID, Class: hmenum.AlarmJournalClassFault,
		Event: "sensor_config_unparseable", Details: map[string]any{"sensor_id": row.ID, "error": cause.Error()},
	}); err != nil {
		e.log.Error("alarm journal append failed", "error", err)
	}
}

// UnreadableSensors returns the enrolled sensors the engine leaves out
// because their stored configuration cannot be read, with their zones.
func (e *Engine) UnreadableSensors() map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return maps.Clone(e.unreadableSensors)
}

// restoreZone applies the §10.2 restore table to one persisted row.
// The caller holds the lock.
func (e *Engine) restoreZone(ctx context.Context, a *zone, row sqlitestore.AlarmStateRow) {
	now := time.Now()
	nowMS := unixMS(now)
	plausible := clockPlausible(nowMS, row.UpdatedAtMS)
	if !plausible {
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassFault, Event: "implausible_clock_on_restore",
			Details: map[string]any{"persisted_at_ms": row.UpdatedAtMS, "now_ms": nowMS},
		})
	}

	restoredCtx := decodeContext(row.ContextJSON)
	run := &restoreRun{timers: decodeTimers(row.TimersJSON), plausible: plausible, now: now}
	interrupted := fromInterruptedState(&row, &restoredCtx, run.timers)
	a.mode = row.Mode
	a.bypassed = decodeBypass(row.BypassJSON)
	a.openAtArm = map[string]bool{}
	for _, id := range restoredCtx.OpenAtArm {
		a.openAtArm[id] = true
	}
	a.pendingCause = restoredCtx.PendingCause
	a.silencedIncidentID = restoredCtx.SilencedIncidentID
	a.visible.silencedIncidentID = restoredCtx.SilencedVisibleID
	a.preAlarm = restoredCtx.PreAlarm
	a.autoRearmMode = restoredCtx.AutoRearmMode
	if interrupted {
		a.visible.incident = e.loadOpenIncident(ctx, a, row.IncidentID)
	} else {
		a.incident = e.loadOpenIncident(ctx, a, row.IncidentID)
	}
	e.settleIncidents(ctx, a, row.State, now)
	for _, t := range a.openTracks() {
		t.resumedIncidentID = t.incidentID()
	}
	if a.visible.incident == nil && (interrupted || findTimer(run.timers, TimerKindSideVisible) != nil) {
		// Its window was running, so it was open, but its row is gone or
		// was never written. Nothing bounds a further cycle without it.
		e.journalFault(ctx, a, "incident_lost_on_restore", nil, 0)
		run.stops = append(run.stops, 0)
	}
	if a.hidden.incident == nil && findTimer(run.timers, TimerKindSideHidden) != nil {
		e.trackFault(ctx, a, &a.hidden.track, "incident_lost_on_restore", nil)
	}
	e.restoreSilence(ctx, a, &a.track, now)
	e.restoreSilence(ctx, a, &a.visible.track, now)
	// The accumulator is per-process; the ledger is what carries the
	// incident's sources across the restart.
	e.restoreSources(ctx, a, &a.track)

	e.restoreMachine(ctx, a, row.State, run)
	e.restoreSide(ctx, a, &a.visible, run)
	e.restoreSide(ctx, a, &a.hidden, run)
	e.settleStops(ctx, a, run)
}

// restoreRun carries what one zone's restore needs along the way.
type restoreRun struct {
	timers    []persistedTimer
	plausible bool
	now       time.Time
	// stops collects the incidents whose outputs have to go off: ended
	// while the daemon was down, or silenced. Which output still belongs
	// to whom is only known once the surviving incidents have fired
	// again, so the stops wait until then.
	stops []int64
	// refired collects the resumed incidents whose outputs were fired again.
	refired []*track
}

// settleStops issues the stops a restore collected. The caller holds the
// lock.
//
// Which output belongs to whom is only known for an incident that has fired
// since the start. While one goes on sounding that has not, under an
// implausible clock, a stop for another would silence it too, so there is
// none: what the other left on goes off with the incident that remains.
func (e *Engine) settleStops(ctx context.Context, a *zone, run *restoreRun) {
	if len(run.stops) == 0 {
		return
	}
	for _, t := range a.shownTracks() {
		if t.incident.Silenced {
			continue
		}
		if t.resumed() && !slices.Contains(run.refired, t) {
			return
		}
		for _, id := range run.stops {
			e.stopIncidentOutputs(ctx, a, id)
		}
		return
	}
	if err := e.outputs.StopAll(ctx, a.id, run.stops[0]); err != nil {
		e.journalFault(ctx, a, "output_stop_failed", err, run.stops[0])
	}
}

// fromInterruptedState translates a state row written by a daemon that
// let an always-on incident interrupt the state machine: the zone stood
// on triggered, the incident and its window took the place of the
// machine's own, and the state to return to was kept in the context. The
// row is rewritten in place to what the machine was doing, so that the
// ordinary restore applies, and the incident it references is the
// always-on one. It reports whether the row was of that kind.
//
// The countdown of an interrupted exit or entry delay is not in such a
// row, so the restore treats it as any missing one.
func fromInterruptedState(row *sqlitestore.AlarmStateRow, doc *zoneContext, timers []persistedTimer) bool {
	if doc.PreTriggerState == "" || row.State != hmenum.AlarmZoneStateTriggered {
		return false
	}
	row.State = doc.PreTriggerState
	row.Mode = doc.PreTriggerMode
	doc.SilencedVisibleID, doc.SilencedIncidentID = doc.SilencedIncidentID, 0
	if t := findTimer(timers, TimerKindTrigger); t != nil {
		t.Kind = TimerKindSideVisible
	}
	return true
}

// loadOpenIncident returns the incident a state row references, nil when
// it is closed or cannot be read.
func (e *Engine) loadOpenIncident(ctx context.Context, a *zone, id int64) *sqlitestore.AlarmIncident {
	if id == 0 {
		return nil
	}
	inc, ok, err := e.incidents.Get(ctx, id)
	if err != nil {
		e.journalFault(ctx, a, "incident_load_failed", err, id)
		return nil
	}
	if !ok || inc.ClosedAtMS != 0 {
		return nil
	}
	return &inc
}

// restoreSilence carries a silence across the restart. The state-row
// marker and the incident flag are two independent records of it (S3
// durability): either counts, and the incident row is healed when only
// the marker survived. The caller holds the lock.
func (e *Engine) restoreSilence(ctx context.Context, a *zone, t *track, now time.Time) {
	if t.incident == nil || t.silencedIncidentID != t.incident.ID {
		t.silencedIncidentID = 0
		return
	}
	if t.incident.Silenced {
		return
	}
	t.incident.Silenced = true
	if err := e.incidents.MarkSilenced(ctx, t.incident.ID, unixMS(now), "engine:restore"); err != nil {
		e.journalFault(ctx, a, "silence_persist_failed", err, t.incident.ID)
	}
}

// restoreMachine restores the arm-state machine into the persisted state.
// The caller holds the lock and has attached the zone's incidents.
func (e *Engine) restoreMachine(ctx context.Context, a *zone, state hmenum.AlarmZoneState, run *restoreRun) {
	timers, plausible, now := run.timers, run.plausible, run.now
	switch state {
	case hmenum.AlarmZoneStateDisarmed, "":
		a.state = hmenum.AlarmZoneStateDisarmed
		a.mode = hmenum.AlarmModeDisarmed
		a.preAlarm = false
		e.restoreAutoRearm(ctx, a, timers, plausible, now)
		e.persist(ctx, a)

	case hmenum.AlarmZoneStateArmed:
		a.state = hmenum.AlarmZoneStateArmed
		e.persist(ctx, a)
		e.reEvaluateAfterRestore(ctx, a)

	case hmenum.AlarmZoneStateArming:
		e.restoreArming(ctx, a, timers, plausible, now)

	case hmenum.AlarmZoneStatePending:
		e.restorePending(ctx, a, timers, plausible, now)

	case hmenum.AlarmZoneStateTriggered:
		e.restoreTriggered(ctx, a, run)

	default:
		// Unknown persisted state — a downgrade wrote a token this build
		// cannot interpret. Come up disarmed rather than guess an
		// armed-side position whose mode, delays, and output policy this
		// build cannot reconstruct: the same "disarm loudly instead of
		// guessing" direction Reload takes when a zone's active mode
		// disappears from the configuration. The fault entry is what
		// makes the downgrade visible to the operator — the zone is
		// unprotected until it is armed again.
		e.journalFault(ctx, a, "unknown_persisted_state", nil, 0)
		a.state = hmenum.AlarmZoneStateDisarmed
		a.mode = hmenum.AlarmModeDisarmed
		e.persist(ctx, a)
	}
}

// settleIncidents attaches the open incidents the state row does not
// reference. An always-on incident is never referenced: it is found by
// its cause and belongs to the side slot, the hidden one when it was
// opened hidden, whatever the visibility setting is by now. Anything else is left over from
// a crash between creating an incident and persisting the state: a
// triggered zone without an incident takes over the newest, every other
// one is closed — orphans must not accumulate. The caller holds the lock.
func (e *Engine) settleIncidents(ctx context.Context, a *zone, state hmenum.AlarmZoneState, now time.Time) {
	open, err := e.incidents.ListOpenByZone(ctx, a.id)
	if err != nil {
		e.journalFault(ctx, a, "incident_load_failed", err, 0)
		return
	}
	for i := range open {
		inc := &open[i]
		if inc.ID == a.incidentID() || inc.ID == a.visible.incidentID() {
			continue
		}
		slot := &a.visible
		if inc.Hidden {
			slot = &a.hidden
		}
		switch {
		case inc.Hidden, decodeCause(inc.CauseJSON).alwaysOn():
			if slot.incident == nil {
				slot.incident = inc
				continue
			}
		case a.incident == nil && state == hmenum.AlarmZoneStateTriggered:
			a.incident = inc
			e.journalEntry(ctx, a, JournalEntry{
				Class: hmenum.AlarmJournalClassFault, Event: "orphan_incident_adopted",
				IncidentID: inc.ID,
			})
			continue
		}
		orphan := &track{incident: inc, covert: inc.Hidden}
		if err := e.incidents.Close(ctx, inc.ID, unixMS(now), closeReasonLost); err != nil {
			e.trackFault(ctx, a, orphan, "incident_persist_failed", err)
		}
		e.trackEntry(ctx, a, orphan, JournalEntry{
			Class: hmenum.AlarmJournalClassFault, Event: "orphan_incident_closed",
		})
	}
}

// restoreArming resumes or completes an interrupted exit delay. Under
// an implausible clock the arm is never auto-completed off wall math;
// the countdown resumes with the persisted remaining duration, which
// is relative and therefore trustworthy.
func (e *Engine) restoreArming(ctx context.Context, a *zone, timers []persistedTimer, plausible bool, now time.Time) {
	a.state = hmenum.AlarmZoneStateArming
	t := findTimer(timers, TimerKindExit)
	mcfg := a.cfg.Modes[a.mode]
	fullExit := time.Duration(mcfg.ExitDelaySeconds) * time.Second

	remaining := fullExit
	deadlinePassed := false
	switch {
	case t == nil:
		// Corrupt/missing tuple: restart the full exit delay.
	case plausible:
		if d := time.UnixMilli(t.DeadlineMS).Sub(now); d > 0 {
			remaining = d
		} else {
			deadlinePassed = true
		}
	default:
		remaining = time.Duration(t.RemainingMS) * time.Millisecond
	}

	if deadlinePassed {
		// Complete the arm, but re-check readiness first (§10.2): a
		// blocked completion falls back to disarmed with a loud
		// journal entry — the failed-arm edge of the state machine.
		// Fresh values are pulled first; without them the re-check
		// would run against unknown sensor states and pass vacuously.
		// bypass_auto sensors convert their blocking condition into a
		// recorded exclusion here too.
		e.refreshSensorValues(ctx, a)
		rd, autoBypass := a.readinessDetail(a.mode)
		for _, id := range autoBypass {
			if !a.bypassed[id] {
				a.bypassed[id] = true
				e.journalEntry(ctx, a, JournalEntry{
					Class: hmenum.AlarmJournalClassBypass, Event: "sensor_bypassed",
					Actor: "engine:restore", Details: map[string]any{"sensor_id": id},
				})
			}
		}
		var blocking []string
		for _, id := range rd.Blockers {
			if !a.bypassed[id] {
				blocking = append(blocking, id)
			}
		}
		if len(blocking) == 0 {
			e.completeArm(ctx, a, a.view(), "engine:restore", "engine")
			e.reEvaluateAfterRestore(ctx, a)
			return
		}
		from := a.view()
		a.cancelTimers()
		a.state = hmenum.AlarmZoneStateDisarmed
		a.mode = hmenum.AlarmModeDisarmed
		a.bypassed = map[string]bool{}
		e.persist(ctx, a)
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassFault, Event: "arm_failed_on_restore",
			Details: map[string]any{"blockers": blocking},
		})
		e.publishState(a, from, "engine:restore", "engine")
		return
	}
	remaining = flooredRemaining(remaining)
	e.scheduleStateTimer(a, TimerKindExit, remaining)
	// The tick chain is a separate timer from the state timer, and it
	// is the only producer of AlarmCountdownEvent and of the countdown
	// chirps. Resuming the state timer alone left a restored countdown
	// silent for the rest of the delay: no live countdown on the WS
	// plane and, with Outputs.CountdownTicks on, no exit chirps.
	e.startTicks(a, TimerKindExit)
	e.persist(ctx, a)
	e.journalEntry(ctx, a, JournalEntry{
		Class: hmenum.AlarmJournalClassArm, Event: "arming_resumed",
		Details: map[string]any{"remaining_ms": remaining.Milliseconds(), "clock_plausible": plausible},
	})
}

// restorePending resumes or escalates an interrupted entry delay. An
// elapsed deadline escalates to triggered — better a late alarm than
// a silently swallowed one. Under an implausible clock the engine
// never auto-escalates: the zone restores to armed with a journal
// warning (the conservative pre-timer state).
func (e *Engine) restorePending(ctx context.Context, a *zone, timers []persistedTimer, plausible bool, now time.Time) {
	if !plausible {
		a.state = hmenum.AlarmZoneStateArmed
		a.pendingCause = ""
		e.persist(ctx, a)
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassFault, Event: "pending_demoted_implausible_clock",
		})
		e.reEvaluateAfterRestore(ctx, a)
		return
	}
	t := findTimer(timers, TimerKindEntry)
	if t == nil || time.UnixMilli(t.DeadlineMS).Sub(now) <= 0 {
		cause := pendingElapsedCause(a)
		a.state = hmenum.AlarmZoneStateArmed // trigger() records the transition from an armed-side state
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassTrigger, Event: "pending_elapsed_while_down",
		})
		e.trigger(ctx, a, cause, FireOptions{Restored: true})
		return
	}
	a.state = hmenum.AlarmZoneStatePending
	e.scheduleStateTimer(a, TimerKindEntry, time.UnixMilli(t.DeadlineMS).Sub(now))
	// Same as the exit case, with more at stake: the entry-warning
	// chirps are what tell a returning resident to enter their code
	// before the zone triggers.
	e.startTicks(a, TimerKindEntry)
	e.persist(ctx, a)
	e.journalEntry(ctx, a, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "pending_resumed",
	})
}

// stopSilencedIncidentOnRestore requests the S3 counter-stop for a
// silenced incident on restore: a silenced incident never sounds
// again, on either the plausible- or implausible-clock path. The
// counter-stop covers a crash that landed between the silence persist
// and the output stop — stopping again is free.
func (e *Engine) stopSilencedIncidentOnRestore(ctx context.Context, a *zone, t *track, run *restoreRun) {
	if !t.covert {
		run.stops = append(run.stops, t.incidentID())
	}
	e.trackEntry(ctx, a, t, JournalEntry{
		Class: hmenum.AlarmJournalClassSilence, Event: "silenced_incident_restored",
	})
}

// restoreTriggered restores an interrupted triggered phase per §10.2:
// resume outputs inside the window (counting the re-fire against the
// loop breaker), execute the post-trigger policy when the window
// elapsed while down, and keep a silenced incident silent (S3
// persistence). Under an implausible clock the engine stays triggered
// but never re-fires off untrusted wall math.
func (e *Engine) restoreTriggered(ctx context.Context, a *zone, run *restoreRun) {
	a.state = hmenum.AlarmZoneStateTriggered
	inc := a.incident
	if inc == nil {
		// The incident row is gone (corruption): the triggered state
		// has no ledger to bound re-fires, so never re-fire; leave
		// triggered via the post-trigger policy and say so loudly.
		e.journalFault(ctx, a, "incident_lost_on_restore", nil, 0)
		e.finishTriggeredOnRestore(ctx, a, closeReasonLost, run)
		return
	}

	mcfg := a.cfg.Modes[a.mode]
	// A persisted pre-alarm phase is restored conservatively as a full
	// trigger: a fresh full window with full outputs, never re-entering
	// the pre-alarm phase.
	wasPreAlarm := a.preAlarm
	if wasPreAlarm {
		a.preAlarm = false
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassTrigger, Event: "pre_alarm_restored_as_full",
			IncidentID: inc.ID,
		})
	}

	remaining := run.triggerRemaining(inc, TimerKindTrigger, mcfg.triggerDuration())
	if wasPreAlarm && run.plausible {
		remaining = mcfg.triggerDuration()
	}

	if !run.plausible {
		e.scheduleStateTimer(a, TimerKindTrigger, remaining)
		e.persist(ctx, a)
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassFault, Event: "triggered_restored_implausible_clock",
			IncidentID: inc.ID,
		})
		if inc.Silenced {
			e.stopSilencedIncidentOnRestore(ctx, a, &a.track, run)
		}
		return
	}

	if remaining <= 0 {
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassTrigger, Event: "trigger_window_elapsed_while_down",
			IncidentID: inc.ID,
		})
		e.finishTriggeredOnRestore(ctx, a, closeReasonPostTrigger, run)
		return
	}

	e.scheduleStateTimer(a, TimerKindTrigger, remaining)
	e.persist(ctx, a)

	if inc.Silenced {
		e.stopSilencedIncidentOnRestore(ctx, a, &a.track, run)
		return
	}

	e.refireOnRestore(ctx, a, &a.track, run, FireOptions{Policy: mcfg.Outputs})
}

// triggerRemaining returns what is left of the trigger window of inc; zero
// or less when it is over. Under an implausible clock only the persisted
// remaining duration of the timer kind counts, or a full window when
// there is none.
func (r *restoreRun) triggerRemaining(inc *sqlitestore.AlarmIncident, kind string, full time.Duration) time.Duration {
	t := findTimer(r.timers, kind)
	if !r.plausible {
		if t != nil && t.RemainingMS > 0 {
			return time.Duration(t.RemainingMS) * time.Millisecond
		}
		return full
	}
	deadlineMS := inc.TriggerDeadlineMS
	if deadlineMS == 0 && t != nil {
		deadlineMS = t.DeadlineMS
	}
	return time.UnixMilli(deadlineMS).Sub(r.now)
}

// refireOnRestore fires the outputs of a restored incident again, one
// time per given cycle: account first; if accounting fails, do not fire (the
// safe direction). After K re-fires the loop breaker degrades the cycle
// to optical + notifications only. The caller holds the lock.
func (e *Engine) refireOnRestore(ctx context.Context, a *zone, t *track, run *restoreRun, cycles ...FireOptions) {
	inc := t.incident
	degraded := inc.RestoreRefires >= e.loopBreakerK
	if inc.ID != 0 {
		if err := e.incidents.IncrementRestoreRefires(ctx, inc.ID); err != nil {
			e.trackFault(ctx, a, t, "refire_account_failed", err)
			return
		}
	}
	inc.RestoreRefires++
	run.refired = append(run.refired, t)
	if degraded {
		e.trackFault(ctx, a, t, "restart_loop_breaker_degraded", nil)
	}
	for i := range cycles {
		opts := cycles[i]
		opts.Cycle, opts.Degraded, opts.Restored = inc.RetriggerCycles, degraded, true
		e.fireCycle(ctx, a, t, opts)
	}
	e.trackEntry(ctx, a, t, JournalEntry{
		Class: hmenum.AlarmJournalClassTrigger, Event: "triggered_restored",
		Details: map[string]any{"refire": inc.RestoreRefires, "degraded": degraded},
	})
}

// restoreSide resumes the always-on incident of a slot by the rules of
// restoreTriggered: inside the window its outputs fire again, after it
// the incident ends, silenced it stays silent, and under an implausible
// clock the rest of the window runs without a cycle. The caller holds the
// lock.
func (e *Engine) restoreSide(ctx context.Context, a *zone, s *sideSlot, run *restoreRun) {
	inc := s.incident
	if inc == nil || !s.resumed() {
		// None, or one this start has just opened and fired.
		return
	}
	ledger := e.restoreSources(ctx, a, &s.track)
	remaining := run.triggerRemaining(inc, s.timerKind, a.cfg.Modes[a.mode].triggerDuration())
	if remaining <= 0 {
		e.trackEntry(ctx, a, &s.track, JournalEntry{
			Class: hmenum.AlarmJournalClassTrigger, Event: "trigger_window_elapsed_while_down",
		})
		if !s.covert {
			run.stops = append(run.stops, inc.ID)
		}
		e.endSide(ctx, a, s, "engine:restore")
		return
	}
	e.scheduleSideTimer(a, s, remaining)
	e.persistTrack(ctx, a, &s.track)
	if !run.plausible {
		e.trackEntry(ctx, a, &s.track, JournalEntry{
			Class: hmenum.AlarmJournalClassFault, Event: "triggered_restored_implausible_clock",
		})
	}
	if inc.Silenced {
		e.stopSilencedIncidentOnRestore(ctx, a, &s.track, run)
		return
	}
	if run.plausible {
		e.refireOnRestore(ctx, a, &s.track, run, a.sideCycles(s, ledger)...)
	}
}

// sideCycles returns the output cycles a restored always-on incident
// fires again: one per class that takes part in it, because a fire that
// joined a panic sounded with its own outputs before the restart. Classes
// come from the cause document, which names the opening trigger and every
// panic key that joined, and from the source ledger.
//
// A silent panic joins the others without a cycle of its own, since every
// cycle notifies. The ledger does not say whether a source was silent, and
// neither does a cause written before there was such a mark; for those the
// configuration of the sensor answers.
func (a *zone) sideCycles(s *sideSlot, ledger []incidentCause) []FireOptions {
	var kinds []string
	opened := decodeCause(s.incident.CauseJSON)
	causes := append([]incidentCause{opened}, ledger...)
	for _, key := range opened.Keys {
		causes = append(causes, incidentCause{Kind: causeKindPanic, Silent: key.Silent})
	}
	for i := range causes {
		c := &causes[i]
		sensor, known := a.sensors[c.SensorID]
		silent := s.covert || c.Silent || (known && silentPanic(sensor.row.SensorType, sensor.cfg))
		if !silent && !slices.Contains(kinds, c.Kind) {
			kinds = append(kinds, c.Kind)
		}
	}
	if len(kinds) == 0 {
		return []FireOptions{a.sideCycle(causeKindPanic, true)}
	}
	cycles := make([]FireOptions, 0, len(kinds))
	for _, kind := range kinds {
		cycles = append(cycles, a.sideCycle(kind, false))
	}
	return cycles
}

// finishTriggeredOnRestore executes the post-trigger policy during a
// restore without firing outputs.
func (e *Engine) finishTriggeredOnRestore(ctx context.Context, a *zone, closeReason string, run *restoreRun) {
	from := a.view()
	run.stops = append(run.stops, a.incidentID())
	e.closeIncident(ctx, a, &a.track, closeReason)
	if a.cfg.PostTrigger == hmenum.AlarmPostTriggerDisarm {
		e.disarmAfterTrigger(ctx, a, from, "engine:restore")
		return
	}
	e.completeArm(ctx, a, from, "engine:restore", "engine")
	e.reEvaluateAfterRestore(ctx, a)
}

// restoreAutoRearm resumes an interrupted auto-rearm quiet period on a
// disarmed zone: reschedule the remaining wait, or attempt the rearm
// when the quiet period elapsed while the daemon was down. Under an
// implausible clock it never fires off wall math and resumes the
// persisted remaining duration. The caller holds the lock.
func (e *Engine) restoreAutoRearm(ctx context.Context, a *zone, timers []persistedTimer, plausible bool, now time.Time) {
	if !a.autoRearmMode.Armed() {
		a.autoRearmMode = ""
		return
	}
	if _, ok := a.cfg.Modes[a.autoRearmMode]; !ok {
		a.autoRearmMode = ""
		return
	}
	t := findTimer(timers, TimerKindAutoRearm)
	var remaining time.Duration
	switch {
	case t == nil:
		remaining = time.Duration(a.cfg.AutoRearmSeconds) * time.Second
	case plausible:
		if d := time.UnixMilli(t.DeadlineMS).Sub(now); d > 0 {
			remaining = d
		} else {
			// The quiet period elapsed while down: attempt the rearm now.
			e.onAutoRearmElapsed(ctx, a)
			return
		}
	default:
		remaining = time.Duration(t.RemainingMS) * time.Millisecond
	}
	remaining = flooredRemaining(remaining)
	e.scheduleAutoRearm(a, a.autoRearmMode, remaining)
	e.journalEntry(ctx, a, JournalEntry{
		Class: hmenum.AlarmJournalClassArm, Event: "auto_rearm_resumed",
		Details: map[string]any{"remaining_ms": remaining.Milliseconds(), "clock_plausible": plausible},
	})
}

// refreshSensorValues pulls fresh activation values into the sensor
// states without routing activations. Restore paths that make
// decisions off sensor state (readiness re-checks) call this first.
// Momentary sensors have no value to read: whatever the reader returns is
// a press that is over.
func (e *Engine) refreshSensorValues(ctx context.Context, a *zone) {
	if e.reader == nil {
		return
	}
	for _, s := range a.sensors {
		if s.momentary {
			continue
		}
		if active, known := e.reader.CurrentActive(ctx, s.row); known {
			s.active = active
			s.activeKnown = true
		}
	}
}

// reEvaluateAfterRestore compares fresh sensor values against the
// open-at-arm baseline: an activation that happened while the daemon
// was down becomes a trigger or a pending, per the sensor's flags
// (§10.2). Without a SensorReader the engine keeps the persisted view
// and relies on live events.
func (e *Engine) reEvaluateAfterRestore(ctx context.Context, a *zone) {
	if e.reader == nil || a.state != hmenum.AlarmZoneStateArmed {
		return
	}
	for _, id := range sortedSensorIDs(a) {
		s := a.sensors[id]
		if s.momentary {
			// A press during the downtime leaves no trace to find.
			continue
		}
		active, known := e.reader.CurrentActive(ctx, s.row)
		if !known {
			continue
		}
		s.active = active
		s.activeKnown = true
		if !active {
			if a.openAtArm[id] {
				delete(a.openAtArm, id)
				e.persist(ctx, a)
			}
			continue
		}
		if !s.cfg.InMode(a.mode) || a.bypassed[id] || a.openAtArm[id] {
			continue
		}
		if s.cfg.AlwaysOn {
			// Its incident runs beside the state machine, as when it is
			// raised live, and is hidden if the panic is a silent one.
			e.alwaysOnFromSensor(ctx, a, s)
			continue
		}
		if a.state != hmenum.AlarmZoneStateArmed {
			// A previous iteration already escalated; further open
			// sensors are journaled by the live path semantics.
			continue
		}
		e.journalEntry(ctx, a, JournalEntry{
			Class: hmenum.AlarmJournalClassTrigger, Event: "activation_during_downtime",
			Details: map[string]any{"sensor_id": id},
		})
		e.routeActivation(ctx, a, s, causeFromSensor(causeKindDowntime, s.row))
	}
}

// findTimer returns the tuple of kind, or nil.
func findTimer(timers []persistedTimer, kind string) *persistedTimer {
	for i := range timers {
		if timers[i].Kind == kind {
			return &timers[i]
		}
	}
	return nil
}

// sortedSensorIDs returns the zone's sensor IDs in stable order.
func sortedSensorIDs(a *zone) []string {
	ids := make([]string, 0, len(a.sensors))
	for id := range a.sensors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
