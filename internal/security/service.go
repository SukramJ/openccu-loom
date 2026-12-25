// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

// Package security is the daemon-level Security & Safety domain: the
// aggregation and reporting plane above the alarm engine.
//
// It answers three questions the alarm engine alone cannot:
//
//   - what is active right now, per hazard class and per zone, whether
//     or not it is enrolled as an alarm trigger;
//   - what is broken, since when, and has anyone acknowledged it;
//   - what should a person be told about it, in a sentence.
//
// It deliberately runs independently of the alarm engine. A household
// with smoke and water detectors but no burglar alarm still gets the
// hazard classes, the fault plane and the notifications; only the
// intrusion and zone halves stay empty. That independence is the point
// of the domain — the concept calls it out as the central requirement.
//
// Not to be confused with internal/auth (who may act) or
// internal/secret (secrets at rest). This package is about physical
// safety.
package security

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/i18n"
	"github.com/SukramJ/openccu-loom/internal/model/security"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// Stores bundles the persistence the domain owns.
type Stores struct {
	Faults  *sqlitestore.SecurityFaultStore
	Sources *sqlitestore.SecuritySourceStore
	// Sensors and Zones are read-only here: the alarm domain owns them,
	// the security domain only needs to know which data points carry an
	// alarm role and which zone they belong to.
	Sensors *sqlitestore.AlarmSensorStore
	Zones   *sqlitestore.AlarmZoneStore
}

// Settings configures the domain.
type Settings struct {
	// Locale is the daemon locale used for the rendered half of a
	// report. Consumers with a request locale re-render from the key.
	Locale string
	// PublicURL is the operator-facing base of the config UI; empty
	// suppresses deep links.
	PublicURL string
	// DuressVisibility bounds where a covert trigger may appear.
	DuressVisibility hmenum.DuressVisibility
	// RetentionDays prunes cleared faults; 0 disables retention.
	RetentionDays int
}

// Deps wires a Service.
type Deps struct {
	Settings Settings
	Registry *central.Registry
	Stores   *Stores
	// AlarmBus is the alarm domain's event bus. A nil bus means the
	// alarm engine is disabled; the domain then runs without the
	// intrusion and zone halves rather than not at all.
	AlarmBus *events.Bus
	// AlarmStatus tells how the alarm service on AlarmBus is doing. Nil
	// means that a bus stands for a running, healthy engine.
	AlarmStatus AlarmStatus
	// CovertAlarmBus carries the alarm events of hidden incidents, a
	// silent panic kept off the ordinary surfaces. Without an alarm engine
	// this domain is the one that sends on it; see reportCovertSource.
	CovertAlarmBus *events.Bus
	// OpenIncidents hands over every incident that is open in the alarm
	// engine right now, each as a trigger event, and whether the engine
	// resumed it from before the restart or it began since. The bus tells
	// only what begins and ends while somebody listens, and the engine
	// starts before this domain. No event may reach the bus while it runs,
	// or the end of an incident could overtake its hand-over. Nil like
	// AlarmBus.
	OpenIncidents func(take func(e hmevent.AlarmTriggeredEvent, resumed bool))
	Logger        *slog.Logger
	Catalogs      *i18n.Catalogs
}

// Service is the daemon-level Security & Safety component.
type Service struct {
	settings    Settings
	reg         *central.Registry
	stores      *Stores
	alarmBus    *events.Bus
	alarmStatus AlarmStatus
	// covertAlarmBus is the source of the reports about hidden incidents,
	// or, without an alarm engine, where this domain sends them; see
	// covert.go.
	covertAlarmBus *events.Bus
	openIncidents  func(take func(e hmevent.AlarmTriggeredEvent, resumed bool))
	log            *slog.Logger
	render         *renderer

	// bus carries the domain's own events. It is separate from the
	// alarm bus so a consumer can subscribe to one without the other.
	bus *events.Bus

	mu      sync.Mutex
	started bool
	agg     *aggregate
	unsubs  []func()
	// centralUnsubs is keyed by central name so a detach can drop
	// exactly that central's subscriptions.
	centralUnsubs map[string][]func()
	// retention cancels the pending fault-retention tick.
	retention *time.Timer

	// activationWarns dedupes the unresolved-activation warning per data
	// point. It carries its own mutex rather than reusing mu: the warning
	// is raised from sourceActive's caller while mu is held, and a
	// chattering enumeration would otherwise flood the log — the index
	// seeding walks every data point of every device on every rebuild.
	activationWarns activationWarnLog
}

// New builds the service. Construction is cheap and side-effect free;
// Start loads state and subscribes.
func New(deps Deps) (*Service, error) {
	if deps.Registry == nil || deps.Stores == nil {
		return nil, errors.New("security: missing registry or stores")
	}
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	vis := deps.Settings.DuressVisibility
	if !vis.Valid() {
		vis = hmenum.DuressVisibilityNotifyOnly
	}
	deps.Settings.DuressVisibility = vis
	agg := newAggregate()
	agg.withholdCovert = !vis.AllowsRetained()
	return &Service{
		settings:        deps.Settings,
		reg:             deps.Registry,
		stores:          deps.Stores,
		alarmBus:        deps.AlarmBus,
		alarmStatus:     deps.AlarmStatus,
		covertAlarmBus:  deps.CovertAlarmBus,
		openIncidents:   deps.OpenIncidents,
		log:             log,
		render:          newRenderer(deps.Catalogs, deps.Settings.Locale, deps.Settings.PublicURL),
		bus:             events.NewBus(),
		agg:             agg,
		centralUnsubs:   map[string][]func(){},
		activationWarns: activationWarnLog{warned: map[string]bool{}},
	}, nil
}

// AlarmStatus is what this domain asks the alarm service about itself. It is
// asked per event and with the domain's lock held, so neither may block.
type AlarmStatus interface {
	// Running reports whether the engine is up. A service that failed to
	// start keeps its bus and raises nothing on it, so this domain has to
	// report what it otherwise leaves to the engine.
	Running() bool
	// Healthy returns the last health the service announced. It starts
	// before this domain, so what it announced until then was not heard.
	Healthy() bool
}

// engineRuns reports whether an alarm engine answers for the sources this
// domain leaves to it.
func (s *Service) engineRuns() bool {
	return s.alarmBus != nil && (s.alarmStatus == nil || s.alarmStatus.Running())
}

// Name implements the north-bridge service lifecycle.
func (s *Service) Name() string { return "security" }

// Bus exposes the domain's event bus for north-bound adapters.
func (s *Service) Bus() *events.Bus { return s.bus }

// Start loads the fault ledger, builds the classification index and
// subscribes to the alarm and central buses.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = true
	s.mu.Unlock()

	if err := s.loadFaults(ctx, ""); err != nil {
		// A failed ledger load degrades the fault plane but must not
		// prevent hazard reporting: the classes matter more.
		s.log.Error("security: load fault ledger", "error", err)
	}
	if err := s.RebuildIndex(ctx); err != nil {
		// A failed index build leaves the domain reporting nothing until
		// the next central attaches and rebuilds it. That is a
		// degradation; refusing to start would make an observability
		// plane able to keep the whole daemon down, which it must not be.
		s.log.Error("security: build classification index", "error", err)
	}
	s.subscribeAlarm()
	for _, u := range s.reg.List() {
		s.attachUnit(u)
	}
	s.startRetention()
	// Announce the restored state. Without this the MQTT plane — which
	// starts earlier and only reconciles on a bus event — wrote an empty
	// snapshot as retained truth: `state: ok`, `problem: OFF`, no class
	// discovery at all, while REST reported the standing faults restored
	// from SQLite in the same instant. A re-raise of an already standing
	// fault is deliberately silent, so nothing corrected it afterwards
	// and the wrong retained value could stand for months.
	s.publishState(s.Snapshot())
	s.log.Info("security service started",
		"duress_visibility", s.settings.DuressVisibility.String())
	return nil
}

// Stop drops every subscription.
func (s *Service) Stop(_ context.Context) error {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = false
	unsubs := s.unsubs
	s.unsubs = nil
	perCentral := s.centralUnsubs
	s.centralUnsubs = map[string][]func(){}
	retention := s.retention
	s.retention = nil
	s.mu.Unlock()
	if retention != nil {
		retention.Stop()
	}

	for _, u := range unsubs {
		u()
	}
	for _, list := range perCentral {
		for _, u := range list {
			u()
		}
	}
	return nil
}

// AttachCentral subscribes a runtime-adopted central.
//
// It restores the central's standing faults from the ledger before the
// index rebuild. After [Service.DetachCentralForRestart] the rows are
// still open but no longer in the aggregate; without the reload the
// rebuild's reconcile would find no standing fault for a still-active
// source, the ledger would answer the raise as already standing, and the
// fault would stay invisible to every surface while its row stayed open.
// After a removal the central has no open rows, so the reload is a no-op.
func (s *Service) AttachCentral(name string) {
	s.mu.Lock()
	started := s.started
	s.mu.Unlock()
	if !started {
		return
	}
	if u, ok := s.reg.Get(name); ok {
		s.attachUnit(u)
		if err := s.loadFaults(context.Background(), name); err != nil {
			s.log.Error("security: load fault ledger of attached central", "central", name, "error", err)
		}
		// A newly adopted central brings data points the index has not
		// seen; rebuilding is cheaper than reasoning about the delta.
		if err := s.RebuildIndex(context.Background()); err != nil {
			s.log.Error("security: rebuild index after attach", "central", name, "error", err)
		}
	}
}

// DetachCentral drops a removed central's subscriptions and every trace
// of it from the aggregate, and closes its open faults in the ledger.
//
// The teardown is the load-bearing half: without it a detached central
// leaves ghost sources behind that pin their class permanently active,
// so `smoke` would stay on for a CCU that is no longer configured.
func (s *Service) DetachCentral(name string) {
	s.detachCentral(name, false)
}

// DetachCentralForRestart is [Service.DetachCentral] for a central that
// comes straight back under the same name: it drops the subscriptions and
// the aggregate's view of the central, but leaves its open faults standing
// in the ledger.
//
// Closing them would turn a restart into a removal for the fault plane:
// the re-adopted central's reconcile re-raises every still-active
// condition as a new fault, with a new id, a reset `since`, the operator's
// acknowledgement lost and a fresh "raised" report to every notification
// sink. [Service.AttachCentral] reloads the kept rows instead, and the
// reconcile then closes the ones whose condition ended meanwhile.
func (s *Service) DetachCentralForRestart(name string) {
	s.detachCentral(name, true)
}

// detachCentral is the teardown both detach flavours share; keepLedger
// leaves the central's open faults standing in the ledger.
func (s *Service) detachCentral(name string, keepLedger bool) {
	s.mu.Lock()
	list := s.centralUnsubs[name]
	delete(s.centralUnsubs, name)
	s.agg.dropCentral(name)
	snap := s.agg.snapshot()
	s.mu.Unlock()

	for _, u := range list {
		u()
	}
	if !keepLedger {
		if _, err := s.stores.Faults.ClearByCentral(context.Background(), name, nowMS(time.Now())); err != nil {
			s.log.Error("security: clear faults of detached central", "central", name, "error", err)
		}
	}
	s.publishState(snap)
}

// Snapshot returns the coherent domain state.
func (s *Service) Snapshot() security.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agg.snapshot()
}

// DuressVisibility reports the configured covert-trigger policy, so a
// north-bound adapter can honour it without re-reading config.
func (s *Service) DuressVisibility() hmenum.DuressVisibility {
	return s.settings.DuressVisibility
}

// startRetention prunes cleared faults on a daily cycle.
//
// The ledger had none, unlike every comparable table in the daemon.
// faultID embeds the open time, so each raise/clear cycle writes a new
// permanent row and nothing ever reads a cleared one — on an SD-card
// deployment that grows without bound and without an operator switch.
//
// The window is the alarm journal's, because the two answer the same
// question about the same installation and a second knob would only be
// a second thing to get wrong.
//
//nolint:contextcheck // periodic retention has no caller ctx; it runs on the service lifetime
func (s *Service) startRetention() {
	if s.settings.RetentionDays <= 0 {
		return
	}
	maxAge := time.Duration(s.settings.RetentionDays) * 24 * time.Hour
	var chain func()
	chain = func() {
		t := time.AfterFunc(24*time.Hour, func() {
			cutoff := time.Now().Add(-maxAge).UnixMilli()
			if n, err := s.stores.Faults.PurgeClearedBefore(context.Background(), cutoff); err != nil {
				s.log.Error("security fault retention failed", "error", err)
			} else if n > 0 {
				s.log.Info("security fault retention", "deleted", n)
			}
			s.mu.Lock()
			started := s.started
			s.mu.Unlock()
			if started {
				chain()
			}
		})
		s.mu.Lock()
		s.retention = t
		s.mu.Unlock()
	}
	chain()
}

// loadFaults restores the standing fault set of one central, or of every
// central when centralName is empty.
func (s *Service) loadFaults(ctx context.Context, centralName string) error {
	rows, err := s.stores.Faults.ListOpen(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range rows {
		if centralName != "" && rows[i].CentralName != centralName {
			continue
		}
		f := faultFromRow(rows[i])
		s.agg.faults[f.ID] = &f
	}
	return nil
}

// publishState announces a folded severity change.
func (s *Service) publishState(snap security.Snapshot) {
	var active []hmenum.SecurityClass
	// In the order the classes are declared, so two announcements of the
	// same state carry the same list.
	for _, c := range hmenum.SecurityClasses() {
		if snap.Classes[c].Active {
			active = append(active, c)
		}
	}
	s.bus.Publish(hmevent.SecurityStateChangedEvent{
		Base:          hmevent.NewBaseAt(time.Now()),
		To:            snap.Severity,
		ActiveClasses: active,
		OpenFaults:    len(snap.Faults),
	})
}

// faultFromRow projects a stored fault onto the domain shape.
func faultFromRow(row sqlitestore.SecurityFault) security.Fault {
	ref := hmevent.NewSecuritySourceRef(row.CentralName, row.InterfaceID, row.ChannelAddress, row.Parameter)
	ref.Name = row.Name
	ref.Class = hmenum.SecurityClass(row.Class)
	return security.Fault{
		ID:               row.ID,
		Class:            hmenum.SecurityClass(row.Class),
		Reason:           hmenum.SecurityFaultReason(row.Reason),
		Severity:         hmenum.SecuritySeverity(row.Severity),
		Source:           ref,
		SinceMS:          row.SinceMS,
		AcknowledgedAtMS: row.AcknowledgedAt,
		AcknowledgedBy:   row.AcknowledgedBy,
	}
}
