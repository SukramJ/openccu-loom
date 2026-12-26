// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package security

import (
	"context"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/alarmpanel"
	"github.com/SukramJ/openccu-loom/internal/model/safety"
	"github.com/SukramJ/openccu-loom/internal/model/security"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// subscribeAlarm wires the alarm domain's events and takes over the
// incidents that opened before.
//
// The subscription set is an explicit allow-list rather than a
// catch-all. That is deliberate: a covert-trigger event must never
// reach a surface by accident, and a pattern subscription would make
// "what does this domain observe" a question you can only answer by
// running it.
func (s *Service) subscribeAlarm() {
	if s.alarmBus == nil {
		// No alarm engine: the domain runs without the intrusion and
		// zone halves. The hazard classes and the fault plane, which
		// are the parts that work without an alarm system, are
		// unaffected.
		return
	}
	unsubs := []func(){
		s.alarmBus.Subscribe(s.onAlarmTriggered),
		s.alarmBus.Subscribe(s.onAlarmStateChanged),
		s.alarmBus.Subscribe(s.onAlarmHealthChanged),
		s.alarmBus.Subscribe(s.onAlarmDuress),
		s.alarmBus.Subscribe(s.onAlarmPanelChanged),
	}
	if s.covertAlarmBus != nil {
		unsubs = append(
			unsubs,
			s.covertAlarmBus.Subscribe(s.onCovertTriggered),
			s.covertAlarmBus.Subscribe(s.onCovertStateChanged),
		)
	}
	s.mu.Lock()
	s.unsubs = append(s.unsubs, unsubs...)
	if s.alarmStatus != nil {
		s.agg.engineHealthy = s.alarmStatus.Healthy()
	}
	s.mu.Unlock()
	if s.openIncidents != nil {
		s.openIncidents(s.takeOverIncident)
	}
}

// attachUnit subscribes one central's value stream. Handlers run
// detached from any caller context by design.
//
//nolint:contextcheck // bus dispatch has no caller ctx; handlers run on the service lifetime
func (s *Service) attachUnit(u *central.Unit) {
	if u == nil || u.EventBus == nil {
		return
	}
	name := u.Name()
	// The classification index is built from the device model, and the
	// model is populated asynchronously by the readiness-gated bring-up
	// — long after this service starts. Subscribing only to value
	// changes left the index permanently empty in a real daemon: every
	// wire event was discarded at the first lookup and the whole
	// classification half of the domain was silently inert while Start
	// logged success.
	//
	// Rebuild when the central reports southbound-ready (the boot batch)
	// and on device create/remove afterwards (hot-plug), mirroring how
	// the Matter bridge feeds its topology reassemble.
	rebuild := func() {
		if err := s.RebuildIndex(context.Background()); err != nil {
			s.log.Error("security: rebuild index", "central", name, "error", err)
		}
	}
	// The hot-plug events can still arrive in a burst — an operator
	// accepting a batch out of the deferred-creation inbox, or a CCU
	// whose whole inventory really is new to this daemon — and they are
	// dispatched back to back on the bus goroutine. RebuildIndex is a
	// whole-fleet pass — three store round trips plus every device ×
	// channel × data point of every central, ending in a state publish
	// the MQTT plane reconciles against — so rebuilding per event turns
	// one batch into N of them and stalls the event pipeline for the
	// duration. Coalesce into one rebuild once the announcements settle.
	debounce := newRebuildDebouncer(indexRebuildDebounce, func() {
		if u.IsSouthboundReady() {
			rebuild()
		}
	})
	unsubs := []func(){
		u.EventBus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
			s.onDataPoint(name, e)
		}),
		// The readiness event is the single boot signal, not a burst:
		// rebuild straight away so the index is populated as early as
		// the model allows.
		u.EventBus.Subscribe(func(hmevent.CentralSouthboundReadyEvent) { rebuild() }),
		u.EventBus.Subscribe(func(hmevent.DeviceCreatedEvent) { debounce.trigger() }),
		u.EventBus.Subscribe(func(hmevent.DeviceRemovedEvent) { debounce.trigger() }),
		debounce.stop,
	}
	s.mu.Lock()
	s.centralUnsubs[name] = append(s.centralUnsubs[name], unsubs...)
	s.mu.Unlock()
}

// indexRebuildDebounce is how long the hot-plug rebuild waits for the
// announcement burst to settle. Long enough to fold a fleet-sized
// re-announcement into one pass, short enough that a single device
// paired by hand shows up while the operator is still looking at the
// pairing dialog.
const indexRebuildDebounce = 500 * time.Millisecond

// rebuildDebouncer collapses a burst of triggers into one deferred run.
// Its stop closure travels with the central's unsubscribe list, so a
// detached central leaves no pending timer behind.
type rebuildDebouncer struct {
	delay time.Duration
	run   func()

	mu      sync.Mutex
	timer   *time.Timer
	stopped bool
}

func newRebuildDebouncer(delay time.Duration, run func()) *rebuildDebouncer {
	return &rebuildDebouncer{delay: delay, run: run}
}

// trigger schedules a run, restarting the wait if one is already
// pending. A trigger after stop is a no-op.
func (d *rebuildDebouncer) trigger() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	if d.timer == nil {
		d.timer = time.AfterFunc(d.delay, d.fire)
		return
	}
	d.timer.Reset(d.delay)
}

// fire runs the debounced work unless the debouncer was stopped after
// the timer had already been released.
func (d *rebuildDebouncer) fire() {
	d.mu.Lock()
	stopped := d.stopped
	d.mu.Unlock()
	if stopped {
		return
	}
	d.run()
}

// stop cancels any pending run and refuses further triggers.
func (d *rebuildDebouncer) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = true
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

// onDataPoint folds a wire value change into the aggregate.
func (s *Service) onDataPoint(centralName string, e hmevent.DataPointValueChangedEvent) {
	key := hmevent.SecurityRefKey(centralName, e.Key.InterfaceID, e.Key.ChannelAddress, e.Key.Parameter)

	s.mu.Lock()
	src, known := s.agg.sources[key]
	if !known {
		s.mu.Unlock()
		return
	}
	active, ok, res := sourceActive(src, e.NewValue)
	s.warnUnresolvedActivation(res, key, src, e.NewValue.Unwrap())
	if !ok {
		s.mu.Unlock()
		return
	}
	now := nowMS(time.Now())
	if src.momentary {
		s.mu.Unlock()
		if active {
			s.reportPress(src, now)
		}
		return
	}
	changed := s.agg.setActive(key, active, now)
	if !changed {
		s.mu.Unlock()
		return
	}
	if s.agg.withheld(src) {
		// A covert trigger moves nothing an observer could see, not even
		// an unchanged state published again at a telling moment. The
		// alarm engine opens a hidden incident for it, whose events are
		// reported in covert.go. Without an engine this is the only place
		// left to report it, and the report is never retained.
		s.mu.Unlock()
		if !s.engineRuns() && src.reportsItself() {
			s.reportCovertSource(src, active, now)
		}
		return
	}
	if active && s.agg.classSince[src.class] == 0 {
		s.agg.classSince[src.class] = now
	}
	state := s.agg.classState(src.class)
	if !state.Active {
		delete(s.agg.classSince, src.class)
	}
	snap := s.agg.snapshot()
	s.mu.Unlock()

	// Relevance gates everything downstream of the activation itself.
	// The inventory keeps showing the true value of such a source — an
	// operator has to be able to see what an excluded source is doing —
	// but an excluded or non-security-relevant source produces no class
	// event, no fault, no report and no severity contribution.
	//
	// Without this gate every radio gap and every flat battery across a
	// whole fleet opened a persisted fault and raised the folded
	// severity, so `problem` stood permanently ON; and a hazard source
	// an operator had explicitly excluded still fired a retained alarm
	// report, with the sensor list already filtered out from under it —
	// the planes contradicted each other.
	if !src.relevant {
		return
	}

	s.bus.Publish(hmevent.SecurityClassChangedEvent{
		Base:     hmevent.NewBaseAt(time.Now()),
		Class:    src.class,
		Active:   state.Active,
		Sources:  state.Sources,
		Centrals: state.Centrals,
		SinceMS:  state.SinceMS,
	})
	s.publishState(snap)

	// A hazard class turning on is worth telling a person about; a
	// diagnostic class is a fault, which the fault plane reports with
	// its own debounce rather than as an alarm.
	if src.class.Hazard() {
		s.reportHazard(src.class, active, state.Sources, true)
	} else {
		s.applyFault(context.Background(), src, active)
	}
}

// reportPress reports a push button, unless the alarm engine does. The
// engine opens an incident for every press of an always-on button and
// reports its end as well, which the button itself has no value for. It
// ignores any other button while the zone is disarmed, and a call for help
// has to reach somebody then too.
func (s *Service) reportPress(src *indexedSource, atMS int64) {
	if !src.relevant || !src.class.Hazard() || (src.alwaysOn && s.engineRuns()) {
		return
	}
	if src.silentPanic && !s.settings.DuressVisibility.AllowsRetained() {
		s.reportCovertSource(src, true, atMS)
		return
	}
	ref := src.ref
	ref.AtMS = atMS
	s.reportHazard(src.class, true, []hmevent.SecuritySourceRef{ref}, true)
}

// reportHazard reports a hazard source turning on or off.
//
// An intrusion report belongs to the alarm engine, not to the
// classifier. Whether an active motion sensor means a break-in
// depends on the arm state, and only the engine knows it — this
// class is fed by every enrolled door, window and motion sensor,
// which report all day on a disarmed system.
//
// Reporting from here produced a second, degenerate report on
// every such activation: "In Zone  wurde um 15:43 Uhr ein
// Einbruchalarm ausgelöst (Modus )", the placeholders empty
// because this path carries neither zone nor mode, announcing a
// burglary that had not happened. The engine reports both verbs
// itself and carries what the message names — see
// onAlarmTriggered and onAlarmStateChanged.
//
// The class entity keeps flipping: that one reports a detection
// and is named for it. Panic is deliberately not excluded — a
// hold-up trigger must alert whether or not anything is armed.
func (s *Service) reportHazard(class hmenum.SecurityClass, active bool,
	sources []hmevent.SecuritySourceRef, retainable bool,
) {
	if class == hmenum.SecurityClassIntrusion {
		return
	}
	verb := hmenum.SecurityVerbTriggered
	if !active {
		verb = hmenum.SecurityVerbCleared
	}
	s.notify(reportInput{
		Class:   class,
		Verb:    verb,
		Sources: sources,
		At:      time.Now(),
		// A covert panic trigger is delivered but never retained
		// unless the operator chose `full`. Retained state stays
		// readable on a hallway tablet long after the moment has
		// passed, which is precisely the exposure the silent flag
		// exists to avoid.
		Retainable: retainable,
	}, false)
}

// sourceActive maps a wire value onto the domain's activation
// semantics, honouring the narrowing the index resolved for the source.
//
// The rule itself is [safety.ActiveFromRaw], shared with the alarm
// engine: the two domains watch the same physical contacts, and a
// second copy here meant one plane could call a smoke detector active
// while the other called it idle.
func sourceActive(src *indexedSource, v hmtypes.ParamValue) (active, known bool, res safety.ActivationResolution) {
	return safety.ActiveFromRaw(src.activeValues, v.Unwrap(), src.valueList)
}

// activationWarnLog records which data points already logged an
// unresolved activation, so a chattering source cannot flood the log.
type activationWarnLog struct {
	mu     sync.Mutex
	warned map[string]bool
}

// should reports whether key still owes a warning, and marks it logged.
func (w *activationWarnLog) should(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.warned == nil {
		w.warned = map[string]bool{}
	}
	if w.warned[key] {
		return false
	}
	w.warned[key] = true
	return true
}

// warnUnresolvedActivation surfaces an activation the configured
// narrowing could not decide as configured.
//
// A verdict the domain had to reach some other way is exactly the state
// an operator cannot see from the outside: the source keeps reporting,
// it just reports under a different rule than the one they chose. The
// two cases are named apart because only one of them ever resolves on
// its own — a value list that is not hydrated yet arrives, a firmware
// value the list does not declare does not.
func (s *Service) warnUnresolvedActivation(res safety.ActivationResolution, key string,
	src *indexedSource, raw any,
) {
	if res == safety.ActivationApplied || !s.activationWarns.should(key) {
		return
	}
	if res == safety.ActivationIndexOutOfRange {
		s.log.Warn("security source reported a value outside the declared value list; counted as inactive",
			"central", src.ref.Central, "channel", src.ref.ChannelAddress,
			"parameter", src.ref.Parameter, "value", raw)
		return
	}
	s.log.Warn("security source active values unresolvable: no value list for the parameter, falling back to the default rule",
		"central", src.ref.Central, "channel", src.ref.ChannelAddress,
		"parameter", src.ref.Parameter)
}

// onAlarmPanelChanged keeps the zone set in step with the alarm
// configuration.
//
// Zones entered the aggregate but never left it. A deleted zone kept its
// entry, so the snapshot still carried it, so retractGone never saw it
// disappear and its retained MQTT state and consumer entity survived the
// deletion indefinitely. The mirror case is a zone created after boot:
// the slug refresh runs on an index rebuild, which a configuration
// change does not trigger, so a new zone would first surface under a
// derived fallback slug and only settle on its real one at the next
// restart.
//
// The master aggregate is not a zone and carries no zone view.
//
//nolint:contextcheck // bus dispatch has no caller ctx; the store read runs on the service lifetime
func (s *Service) onAlarmPanelChanged(e hmevent.AlarmPanelChangedEvent) {
	if e.ZoneID == "" || e.ZoneID == alarmpanel.MasterZoneID {
		return
	}
	if e.Removed {
		s.mu.Lock()
		_, had := s.agg.zones[e.ZoneID]
		panicBefore := s.agg.classState(hmenum.SecurityClassPanic)
		delete(s.agg.zones, e.ZoneID)
		delete(s.agg.incidents, e.ZoneID)
		panicChange := s.agg.panicChange(panicBefore)
		snap := s.agg.snapshot()
		s.mu.Unlock()
		s.publishClass(panicChange)
		if had {
			s.publishState(snap)
		}
		return
	}

	s.mu.Lock()
	z, known := s.agg.zones[e.ZoneID]
	s.mu.Unlock()
	if known && z.Slug != "" && z.Name == e.Name && z.State != "" {
		return
	}
	// Read the slug from the store rather than deriving it: the slug is
	// frozen at creation and a rename must not move the topic.
	ctx, cancel := context.WithTimeout(context.Background(), zoneRefreshTimeout)
	defer cancel()
	s.refreshZoneSlugs(ctx)

	s.mu.Lock()
	z = s.agg.zones[e.ZoneID]
	if z.ID == "" {
		z.ID = e.ZoneID
	}
	if z.Slug == "" {
		z.Slug = zoneSlugFallback(e.Name, e.ZoneID)
	}
	z.Name = e.Name
	// Adopt the engine's arm state from the panel projection. Without
	// this a zone carries an empty state until it first triggers or
	// transitions: the seeding paths (store refresh, this handler) set
	// identity only, and the state writers below fire on transitions
	// alone. A daemon restarted next to a quiet alarm system therefore
	// reported every zone with no state at all, which the SPA rendered
	// as the bare translation key `alarm.state.`.
	//
	// The panel token collapses the protection mode into the armed
	// variants, so the mode is left to its own writers; an unknown token
	// leaves the state untouched rather than inventing one.
	if st, ok := alarmpanel.ZoneStateFromToken(e.State); ok {
		z.State = st
	}
	s.agg.zones[e.ZoneID] = z
	snap := s.agg.snapshot()
	s.mu.Unlock()

	s.publishZone(z)
	s.publishState(snap)
}

// zoneRefreshTimeout bounds the store read a configuration change
// triggers. It runs on the alarm bus dispatch goroutine, so it must not
// block the engine behind an unresponsive database.
const zoneRefreshTimeout = 5 * time.Second

// zoneFor returns the view of a zone an alarm event names. The caller
// holds the lock.
func (a *aggregate) zoneFor(id, name string) security.ZoneState {
	z := a.zones[id]
	z.ID = id
	z.Name = name
	if z.Slug == "" {
		// The zone-slug refresh has not reached this zone yet. Derive
		// one rather than fall back to the UUID: the slug reaches an
		// MQTT topic and a consumer entity id, and a UUID there is
		// exactly what the field exists to avoid.
		z.Slug = zoneSlugFallback(name, id)
	}
	return z
}

// foldTrigger folds a trigger event into the running incidents and the
// view of its zone. It returns the view, and the incident as it was
// before. The caller holds the lock.
func (a *aggregate) foldTrigger(e *hmevent.AlarmTriggeredEvent, atMS int64) (z security.ZoneState, incident, before zoneIncident) {
	incident = zoneIncident{
		id: e.IncidentID, alwaysOn: engine.AlwaysOnCause(e.Cause),
		sources: e.Sources, keys: e.PanicKeys, sinceMS: atMS,
	}
	before = a.recordIncident(e.ZoneID, incident)
	incident.sources = a.classify(e.Sources)
	z = a.zoneFor(e.ZoneID, e.ZoneName)
	z.State = hmenum.AlarmZoneStateTriggered
	z.Mode = e.Mode
	z.SinceMS = atMS
	a.projectIncidents(&z)
	a.zones[e.ZoneID] = z
	if !incident.alwaysOn && a.classSince[hmenum.SecurityClassIntrusion] == 0 {
		a.classSince[hmenum.SecurityClassIntrusion] = atMS
	}
	return z, incident, before
}

// takeOverIncident takes over an incident that was open before this domain
// listened. One the engine resumed was reported by the previous run when it
// began, so it is only entered into the state. One that began while the
// engine started has not been reported by anybody and is handled like any
// other trigger.
func (s *Service) takeOverIncident(e hmevent.AlarmTriggeredEvent, resumed bool) {
	switch {
	case e.Covert:
		if !resumed {
			s.onCovertTriggered(e)
		}
		return
	case !resumed:
		// Its trigger event may have come in on the bus just before.
		s.mu.Lock()
		known := s.agg.runs(e.ZoneID, e.IncidentID, engine.AlwaysOnCause(e.Cause))
		s.mu.Unlock()
		if !known {
			s.onAlarmTriggered(e)
		}
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agg.foldTrigger(&e, nowMS(e.Timestamp()))
	s.agg.settleSince(hmenum.SecurityClassPanic)
}

// AlarmConfigChanged brings the domain up to date after a change of the
// alarm configuration. The repair of a zone the engine had to leave out
// resumes its incidents as a restart does, and they are taken over the same
// way: entered into the state, reported to nobody. One the repair opened
// itself, and every hidden one, came in on its bus.
//
// The caller must not hold the lock of the alarm engine.
func (s *Service) AlarmConfigChanged(ctx context.Context) error {
	if s.openIncidents != nil {
		s.openIncidents(s.takeOverResumed)
	}
	return s.RebuildIndex(ctx)
}

// takeOverResumed enters an incident the engine resumed after this domain
// began to listen.
func (s *Service) takeOverResumed(e hmevent.AlarmTriggeredEvent, resumed bool) {
	if e.Covert || !resumed {
		return
	}
	s.mu.Lock()
	if s.agg.runs(e.ZoneID, e.IncidentID, engine.AlwaysOnCause(e.Cause)) {
		s.mu.Unlock()
		return
	}
	panicBefore := s.agg.classState(hmenum.SecurityClassPanic)
	z, _, _ := s.agg.foldTrigger(&e, nowMS(e.Timestamp()))
	panicChange := s.agg.panicChange(panicBefore)
	s.mu.Unlock()
	s.publishClass(panicChange)
	s.publishZone(z)
}

// publishClass announces a class change, if there is one.
func (s *Service) publishClass(e *hmevent.SecurityClassChangedEvent) {
	if e != nil {
		s.bus.Publish(*e)
	}
}

// onAlarmTriggered folds an incident into the zone view and reports it.
// The engine sends the event again when a further source or key joins.
//
// An intrusion is reported in its own class. A hazard or panic incident
// is reported in the class of its sources, and only where the sources do
// not report themselves; see [aggregate.alwaysOnReports].
func (s *Service) onAlarmTriggered(e hmevent.AlarmTriggeredEvent) {
	s.mu.Lock()
	panicBefore := s.agg.classState(hmenum.SecurityClassPanic)
	z, incident, before := s.agg.foldTrigger(&e, nowMS(time.Now()))
	panicChange := s.agg.panicChange(panicBefore)
	reports := []classReport{{class: hmenum.SecurityClassIntrusion, sources: incident.sources}}
	if incident.alwaysOn {
		reports = s.agg.alwaysOnReports(incident, before, e.ZoneName)
	}
	snap := s.agg.snapshot()
	s.mu.Unlock()

	s.publishClass(panicChange)
	s.publishZone(z)
	s.publishState(snap)
	for i := range reports {
		s.notify(reportInput{
			Class:      reports[i].class,
			Verb:       hmenum.SecurityVerbTriggered,
			Sources:    reports[i].sources,
			Trigger:    reports[i].trigger,
			ZoneID:     e.ZoneID,
			ZoneSlug:   z.Slug,
			ZoneName:   e.ZoneName,
			Mode:       e.Mode,
			IncidentID: e.IncidentID,
			At:         time.Now(),
			Retainable: true,
		}, false)
	}
}

// triggerName is what a report names when the incident has no data point.
func triggerName(sensor, zone string) string {
	if sensor != "" {
		return sensor
	}
	return zone
}

// onAlarmStateChanged tracks the zone state and reports the incidents that
// ended, each in the class its start was reported in.
func (s *Service) onAlarmStateChanged(e hmevent.AlarmStateChangedEvent) {
	s.mu.Lock()
	z := s.agg.zoneFor(e.ZoneID, e.ZoneName)
	z.State = e.To
	z.Mode = e.Mode
	panicBefore := s.agg.classState(hmenum.SecurityClassPanic)
	if e.To == hmenum.AlarmZoneStateTriggered {
		s.agg.dropIncidents(e.ZoneID, e.Ended)
	} else {
		delete(s.agg.incidents, e.ZoneID)
	}
	s.agg.projectIncidents(&z)
	s.agg.zones[e.ZoneID] = z
	panicChange := s.agg.panicChange(panicBefore)
	// classSince is keyed by class alone, globally across zones, while
	// the state machine runs per zone. Releasing the entry on any
	// transition out of triggered therefore wiped the start time of an
	// incident running somewhere else: the snapshot kept reporting the
	// intrusion active with a since of zero, and every consumer painted
	// a running break-in as having begun at the Unix epoch. Both
	// producers of the entry have to be spent before it is released —
	// no intrusion still running in a zone, and no intrusion source still
	// active, which is the same guard the wire path applies in onDataPoint.
	if !s.agg.intrusionRunning() &&
		!s.agg.classState(hmenum.SecurityClassIntrusion).Active {
		delete(s.agg.classSince, hmenum.SecurityClassIntrusion)
	}
	var reports []classReport
	for i := range e.Ended {
		end := &e.Ended[i]
		// An intrusion report of an end names the zone and no source.
		classes := []classReport{{class: hmenum.SecurityClassIntrusion}}
		if engine.AlwaysOnCause(end.Cause) {
			classes = s.agg.alwaysOnReports(
				zoneIncident{sources: s.agg.classify(end.Sources), keys: end.PanicKeys}, zoneIncident{}, e.ZoneName,
			)
		}
		reports = append(reports, classes...)
	}
	snap := s.agg.snapshot()
	s.mu.Unlock()

	s.publishClass(panicChange)
	s.publishZone(z)
	s.publishState(snap)
	for i := range reports {
		s.notify(reportInput{
			Class:      reports[i].class,
			Verb:       hmenum.SecurityVerbCleared,
			Sources:    reports[i].sources,
			Trigger:    reports[i].trigger,
			ZoneID:     e.ZoneID,
			ZoneSlug:   z.Slug,
			ZoneName:   e.ZoneName,
			Mode:       e.Mode,
			At:         time.Now(),
			Retainable: true,
		}, false)
	}
}

// onAlarmHealthChanged mirrors the engine's own health verdict. It is a
// severity contribution rather than an availability flag so a consumer
// can tell an unhealthy alarm system from a broker outage.
func (s *Service) onAlarmHealthChanged(e hmevent.AlarmHealthChangedEvent) {
	s.mu.Lock()
	s.agg.engineHealthy = e.Healthy
	snap := s.agg.snapshot()
	s.mu.Unlock()
	s.publishState(snap)
}

// onAlarmDuress reports a duress-code use, bounded by the configured
// visibility.
//
// The policy is applied here, at the single point where the report is
// created, rather than in each plane: a decision replicated across MQTT,
// the webhook and the WebSocket is a decision that will eventually be
// implemented three different ways, and the one that gets it wrong
// exposes the person the feature protects.
//
//   - hidden: the security plane stays silent entirely. The alarm
//     domain's own webhook path still carries it, which is the
//     historical behaviour.
//   - notify_only: the report is delivered but marked non-retainable, so
//     it reaches a phone and never lands in retained state or on a local
//     screen.
//   - full: an ordinary report.
func (s *Service) onAlarmDuress(e hmevent.AlarmDuressEvent) {
	vis := s.settings.DuressVisibility
	if !vis.AllowsNotification() {
		return
	}
	s.mu.Lock()
	z := s.agg.zones[e.ZoneID]
	s.mu.Unlock()
	s.notify(reportInput{
		Class:      hmenum.SecurityClassPanic,
		Verb:       hmenum.SecurityVerbTriggered,
		ZoneID:     e.ZoneID,
		ZoneSlug:   z.Slug,
		ZoneName:   e.ZoneName,
		IncidentID: e.IncidentID,
		At:         time.Now(),
		Retainable: vis.AllowsRetained(),
	}, false)
}

// publishZone announces a zone view change.
func (s *Service) publishZone(z security.ZoneState) {
	s.bus.Publish(hmevent.SecurityZoneChangedEvent{
		Base:       hmevent.NewBaseAt(time.Now()),
		ZoneID:     z.ID,
		ZoneSlug:   z.Slug,
		ZoneName:   z.Name,
		State:      z.State,
		Mode:       z.Mode,
		Sources:    z.Sources,
		ByClass:    z.ByClass,
		IncidentID: z.IncidentID,
	})
}

// groupByClass buckets source names by hazard class.
func groupByClass(refs []hmevent.SecuritySourceRef) map[hmenum.SecurityClass][]string {
	if len(refs) == 0 {
		return nil
	}
	out := map[hmenum.SecurityClass][]string{}
	for i := range refs {
		c := refs[i].Class
		if c == "" {
			c = hmenum.SecurityClassIntrusion
		}
		name := refs[i].Name
		if name == "" {
			name = refs[i].ChannelAddress
		}
		out[c] = append(out[c], name)
	}
	return out
}

// zoneSlugFallback derives a usable identifier when the stored slug has
// not been loaded yet. It never returns the raw id.
//
// It disagrees with [routingkey.EffectiveSlug] and that disagreement is
// knowingly left standing. Both answer "what identity does this zone have
// when its stored slug is blank", and they answer it differently in two
// places: a name that slugs to nothing resolves to "zone-"+id[:8] here and to
// [routingkey.ZoneSlugStem] ("zone") there, and a name that collides with a
// sibling's gets no "-2" suffix here where [routingkey.UniqueSlug] adds one.
// [routingkey.ZoneSlugStem]'s own doc comment says it exists so "the two
// cannot fall back to different stems and hand one zone two identities", and
// this is the third path it does not know about.
//
// Which one wins: the stored value, eventually. refreshZoneSlugs derives a
// slug through [routingkey.UniqueSlug], persists it, and overwrites the
// in-memory value — but only for a zone that has a row in the zone store.
// This fallback fires for a zone the store has not seeded (an engine zone
// never created through the alarm-config REST API, or an alarm event racing
// the boot-time refresh), and for such a zone its value is the only identity
// there is.
//
// Why it is not repaired here: the slug reaches
// `loom_security_zone_<slug>` — an entity unique_id — through
// securityZoneEntity, and this plane also seeds `default_entity_id` from
// that same unique_id. Home Assistant keys its entity registry on unique_id
// and offers the MQTT integration no migration path (ADR 0068), so changing
// the spelling orphans every zone entity on an installation that is on the
// fallback path today, and takes its history, area and customisations with
// it. A safe repair is not a one-line change to this function; it needs all
// three of:
//
//  1. a survey of which installations are actually on the fallback path —
//     measurable, because a zone whose slug is not in the zone store is
//     exactly the population at risk;
//  2. the store seeding every engine zone it learns about, so the fallback
//     stops being reachable at all rather than being made to agree; and
//  3. the ADR 0068 breaking-change process for whatever identities the
//     seeding moves, since a zone that is `zone-6b1f3a90` today becomes
//     `zone` or `erdgeschoss` under any convergent rule.
//
// Making the two agree without (2) would move the identity without removing
// the second path, which is the worst of both.
func zoneSlugFallback(name, id string) string {
	if slug := routingkey.HubSlug(name); slug != "" {
		return slug
	}
	// A name that slugs to nothing still needs a stable identifier;
	// a short id fragment keeps it unique without exposing a UUID as
	// the whole entity name.
	if len(id) >= 8 {
		return "zone-" + id[:8]
	}
	return "zone"
}
