// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package webhook implements the outbound webhook bridge: a north-bound
// adapter that subscribes to every registered central's event bus and POSTs
// a signed, versioned JSON payload to an operator-configured endpoint. The
// subscribed surface is data-point, system-status and incident events plus
// the alarm and security planes — twelve event types in all.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"path"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/httpx"
	"github.com/SukramJ/openccu-loom/internal/wiring"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// schemaVersion tags every payload so receivers can branch on shape.
const schemaVersion = "openccu-loom.webhook/v1"

// queueCapacity bounds each of the two delivery queues. A full queue drops
// its oldest pending delivery so a slow/unreachable endpoint never blocks the
// event bus (handlers must return fast — see internal/central/events).
const queueCapacity = 256

// defaultBackoff is the jittered exponential retry schedule applied after a
// failed POST. Length is the number of retries after the first attempt.
var defaultBackoff = []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second}

// Outbound is the outbound webhook bridge.Service. It is constructed once at
// daemon boot; Start subscribes per central and spawns the delivery worker,
// Stop unsubscribes and drains.
type Outbound struct {
	reg    *central.Registry
	cfg    config.NorthWebhook
	logger *slog.Logger
	client *http.Client

	// backoff is an injectable seam for tests.
	backoff []time.Duration

	eventAllow   map[string]struct{} // empty => all event types
	centralAllow map[string]struct{} // empty => all centrals

	// alarmBus is the daemon-level alarm event bus (nil until wired via
	// SetAlarmBuses). It is separate from the per-central buses because
	// alarm zones are daemon-level, not central-scoped. covertAlarmBus is
	// its counterpart for hidden incidents.
	alarmBus       *events.Bus
	covertAlarmBus *events.Bus
	// securityBus is the Security & Safety domain bus (nil until wired
	// via SetSecurityBus). Independent of alarmBus: the domain reports
	// with or without an alarm engine.
	securityBus *events.Bus

	mu      sync.Mutex
	started bool
	// unsubs holds the daemon-level plane subscriptions (alarm, security).
	// The per-central ones are the registry observer's, torn down through
	// removeObserver.
	unsubs []func()
	// removeObserver detaches the registry observer Start installed, and with
	// it every per-central subscription — including the centrals adopted
	// while the bridge was running.
	removeObserver func()
	// queue holds the ordinary deliveries, urgent the reports of the alarm
	// and security planes. The worker empties urgent first, and neither can
	// push the other's deliveries out: values arrive in any number, and an
	// alarm must not be the oldest entry they displace.
	queue   chan delivery
	urgent  chan delivery
	baseCtx context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	dropped atomic.Int64 // deliveries discarded because the queue was full
	failed  atomic.Int64 // deliveries the endpoint refused or that exhausted all retries
}

// delivery is one pending POST: the event tag (for the X-OpenCCU-Event
// header) and the fully-marshalled, sign-ready body.
type delivery struct {
	event string
	body  []byte
}

// Option customises an Outbound at construction (used by tests).
type Option func(*Outbound)

// WithHTTPClient overrides the HTTP client (e.g. with a fake RoundTripper).
func WithHTTPClient(c *http.Client) Option { return func(o *Outbound) { o.client = c } }

// WithBackoff overrides the retry schedule (tests use near-zero delays).
func WithBackoff(b []time.Duration) Option { return func(o *Outbound) { o.backoff = b } }

// NewOutbound builds the bridge from reg and cfg. It does not start any
// goroutine — call Start for that.
func NewOutbound(reg *central.Registry, cfg config.NorthWebhook, logger *slog.Logger, opts ...Option) *Outbound {
	if logger == nil {
		logger = slog.Default()
	}
	o := &Outbound{
		reg:          reg,
		cfg:          cfg,
		logger:       logger,
		client:       httpx.NewClient(cfg.Timeout()),
		backoff:      defaultBackoff,
		eventAllow:   toSet(cfg.Events),
		centralAllow: toSet(cfg.Centrals),
	}
	for _, opt := range opts {
		opt(o)
	}
	o.client = httpx.WithoutRedirects(o.client)
	return o
}

// SetAlarmBuses wires the daemon-level alarm event buses so the bridge
// also forwards alarm-panel events (state, trigger, notification, journal,
// health, reminder, duress) under their EventType strings through the existing
// allow-list (notes/concepts/alarm-concept.md §13.4). Must be called before Start;
// a nil bus leaves its half of the alarm plane unwired.
//
// covert carries the events of a silent panic that the visibility setting
// hides on site. The webhook delivers them like any other: it reports to
// whoever the operator chose, not to the people in the room. Both buses
// are handed over in one call so that neither can be forgotten.
func (o *Outbound) SetAlarmBuses(bus, covert *events.Bus) {
	o.mu.Lock()
	o.alarmBus = bus
	o.covertAlarmBus = covert
	o.mu.Unlock()
}

// SetSecurityBus wires the Security & Safety domain bus so the bridge
// forwards the rendered reports and the fault transitions. Must be
// called before Start; a nil bus leaves the plane unwired.
//
// This is the plane a messenger integration subscribes to when it wants
// the sentence rather than the raw facts: the notification payload
// carries subject and message alongside the machine facets.
func (o *Outbound) SetSecurityBus(bus *events.Bus) {
	o.mu.Lock()
	o.securityBus = bus
	o.mu.Unlock()
}

// Name implements bridge.Service.
func (o *Outbound) Name() string { return "webhook-outbound" }

// Start subscribes one handler set per allowed central — those registered now
// and every one adopted later — and spawns the delivery worker. It is a no-op
// (returns nil) when the bridge is disabled, has no URL, or is already started
// — so the daemon can always register it.
func (o *Outbound) Start(_ context.Context) error {
	o.mu.Lock()
	if o.started || !o.cfg.Enabled || o.cfg.URL == "" || o.reg == nil {
		o.mu.Unlock()
		return nil
	}
	o.baseCtx, o.cancel = context.WithCancel(context.Background())
	o.queue = make(chan delivery, queueCapacity)
	o.urgent = make(chan delivery, queueCapacity)
	o.wg.Add(1)
	// Pass the channels explicitly so the worker never reads the fields —
	// Stop nils them under the mutex, which would otherwise race it.
	go o.worker(o.queue, o.urgent)

	if o.securityBus != nil {
		o.subscribeSecurity(o.securityBus)
	}
	if o.alarmBus != nil {
		o.subscribeAlarm(o.alarmBus)
	}
	if o.covertAlarmBus != nil {
		o.subscribeCovertAlarm(o.covertAlarmBus)
	}
	// AttachCentral refuses to subscribe until the bridge reports started, so
	// the flag has to be set before the observer replays over the centrals
	// already registered.
	o.started = true
	alarmWired := o.alarmBus != nil
	o.mu.Unlock()

	// The observer is registered without o.mu held: AttachCentral takes the
	// same mutex for every central it wires.
	var centrals atomic.Int64
	remove := o.reg.OnRegisterDeclared(wiring.Seam{
		Name:         "webhook.outbound",
		Collaborator: "*webhook.Outbound",
		Phase:        wiring.PhasePerCentral,
		Why:          "no outbound webhook is ever sent for the central, and the operator's endpoint stays silent with nothing on this side reporting a failure",
	}, func(u *central.Unit) func() {
		unwire := o.AttachCentral(u)
		if unwire != nil {
			centrals.Add(1)
		}
		return unwire
	})
	o.mu.Lock()
	o.removeObserver = remove
	o.mu.Unlock()

	o.logger.Info("webhook.outbound.started",
		slog.String("url", config.URLOrigin(o.cfg.URL)),
		slog.Int64("centrals", centrals.Load()),
		slog.Bool("alarm", alarmWired))
	return nil
}

// centralSubscriptions attaches the three per-central handlers and returns
// their unsubscribe funcs without recording them, so a caller that owns the
// teardown (the live-adopt path) can detach exactly what it attached.
func (o *Outbound) centralSubscriptions(bus *events.Bus, name string) []func() {
	return []func(){
		bus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
			o.onDataPoint(name, e)
		}),
		bus.Subscribe(func(e hmevent.SystemStatusChangedEvent) {
			o.onSystemStatus(name, e)
		}),
		bus.Subscribe(func(e hmevent.IncidentRecordedEvent) {
			o.onIncident(name, e)
		}),
	}
}

// AttachCentral subscribes one central and returns the detach. It is the
// observer the registry runs per central. It returns nil when the bridge is
// not running, the central carries no bus, or the central is outside the
// configured allow-list.
//
// Start used to walk the registry as it stood at boot, so a CCU adopted at
// runtime delivered no webhook at all — not for its data points, not for its
// status changes, not for its reliability incidents — until a daemon restart
// turned it into a boot-time central. Nothing failed and nothing logged.
func (o *Outbound) AttachCentral(u *central.Unit) func() {
	if o == nil || u == nil || u.EventBus == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.started {
		return nil
	}
	name := u.Name()
	if !o.centralAllowed(name) {
		return nil
	}
	unsubs := o.centralSubscriptions(u.EventBus, name)
	return func() {
		for _, unsub := range unsubs {
			unsub()
		}
	}
}

// subscribeAlarm attaches the alarm-plane handlers to the daemon-level
// alarm bus. Zones are daemon-level, so there is one shared bus (no
// per-central fan-out). Hidden journal entries (duress) never emit an
// AlarmJournalAppendedEvent — the journal facade suppresses it — so the
// journal handler forwards only visible entries; the silent duress
// alarm rides its own AlarmDuressEvent (notes/concepts/alarm-concept.md §11, §13.4).
func (o *Outbound) subscribeAlarm(bus *events.Bus) {
	o.unsubs = append(
		o.unsubs,
		bus.Subscribe(o.onAlarmStateChanged),
		bus.Subscribe(o.onAlarmTriggered),
		bus.Subscribe(o.onAlarmNotification),
		bus.Subscribe(o.onAlarmJournalAppended),
		bus.Subscribe(o.onAlarmHealthChanged),
		bus.Subscribe(o.onAlarmReminder),
		bus.Subscribe(o.onAlarmDuress),
	)
}

// subscribeCovertAlarm attaches the handlers for the three event types an
// alarm service publishes about a hidden incident. The payload is the
// ordinary one; the negative incident id is the only difference.
func (o *Outbound) subscribeCovertAlarm(bus *events.Bus) {
	o.unsubs = append(
		o.unsubs,
		bus.Subscribe(o.onAlarmStateChanged),
		bus.Subscribe(o.onAlarmTriggered),
		bus.Subscribe(o.onAlarmNotification),
	)
}

// subscribeSecurity wires the Security & Safety reports.
//
// Only the two reporting events are forwarded, not the aggregate
// changes: a webhook consumer wants "something happened, here is what",
// and a class flag flipping is already implied by the report that
// accompanies it.
func (o *Outbound) subscribeSecurity(bus *events.Bus) {
	o.unsubs = append(
		o.unsubs,
		bus.Subscribe(o.onSecurityNotification),
		bus.Subscribe(o.onSecurityFaultChanged),
	)
}

// onSecurityNotification forwards a rendered report.
func (o *Outbound) onSecurityNotification(e hmevent.SecurityNotificationEvent) {
	o.enqueueAlarm(string(hmevent.EventTypeSecurityNotification), alarmPayload{
		ZoneID: e.ZoneID, ZoneName: e.ZoneName, Mode: string(e.Mode),
		IncidentID: e.IncidentID, Class: string(e.Class), Cause: string(e.Verb),
		Subject: e.Subject, Message: e.Message, Severity: string(e.Severity),
		I18nKey: e.I18nKey, Args: e.Args, Link: e.Link,
		Sources: alarmSources(e.Sources),
	})
}

// onSecurityFaultChanged forwards a fault opening, clearing or being
// acknowledged.
//
// An acknowledgement is its own verb, not a repeat of the raise. The
// domain publishes it with Open still true — the condition is unchanged,
// the operator has merely stopped needing to be told — so a verb derived
// from Open alone would deliver a body indistinguishable from the
// original raise and make a messenger integration re-announce the fault
// because somebody pressed acknowledge. Acknowledged rides along as an
// explicit flag as well, so a consumer that branches on the verb and one
// that branches on the flag both work; this mirrors the WebSocket
// broadcast, which carries open and acknowledged side by side.
//
// FaultID is the identity: two `raised` bodies for one class are either
// the same standing fault reported twice or two independent faults, and
// nothing else in the payload tells them apart.
func (o *Outbound) onSecurityFaultChanged(e hmevent.SecurityFaultChangedEvent) {
	verb := "cleared"
	switch {
	case e.Acknowledged:
		verb = "acknowledged"
	case e.Open:
		verb = "raised"
	}
	openCount := e.OpenCount
	o.enqueueAlarm(string(hmevent.EventTypeSecurityFaultChanged), alarmPayload{
		FaultID: e.FaultID, Class: string(e.Class), Cause: verb,
		Severity: string(e.Severity), Note: string(e.Reason),
		Acknowledged: e.Acknowledged, OpenCount: &openCount,
		Sources: alarmSources([]hmevent.SecuritySourceRef{e.Source}),
	})
}

// Stop unsubscribes every handler, stops the worker and waits for the
// in-flight delivery to finish. Idempotent.
func (o *Outbound) Stop(_ context.Context) error {
	o.mu.Lock()
	if !o.started {
		o.mu.Unlock()
		return nil
	}
	unsubs := o.unsubs
	o.unsubs = nil
	removeObserver := o.removeObserver
	o.removeObserver = nil
	o.started = false
	cancel := o.cancel
	queue, urgent := o.queue, o.urgent
	o.queue, o.urgent = nil, nil
	o.mu.Unlock()

	// Outside the mutex: the observer's unwires are plain unsubscribes, but
	// the registry runs them under its own wiring lock and AttachCentral
	// takes o.mu.
	if removeObserver != nil {
		removeObserver()
	}
	for _, u := range unsubs {
		u()
	}
	// Cancel in-flight HTTP, then close the queues so the worker drains and
	// exits. Order matters: cancel unblocks a slow POST; close ends the loop.
	if cancel != nil {
		cancel()
	}
	if queue != nil {
		close(queue)
		close(urgent)
	}
	o.wg.Wait()
	return nil
}

// Dropped returns the number of deliveries discarded due to a full queue.
func (o *Outbound) Dropped() int64 { return o.dropped.Load() }

// Failed returns the number of deliveries the endpoint refused or that exhausted all retries.
func (o *Outbound) Failed() int64 { return o.failed.Load() }

// ---- event handlers (run on the bus goroutine — must not block) ----

// deviceReleased reports whether a device may reach outbound consumers.
//
// A device the onboarding wizard has not released yet is materialised and
// reporting values, so its events flow on the bus exactly like any
// other's. Forwarding them would hand a downstream system a device the
// operator has not finished naming — the same leak the MQTT and Matter
// gates close, on the one plane that carries raw values rather than a
// device model.
//
// An unknown central or a coordinator-less unit releases: this gate
// withholds only what it can positively identify as held.
func (o *Outbound) deviceReleased(centralName, interfaceID, channelAddress string) bool {
	if o.reg == nil {
		return true
	}
	u, ok := o.reg.Get(centralName)
	if !ok || u == nil || u.Devices == nil {
		return true
	}
	// The event carries a CHANNEL address; the hold is on the device.
	return u.Devices.IsReleased(
		hmtypes.ParseWireInterfaceID(interfaceID),
		hmtypes.DeviceAddress(channelAddress),
	)
}

func (o *Outbound) onDataPoint(centralName string, e hmevent.DataPointValueChangedEvent) {
	if !o.eventAllowed(string(hmevent.EventTypeDataPointValueChanged)) {
		return
	}
	if !o.parameterAllowed(e.Key.Parameter) {
		return
	}
	if !o.deviceReleased(centralName, e.Key.InterfaceID, e.Key.ChannelAddress) {
		return
	}
	env := envelope{
		Schema:    schemaVersion,
		Event:     string(hmevent.EventTypeDataPointValueChanged),
		Central:   centralName,
		Interface: e.Key.InterfaceID,
		Address:   e.Key.ChannelAddress,
		Parameter: e.Key.Parameter,
		Value:     marshalValue(e.NewValue.Unwrap()),
		TS:        time.Now().UTC().Format(time.RFC3339),
	}
	if !e.OldValue.IsNone() {
		env.Previous = marshalValue(e.OldValue.Unwrap())
	}
	o.enqueue(env)
}

func (o *Outbound) onSystemStatus(centralName string, e hmevent.SystemStatusChangedEvent) {
	if !o.eventAllowed(string(hmevent.EventTypeSystemStatusChanged)) {
		return
	}
	healthy := e.Healthy
	env := envelope{
		Schema:    schemaVersion,
		Event:     string(hmevent.EventTypeSystemStatusChanged),
		Central:   centralName,
		Interface: e.InterfaceID,
		Component: e.Component,
		Healthy:   &healthy,
		Reason:    e.Reason,
		TS:        time.Now().UTC().Format(time.RFC3339),
	}
	o.enqueue(env)
}

func (o *Outbound) onIncident(centralName string, e hmevent.IncidentRecordedEvent) {
	if !o.eventAllowed(string(hmevent.EventTypeIncidentRecorded)) {
		return
	}
	env := envelope{
		Schema:       schemaVersion,
		Event:        string(hmevent.EventTypeIncidentRecorded),
		Central:      centralName,
		Interface:    e.InterfaceID,
		IncidentType: string(e.IncidentType),
		Severity:     string(e.Severity),
		Message:      e.Message,
		Details:      e.Details,
		Code:         e.Code,
		ReportID:     e.ReportID,
		TS:           time.Now().UTC().Format(time.RFC3339),
	}
	o.enqueue(env)
}

// ---- alarm-plane handlers (run on the alarm bus goroutine) ----
//
// Alarm zones are daemon-level, so these carry no `central`. Each event
// forwards under its hmevent EventType string and threads the existing
// event allow-list; the alarm-specific detail rides the nested `alarm`
// object so the flat envelope stays stable for datapoint/system/incident
// receivers.

func (o *Outbound) onAlarmStateChanged(e hmevent.AlarmStateChangedEvent) {
	o.enqueueAlarm(string(hmevent.EventTypeAlarmStateChanged), alarmPayload{
		ZoneID: e.ZoneID, ZoneName: e.ZoneName,
		FromState: string(e.From), ToState: string(e.To),
		Mode: string(e.Mode), ChangedBy: e.ChangedBy, Source: e.Source,
		IncidentID: e.IncidentID,
	})
}

func (o *Outbound) onAlarmTriggered(e hmevent.AlarmTriggeredEvent) {
	o.enqueueAlarm(string(hmevent.EventTypeAlarmTriggered), alarmPayload{
		ZoneID: e.ZoneID, ZoneName: e.ZoneName, IncidentID: e.IncidentID,
		SensorID: e.SensorID, SensorName: e.SensorName,
		Cause: e.Cause, Mode: string(e.Mode),
		Sources: alarmSources(e.Sources),
	})
}

// onAlarmNotification forwards one enrolled notification output's
// fire signal; outputs that opted out of the webhook plane are
// skipped.
func (o *Outbound) onAlarmNotification(e hmevent.AlarmNotificationEvent) {
	if !e.Webhook {
		return
	}
	o.enqueueAlarm(string(hmevent.EventTypeAlarmNotification), alarmPayload{
		ZoneID: e.ZoneID, ZoneName: e.ZoneName, IncidentID: e.IncidentID,
		Mode: string(e.Mode), OutputID: e.OutputID, OutputName: e.OutputName,
		Cause: e.Cause, Sources: alarmSources(e.Sources),
	})
}

func (o *Outbound) onAlarmJournalAppended(e hmevent.AlarmJournalAppendedEvent) {
	o.enqueueAlarm(string(hmevent.EventTypeAlarmJournalAppended), alarmPayload{
		ZoneID: e.ZoneID, EntryID: e.EntryID, Class: string(e.Class),
		JournalEvent: e.Event, ChangedBy: e.Actor, IncidentID: e.IncidentID,
	})
}

func (o *Outbound) onAlarmHealthChanged(e hmevent.AlarmHealthChangedEvent) {
	healthy := e.Healthy
	o.enqueueAlarm(string(hmevent.EventTypeAlarmHealthChanged), alarmPayload{
		Healthy: &healthy, Note: e.Note,
	})
}

func (o *Outbound) onAlarmReminder(e hmevent.AlarmReminderEvent) {
	o.enqueueAlarm(string(hmevent.EventTypeAlarmReminder), alarmPayload{
		ZoneID: e.ZoneID, ZoneName: e.ZoneName, Mode: string(e.Mode),
	})
}

// onAlarmDuress forwards the silent duress fan-out to notification
// targets (webhook is an explicit duress sink per §11). It never touches
// the WebSocket surface, so a screen watcher cannot learn duress fired.
func (o *Outbound) onAlarmDuress(e hmevent.AlarmDuressEvent) {
	o.enqueueAlarm(string(hmevent.EventTypeAlarmDuress), alarmPayload{
		ZoneID: e.ZoneID, ZoneName: e.ZoneName, Verb: e.Verb,
		ChangedBy: e.By, Source: e.Source, IncidentID: e.IncidentID,
	})
}

// enqueueAlarm marshals the alarm detail, wraps it in the versioned
// envelope under the given event type, and enqueues it — subject to the
// same event allow-list as every other event type.
func (o *Outbound) enqueueAlarm(eventType string, pay alarmPayload) {
	if !o.eventAllowed(eventType) {
		return
	}
	detail, err := json.Marshal(pay)
	if err != nil {
		o.logger.Warn("webhook.outbound.alarm_marshal", slog.String("err", err.Error()))
		return
	}
	o.enqueueOn(envelope{
		Schema: schemaVersion,
		Event:  eventType,
		Alarm:  detail,
		TS:     time.Now().UTC().Format(time.RFC3339),
	}, true)
}

// enqueue puts an ordinary delivery on its queue.
func (o *Outbound) enqueue(env envelope) { o.enqueueOn(env, false) }

// enqueueOn marshals env and pushes it onto the ordinary or the urgent queue
// without blocking. On a full queue it drops that queue's oldest pending
// delivery (best-effort) and counts the drop, so the event bus is never
// stalled by a slow endpoint.
func (o *Outbound) enqueueOn(env envelope, urgent bool) {
	body, err := json.Marshal(env)
	if err != nil {
		o.logger.Warn("webhook.outbound.marshal", slog.String("err", err.Error()))
		return
	}
	// Every channel operation happens under o.mu, and Stop clears the fields
	// under the same mutex before it closes the channels. Reading the field
	// under the lock and sending after releasing it would leave exactly the
	// window Stop needs to close the channel underneath the send, which panics
	// the publishing goroutine. All operations here are non-blocking, so
	// holding the mutex across them cannot stall the event bus.
	o.mu.Lock()
	defer o.mu.Unlock()
	q := o.queue
	if urgent {
		q = o.urgent
	}
	if q == nil {
		return
	}
	d := delivery{event: env.Event, body: body}
	select {
	case q <- d:
		return
	default:
	}
	// Queue full: drop the oldest, then enqueue the newest.
	select {
	case oldest := <-q:
		o.countDrop(oldest.event)
	default:
	}
	select {
	case q <- d:
	default:
		o.countDrop(env.Event)
	}
}

// countDrop records one discarded delivery. The first drop is logged at warn
// level because it marks the moment the endpoint stopped keeping up — after
// that the queue usually overflows continuously, so further drops are logged
// at debug to keep a dead receiver from flooding the log. The warning names
// no event, for the reason given at deliver. Callers hold o.mu.
func (o *Outbound) countDrop(event string) {
	if o.dropped.Add(1) == 1 {
		o.logger.Warn("webhook.outbound.queue_overflow",
			slog.Int("capacity", queueCapacity))
	}
	o.logger.Debug("webhook.outbound.dropped", slog.String("event", event))
}

// worker delivers what both queues hold, an urgent delivery before any
// ordinary one. It exits when both channels are closed (Stop) and empty. The
// channels are passed in rather than read from the fields so it never races
// Stop clearing them.
func (o *Outbound) worker(queue, urgent <-chan delivery) {
	defer o.wg.Done()
	for queue != nil || urgent != nil {
		select {
		case d, ok := <-urgent:
			if !ok {
				urgent = nil
				continue
			}
			o.deliver(d)
			continue
		default:
		}
		select {
		case d, ok := <-urgent:
			if !ok {
				urgent = nil
				continue
			}
			o.deliver(d)
		case d, ok := <-queue:
			if !ok {
				queue = nil
				continue
			}
			o.deliver(d)
		}
	}
}

// deliver POSTs one payload, retrying on error/5xx per the backoff schedule.
// Any other refusal ends the attempts at once, because the same request would
// be refused again. A delivery the endpoint did not take increments the failed
// counter and is logged; deliver never panics or blocks indefinitely.
//
// The warning names no event, whichever it was. Some of them must not be
// known on site, a silent panic or a duress code, and a line that left the
// name out for those alone would tell just as much.
func (o *Outbound) deliver(d delivery) {
	attempts := len(o.backoff) + 1
	for attempt := range attempts {
		if attempt > 0 {
			if !o.sleep(o.jitter(o.backoff[attempt-1])) {
				return // bridge stopped mid-backoff
			}
		}
		retry, err := o.post(d)
		if err == nil {
			return
		}
		if !retry || attempt == attempts-1 {
			o.failed.Add(1)
			o.logger.Warn("webhook.outbound.delivery_failed",
				slog.String("reason", err.Error()),
				slog.Int("attempts", attempt+1))
			o.logger.Debug("webhook.outbound.delivery_failed_event", slog.String("event", d.event))
			return
		}
	}
}

// post performs a single signed POST. A nil error means the endpoint took
// the event, which only a 2xx says, not a redirect; retry reports whether another attempt can
// help (transport error or 5xx).
func (o *Outbound) post(d delivery) (retry bool, err error) {
	req, err := http.NewRequestWithContext(o.baseCtx, http.MethodPost, o.cfg.URL, bytes.NewReader(d.body))
	if err != nil {
		return false, httpx.WithoutURL(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-OpenCCU-Event", d.event)
	req.Header.Set("X-OpenCCU-Delivery", uuid.New().String())
	if o.cfg.Secret != "" {
		req.Header.Set("X-OpenCCU-Signature", sign(o.cfg.Secret, d.body))
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return true, httpx.WithoutURL(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode >= 500, fmt.Errorf("endpoint answered %d", resp.StatusCode)
	}
	return false, nil
}

// sleep waits d or until the bridge is stopped; it returns false when the
// bridge was stopped (so the caller abandons the delivery).
func (o *Outbound) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-o.baseCtx.Done():
		return false
	}
}

// jitter applies up to +20% random jitter so retries from many events do not
// align into a thundering herd.
func (o *Outbound) jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	//nolint:gosec // G404: jitter is timing dispersion, not a security primitive — a weak PRNG is correct and intended here.
	return d + time.Duration(rand.Int64N(int64(d)/5+1))
}

// ---- filters ----

func (o *Outbound) eventAllowed(t string) bool {
	if len(o.eventAllow) == 0 {
		return true
	}
	_, ok := o.eventAllow[t]
	return ok
}

func (o *Outbound) centralAllowed(name string) bool {
	if len(o.centralAllow) == 0 {
		return true
	}
	_, ok := o.centralAllow[name]
	return ok
}

// parameterAllowed matches the datapoint parameter name against the
// configured glob. An empty glob (or a malformed pattern) allows everything.
func (o *Outbound) parameterAllowed(param string) bool {
	if o.cfg.ParameterGlob == "" {
		return true
	}
	ok, err := path.Match(o.cfg.ParameterGlob, param)
	if err != nil {
		return true // a bad pattern must not silently drop every event
	}
	return ok
}

// ---- helpers ----

// envelope is the versioned JSON payload. Per-event-type fields are
// omitempty so each event carries only its own set under one schema.
type envelope struct {
	Schema    string          `json:"schema"`
	Event     string          `json:"event"`
	Central   string          `json:"central"`
	Interface string          `json:"interface,omitempty"`
	Address   string          `json:"address,omitempty"`
	Parameter string          `json:"parameter,omitempty"`
	Value     json.RawMessage `json:"value,omitempty"`
	Previous  json.RawMessage `json:"previous,omitempty"`
	Component string          `json:"component,omitempty"`
	Healthy   *bool           `json:"healthy,omitempty"`
	Reason    string          `json:"reason,omitempty"`

	IncidentType string `json:"incident_type,omitempty"`
	Severity     string `json:"severity,omitempty"`
	Message      string `json:"message,omitempty"`
	Details      string `json:"details,omitempty"`
	// Code and ReportID name the diagnosis behind a timeline row and the
	// report that proves it (ADR 0098); absent on a row without one.
	Code     string `json:"code,omitempty"`
	ReportID string `json:"report_id,omitempty"`

	// Alarm carries the alarm-plane detail for the alarm_panel.* event
	// types; absent for every other event.
	Alarm json.RawMessage `json:"alarm,omitempty"`

	TS string `json:"ts"`
}

// alarmPayload is the nested detail of an alarm-plane webhook event. Each
// alarm event populates the subset it carries; omitempty keeps the object
// tight. A duress code's secret is never present — only its identity and
// the verb it accompanied (notes/concepts/alarm-concept.md §16).
type alarmPayload struct {
	ZoneID       string `json:"zone_id,omitempty"`
	ZoneName     string `json:"zone_name,omitempty"`
	FromState    string `json:"from_state,omitempty"`
	ToState      string `json:"to_state,omitempty"`
	Mode         string `json:"mode,omitempty"`
	ChangedBy    string `json:"changed_by,omitempty"`
	Source       string `json:"source,omitempty"`
	IncidentID   int64  `json:"incident_id,omitempty"`
	SensorID     string `json:"sensor_id,omitempty"`
	SensorName   string `json:"sensor_name,omitempty"`
	Cause        string `json:"cause,omitempty"`
	EntryID      int64  `json:"entry_id,omitempty"`
	Class        string `json:"class,omitempty"`
	JournalEvent string `json:"journal_event,omitempty"`
	Verb         string `json:"verb,omitempty"`
	Healthy      *bool  `json:"healthy,omitempty"`
	Note         string `json:"note,omitempty"`
	// OutputID / OutputName identify the enrolled notification output
	// on alarm_panel.notification events.
	OutputID   string `json:"output_id,omitempty"`
	OutputName string `json:"output_name,omitempty"`
	// Sources carries every data point that contributed to the
	// incident. A messenger integration reads this to name what set the
	// alarm off; sensor_id / sensor_name only ever held the first one.
	Sources []alarmSourcePayload `json:"sources,omitempty"`
	// The fields below appear on Security & Safety reports: the rendered
	// sentence plus the catalogue key that lets a consumer re-render it
	// in its own locale.
	Subject  string            `json:"subject,omitempty"`
	Message  string            `json:"message,omitempty"`
	Severity string            `json:"severity,omitempty"`
	I18nKey  string            `json:"i18n_key,omitempty"`
	Args     map[string]string `json:"args,omitempty"`
	Link     string            `json:"link,omitempty"`
	// FaultID identifies the standing fault a fault_changed event is
	// about, so raise, acknowledge and clear can be correlated and two
	// independent faults of one class stay distinguishable.
	FaultID string `json:"fault_id,omitempty"`
	// Acknowledged marks an acknowledgement rather than a state change:
	// the condition still stands. Absent means "not an acknowledgement".
	Acknowledged bool `json:"acknowledged,omitempty"`
	// OpenCount is the standing fault count after the change. A pointer
	// because zero is the meaningful "nothing stands any more" answer a
	// clear delivers, and an omitted field would say it silently — the
	// same reason Healthy is a pointer.
	OpenCount *int `json:"open_count,omitempty"`
}

// alarmSourcePayload is the webhook projection of a contributing data
// point. Field names match the MQTT alarm plane and the REST incident
// shape so one parser serves all three.
type alarmSourcePayload struct {
	Ref            string `json:"ref"`
	Central        string `json:"central,omitempty"`
	InterfaceID    string `json:"interface_id,omitempty"`
	ChannelAddress string `json:"channel_address,omitempty"`
	DeviceAddress  string `json:"device_address,omitempty"`
	Parameter      string `json:"parameter,omitempty"`
	SensorID       string `json:"sensor_id,omitempty"`
	Name           string `json:"name,omitempty"`
	SensorType     string `json:"sensor_type,omitempty"`
	Class          string `json:"class,omitempty"`
	AtMS           int64  `json:"at_ms,omitempty"`
}

// alarmSources projects the domain refs onto the webhook wire shape.
func alarmSources(refs []hmevent.SecuritySourceRef) []alarmSourcePayload {
	if len(refs) == 0 {
		return nil
	}
	out := make([]alarmSourcePayload, 0, len(refs))
	for i := range refs {
		r := &refs[i]
		out = append(out, alarmSourcePayload{
			Ref: r.Ref, Central: r.Central, InterfaceID: r.InterfaceID,
			ChannelAddress: r.ChannelAddress, DeviceAddress: r.DeviceAddress,
			Parameter: r.Parameter, SensorID: r.SensorID, Name: r.Name,
			SensorType: string(r.SensorType), Class: string(r.Class), AtMS: r.AtMS,
		})
	}
	return out
}

// marshalValue JSON-encodes a datapoint value. A marshal error (should not
// happen for the scalar/list union ParamValue.Unwrap returns) yields a JSON
// null so the field is still present and well-formed.
func marshalValue(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

// sign computes the lowercase-hex HMAC-SHA256 of body under secret, prefixed
// "sha256=" — the GitHub-webhook convention receivers already know.
func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// toSet builds a lookup set from a slice; nil/empty yields an empty set
// (interpreted as "allow all" by the callers).
func toSet(ss []string) map[string]struct{} {
	if len(ss) == 0 {
		return map[string]struct{}{}
	}
	m := make(map[string]struct{}, len(ss))
	for _, s := range ss {
		m[s] = struct{}{}
	}
	return m
}
