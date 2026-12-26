// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"sukramj.dev/go-hmrpc/ccu"
	"sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// Catalogue placeholders the recorder can fill. A code declares the ones
// its texts use; the recorder supplies only those, and only when it knows
// the value.
const (
	phCentral        = "central"
	phHost           = "host"
	phInterfaceID    = "interface_id"
	phPort           = "port"
	phAdvertisedHost = "advertised_host"
	phCCUErrorCode   = "ccu_error_code"
	phCCUErrorMsg    = "ccu_error_message"
	phMethod         = "method"
)

// Topology is what a bring-up generation knows about how a central's
// interfaces reach the daemon back. Every generation reports it once,
// before it registers; it starts the interfaces' records afresh.
type Topology struct {
	// Host is the central's configured host.
	Host string
	// AdvertisedHost is the callback host the daemon resolved for this
	// central; "" when it could not be determined. Nil when the central
	// needs no callback host (an openccu-lite box streams its events).
	AdvertisedHost *string
	// Interfaces lists every configured interface of the central.
	Interfaces []InterfaceTopology
}

// InterfaceTopology is one interface's callback path.
type InterfaceTopology struct {
	// ID is the central-scoped interface id (`<central>-<interface>`).
	ID string
	// ListenerBound reports whether the callback listener this interface
	// needs is bound; true for an interface that needs none.
	ListenerBound bool
	// Port is the port of the listener this interface needs; zero when it
	// needs none.
	Port int
	// Transport is how the daemon reaches the interface: `xmlrpc`,
	// `binrpc` or `occulited`.
	Transport string
}

// ifaceSignals is the part of an interface's signal record that the
// interface's own events move.
type ifaceSignals struct {
	failure       FailureReason
	init          *InitOutcome
	listenerBound bool
	port          int
	ccuError      *CCUError
	stopped       bool
	// retryExhausted is the method of the newest call that failed on its
	// last allowed attempt, until a call of that method succeeds.
	retryExhausted string
	// pongPending counts consecutive overdue PONGs as the connection
	// reports them. Each miss alone is noise (an interface process queues
	// a PONG behind its event backlog); it becomes the record's
	// pong_missed only when the connection itself gives up on the
	// registration for missed PONGs.
	pongPending int
	pongMissed  int
	// unaskedNotOwed counts the PONGs under the interface's own id that
	// answered no owed ping since it last registered: the trace of a
	// second client pinging under the same id.
	unaskedNotOwed int
}

// Recorder keeps the signal records of one central's interfaces, derives
// its diagnoses and publishes every change as a
// [hmevent.DiagnosisChangedEvent] on the central's bus. It is safe for
// concurrent use; its observers run on the connection watcher's goroutine,
// the bus and the callback handlers.
type Recorder struct {
	central string
	bus     *events.Bus
	cat     *Catalog
	now     func() time.Time
	unsub   func()

	// mu guards everything below and is held across the publish, so the
	// changes of one central reach the bus in the order they were derived.
	mu             sync.Mutex
	closed         bool
	host           string
	advertisedHost *string
	marker         *ReGaMarker
	ifaces         map[string]*ifaceSignals
	open           map[string]hmevent.Diagnosis
	// topology is the configured interfaces of the current generation.
	topology []InterfaceTopology
	// windowStart is when the current generation started: a report's
	// window opens there.
	windowStart time.Time
	// everReady records whether an interface of the central has ever
	// registered: a diagnosis before that is a start-up failure.
	everReady bool
	// reportWindows are the pinned reports awaiting their re-cut.
	reportWindows map[string]reportWindow

	// sink keeps the reports the recorder cuts on its own; nil cuts none.
	sink ReportSink
	// capture is the rolling record; it has its own lock.
	capture *capture
	// commands is the write-outcome ring; it has its own lock.
	commands *commandRing
	// devices reads a write target's flags from the device model; nil
	// records the writes without them.
	devices DeviceLookup
	// history is the device history; it has its own lock.
	history *deviceHistory
	// unsubs end the bus subscriptions of the write-outcome ring and the
	// device history.
	unsubs []func()
	// retryPending is whether an interface holds a retry-exhausted method,
	// kept beside mu so the per-call success path takes no lock in the
	// common case. Written under mu.
	retryPending atomic.Bool
}

// Option configures a [Recorder].
type Option func(*Recorder)

// WithReportSink makes the recorder cut a report whenever a diagnosis
// opens and re-cut it when the diagnosis clears, handing both to sink.
func WithReportSink(sink ReportSink) Option {
	return func(r *Recorder) { r.sink = sink }
}

// WithDeviceLookup gives the write-outcome ring the central's device
// model, so each write keeps its target's flags.
func WithDeviceLookup(lookup DeviceLookup) Option {
	return func(r *Recorder) { r.devices = lookup }
}

// NewRecorder returns the recorder of one central. It reads the liveness
// outcomes from bus and publishes its changes there. A nil catalogue or
// bus yields a recorder that records nothing.
func NewRecorder(central string, bus *events.Bus, cat *Catalog, opts ...Option) *Recorder {
	r := &Recorder{
		central:       central,
		bus:           bus,
		cat:           cat,
		now:           time.Now,
		ifaces:        map[string]*ifaceSignals{},
		open:          map[string]hmevent.Diagnosis{},
		reportWindows: map[string]reportWindow{},
		capture:       newCapture(),
		commands:      newCommandRing(),
		history:       newDeviceHistory(),
	}
	for _, o := range opts {
		o(r)
	}
	if bus != nil && cat != nil {
		r.unsub = bus.Subscribe(func(e hmevent.CentralLivenessProbedEvent) {
			if e.CentralName == central {
				r.observeLiveness(e.Outcome)
			}
		})
		r.unsubs = r.subscribeCommands(bus)
		r.unsubs = append(r.unsubs, r.subscribeHistory(bus)...)
	}
	return r
}

// subscribeCommands follows what happens to a write after the CCU answered
// it: the event that settles its optimistic value, the rollback when none
// came, and the device flags that explain it. The bus is the central's
// own, so every event is this central's.
func (r *Recorder) subscribeCommands(bus *events.Bus) []func() {
	ring := r.commands
	return []func(){
		bus.Subscribe(func(e hmevent.DataPointOptimisticSettledEvent) {
			ring.settle(e.Key, e.Matched, r.now())
		}),
		bus.Subscribe(func(e hmevent.DataPointOptimisticRolledBackEvent) {
			ring.rollback(e.Key, e.Reason)
		}),
		bus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
			p := hmenum.Parameter(e.Key.Parameter)
			if p != hmenum.ParameterUnreach && p != hmenum.ParameterConfigPending {
				return
			}
			dev, ch := splitAddress(e.Key.ChannelAddress)
			if ch == nil || *ch != 0 {
				return
			}
			if b, ok := e.NewValue.Unwrap().(bool); ok && b {
				ring.flagRose(e.Key.InterfaceID, dev, p, r.now())
			}
		}),
	}
}

// ObserveWrite records one south-bound write in the central's
// write-outcome ring.
func (r *Recorder) ObserveWrite(w Write) {
	if r == nil || r.commands == nil {
		return
	}
	e, ok := entryOf(&w)
	if !ok {
		return
	}
	r.commands.add(e, r.devices)
}

// active reports whether the recorder records anything.
func (r *Recorder) active() bool { return r != nil && r.bus != nil && r.cat != nil }

// ObserveTopology starts the interfaces' records afresh for a new bring-up
// generation of the central.
func (r *Recorder) ObserveTopology(t Topology) {
	if !r.active() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.host = t.Host
	r.advertisedHost = t.AdvertisedHost
	r.topology = slices.Clone(t.Interfaces)
	r.windowStart = r.now()
	r.capture.step(timelineEntry{at: r.windowStart, name: "bring-up generation started", result: "ok"})
	r.ifaces = make(map[string]*ifaceSignals, len(t.Interfaces))
	for _, it := range t.Interfaces {
		r.ifaces[it.ID] = &ifaceSignals{failure: FailureNone, listenerBound: it.ListenerBound, port: it.Port}
	}
	r.reclassifyLocked()
}

// ObserveConnection maps one event of the central's connection onto the
// record of interfaceID, the central-scoped id of the interface the event
// names ("" for an event about the whole connection).
func (r *Recorder) ObserveConnection(interfaceID string, ev ccu.Event) {
	if !r.active() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ifaces[interfaceID]
	if s == nil {
		// An interface outside the topology (an openccu-lite box added one)
		// is not diagnosed: its callback path was never reported.
		return
	}
	r.recordEvent(interfaceID, ev)
	if !applyEvent(s, ev) {
		return
	}
	r.reclassifyLocked()
}

// observeCallOK clears the retry-exhausted method of interfaceID once a
// call of that method succeeds there.
func (r *Recorder) observeCallOK(interfaceID, method string) {
	if !r.retryPending.Load() || !r.active() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ifaces[interfaceID]
	if s == nil || s.retryExhausted == "" || s.retryExhausted != method {
		return
	}
	s.retryExhausted = ""
	r.reclassifyLocked()
}

// applyEvent moves s by one connection event and reports whether it moved.
func applyEvent(s *ifaceSignals, ev ccu.Event) bool {
	before := *s
	switch e := ev.(type) {
	case ccu.StateChanged:
		applyState(s, e)
	case ccu.ConnectionLost:
		applyCause(s, e.Cause, e.Err)
	case ccu.RecoveryAttempted:
		if e.Err != nil {
			s.failure = failureReasonOf(e.Err)
		}
	case ccu.RecoveryFailed:
		s.failure = FailureExhausted
	case ccu.RetryExhausted:
		if e.Method != "" {
			s.retryExhausted = e.Method
		}
	case ccu.PongMissed:
		s.pongPending = e.Missed
	case ccu.PongReceived:
		// A PONG that arrives proves the callback path, whatever it answers.
		s.pongPending, s.pongMissed = 0, 0
	case ccu.PongUnasked:
		// Another client's PONG is normal: the interface process sends every
		// client's PONG to every registered client. Only one under the own
		// id that no ping owed points at a second client under that id.
		if e.Kind == ccu.UnaskedNotOwed {
			s.unaskedNotOwed++
		}
	case ccu.CircuitChanged:
		switch e.To {
		case reliability.StateOpen:
			s.failure = FailureCircuitBreaker
		case reliability.StateClosed:
			if s.failure == FailureCircuitBreaker {
				s.failure = FailureNone
			}
		case reliability.StateHalfOpen:
			// A probe in flight decides nothing yet.
		}
	default:
		return false
	}
	return !sameSignals(&before, s)
}

// applyState maps a state transition of one interface.
func applyState(s *ifaceSignals, e ccu.StateChanged) {
	switch e.To {
	case ccu.StateConnected:
		accepted := InitAccepted
		s.init = &accepted
		s.failure = FailureNone
		// A new registration ends a CCU error report: the CCU reports
		// errors as one-off callbacks without a counterpart, and a
		// re-registration is the first point it has accepted the daemon
		// again.
		s.ccuError = nil
		s.stopped = false
		// The unasked-PONG count runs from the latest registration, as the
		// catalogue's signal for callback-shared-registration reads it.
		s.unaskedNotOwed = 0
	case ccu.StateStopped:
		s.stopped = true
	case ccu.StateIdle, ccu.StateWaitingForCCU, ccu.StateRegistering:
		s.stopped = false
	case ccu.StateReconnecting, ccu.StateFailed:
		applyCause(s, e.Cause, e.Err)
	}
}

// applyCause maps the cause of a lost or failed registration.
func applyCause(s *ifaceSignals, c ccu.Cause, err error) {
	switch c {
	case ccu.CauseRegistrationFailed:
		if errors.Is(err, ccu.ErrNoCallbackHost) {
			host := InitNoCallbackHost
			s.init = &host
			return
		}
		refused := InitRefused
		s.init = &refused
		s.failure = failureReasonOf(err)
	case ccu.CausePingFailed, ccu.CauseStreamClosed:
		if err != nil {
			s.failure = failureReasonOf(err)
		}
	case ccu.CausePongMissed:
		s.pongMissed = max(s.pongPending, 1)
	case ccu.CauseRecoveryExhausted:
		s.failure = FailureExhausted
	case ccu.CauseNone, ccu.CauseCallbackSilence, ccu.CauseNotListed,
		ccu.CauseReconnectRequested, ccu.CauseInterfaceDown:
		// No field of signal record v1 carries these: callback silence and
		// a vanished interface are candidates that have no code yet.
	}
}

// failureReasonOf maps an error onto the record's failure reason through
// the daemon's error taxonomy.
func failureReasonOf(err error) FailureReason {
	switch hmerr.ExceptionToFailureReason(err) {
	case hmenum.FailureReasonNone:
		return FailureNone
	case hmenum.FailureReasonAuth:
		return FailureAuth
	case hmenum.FailureReasonTimeout:
		return FailureTimeout
	case hmenum.FailureReasonNetwork:
		return FailureNetwork
	case hmenum.FailureReasonCircuitBreaker:
		return FailureCircuitBreaker
	case hmenum.FailureReasonInternal:
		return FailureInternal
	case hmenum.FailureReasonExhausted:
		return FailureExhausted
	default:
		return FailureUnknown
	}
}

// sameSignals reports whether two records are equal.
func sameSignals(a, b *ifaceSignals) bool {
	return a.failure == b.failure && ptrEq(a.init, b.init) && a.listenerBound == b.listenerBound &&
		a.port == b.port && ptrEq(a.ccuError, b.ccuError) && a.stopped == b.stopped &&
		a.pongPending == b.pongPending && a.pongMissed == b.pongMissed &&
		a.retryExhausted == b.retryExhausted && a.unaskedNotOwed == b.unaskedNotOwed
}

func ptrEq[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// observeLiveness records one outcome of the central's liveness poll.
func (r *Recorder) observeLiveness(o hmenum.LivenessOutcome) {
	var m ReGaMarker
	switch o {
	case hmenum.LivenessServing:
		m = MarkerServing
	case hmenum.LivenessNotServing:
		m = MarkerNotServing
	case hmenum.LivenessNoAnswer:
		m = MarkerNoAnswer
	case hmenum.LivenessUnsupported:
		m = MarkerUnsupported
	default:
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.marker != nil && *r.marker == m {
		return
	}
	r.marker = &m
	result := "ok"
	if m != MarkerServing {
		result = "fail"
	}
	r.capture.step(timelineEntry{at: r.now(), name: "rega-ready: " + string(m), result: result})
	r.reclassifyLocked()
}

// ObserveCCUError records an error(code, message) callback of the CCU for
// interfaceID.
func (r *Recorder) ObserveCCUError(interfaceID string, code int, msg string) {
	if !r.active() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.ifaces[interfaceID]
	if s == nil {
		return
	}
	s.ccuError = &CCUError{Code: code, Message: msg}
	r.capture.step(timelineEntry{at: r.now(), iface: interfaceID, name: "ccu error callback", result: "fail", err: strconv.Itoa(code) + " " + msg})
	r.reclassifyLocked()
}

// Summary renders the catalogue summary of d in English with its
// placeholders, or "" when the catalogue does not know the code.
func (r *Recorder) Summary(d *hmevent.Diagnosis) string {
	if r == nil || r.cat == nil || d == nil {
		return ""
	}
	e, ok := r.cat.entry(d.Code)
	if !ok {
		return ""
	}
	return fill(e.Summary["en"], d.Placeholders)
}

// Open returns the open diagnoses, ordered by key.
func (r *Recorder) Open() []hmevent.Diagnosis {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]hmevent.Diagnosis, 0, len(r.open))
	for _, k := range slices.Sorted(maps.Keys(r.open)) {
		out = append(out, cloneDiagnosis(r.open[k]))
	}
	return out
}

// Close clears every open diagnosis, publishing each as cleared, and stops
// recording: the central is leaving.
func (r *Recorder) Close() {
	if !r.active() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	r.ifaces = map[string]*ifaceSignals{}
	r.reclassifyLocked()
	if r.unsub != nil {
		r.unsub()
	}
	for _, u := range r.unsubs {
		u()
	}
}

// signalsOf assembles the record of one interface.
func (r *Recorder) signalsOf(s *ifaceSignals) Signals {
	sig := Signals{
		FailureReason:  s.failure,
		ReGaMarker:     r.marker,
		Init:           s.init,
		PongMissed:     s.pongMissed,
		ListenerBound:  s.listenerBound,
		AdvertisedHost: r.advertisedHost,
		CCUError:       s.ccuError,

		PongUnaskedNotOwed: s.unaskedNotOwed,
	}
	if s.retryExhausted != "" {
		m := s.retryExhausted
		sig.RetryExhaustedMethod = &m
	}
	if s.stopped {
		op := StopOperator
		sig.Stop = &op
	}
	return sig
}

// reclassifyLocked derives the wanted open set and publishes the
// difference to the current one. Callers hold r.mu.
func (r *Recorder) reclassifyLocked() {
	pending := false
	for _, s := range r.ifaces {
		pending = pending || s.retryExhausted != ""
	}
	r.retryPending.Store(pending)
	want := map[string]hmevent.Diagnosis{}
	if !r.closed {
		for _, id := range slices.Sorted(maps.Keys(r.ifaces)) {
			s := r.ifaces[id]
			code := Classify(r.signalsOf(s))
			if code == "" {
				continue
			}
			d, ok := r.diagnosisFor(code, id, s)
			if !ok {
				continue
			}
			if cur, taken := want[d.Key]; taken && rank(cur.Code) <= rank(code) {
				continue
			}
			want[d.Key] = d
		}
	}
	now := r.now()
	for _, k := range slices.Sorted(maps.Keys(r.open)) {
		if _, still := want[k]; still {
			continue
		}
		gone := r.open[k]
		delete(r.open, k)
		gone.State = hmevent.DiagnosisCleared
		r.reportClearedLocked(&gone, now)
		r.publish(gone, now)
	}
	for _, k := range slices.Sorted(maps.Keys(want)) {
		d := want[k]
		cur, had := r.open[k]
		if had && cur.Code == d.Code {
			if maps.Equal(cur.Placeholders, d.Placeholders) {
				continue
			}
			d.Since = cur.Since
			d.ReportID = cur.ReportID
		} else {
			if had {
				// The code changed: the old report's verdict ends here.
				r.reportClearedLocked(&cur, now)
			}
			d.Since = now
			r.reportOpenedLocked(&d, now)
		}
		r.open[k] = d
		r.publish(d, now)
	}
}

// diagnosisFor builds the diagnosis of code raised by interface id. The
// catalogue must know the code; a code it lacks is never raised.
func (r *Recorder) diagnosisFor(code, id string, s *ifaceSignals) (hmevent.Diagnosis, bool) {
	e, ok := r.cat.entry(code)
	if !ok {
		return hmevent.Diagnosis{}, false
	}
	scope := hmevent.DiagnosisScope{CentralName: r.central}
	key := r.central + "/" + KindCCUReachability
	if r.cat.interfaceScoped(code) {
		scope.InterfaceID = id
		key += "/" + id
	}
	values := map[string]string{phCentral: r.central, phHost: r.host, phInterfaceID: id}
	if s.port > 0 {
		values[phPort] = strconv.Itoa(s.port)
	}
	if r.advertisedHost != nil {
		values[phAdvertisedHost] = *r.advertisedHost
	}
	if s.ccuError != nil {
		values[phCCUErrorCode] = strconv.Itoa(s.ccuError.Code)
		values[phCCUErrorMsg] = s.ccuError.Message
	}
	if s.retryExhausted != "" {
		values[phMethod] = s.retryExhausted
	}
	ph := map[string]string{}
	for _, name := range e.Placeholders {
		if v := values[name]; v != "" {
			ph[name] = v
		}
	}
	return hmevent.Diagnosis{
		Key:            key,
		Code:           code,
		Parent:         r.cat.parents(code),
		Kind:           KindCCUReachability,
		Severity:       e.Severity,
		Responsibility: e.Responsibility,
		Shared:         slices.Clone(e.Shared),
		Likely:         e.Likely,
		Scope:          scope,
		Placeholders:   ph,
		State:          hmevent.DiagnosisOpen,
	}, true
}

// publish sends one change on the bus.
func (r *Recorder) publish(d hmevent.Diagnosis, at time.Time) {
	r.bus.Publish(hmevent.DiagnosisChangedEvent{Base: hmevent.NewBaseAt(at), Diagnosis: cloneDiagnosis(d)})
}

// cloneDiagnosis copies the slices and the map, so a consumer can keep
// what it was handed.
func cloneDiagnosis(d hmevent.Diagnosis) hmevent.Diagnosis {
	d.Parent = slices.Clone(d.Parent)
	d.Shared = slices.Clone(d.Shared)
	d.Placeholders = maps.Clone(d.Placeholders)
	return d
}

// recordEvent files one connection event on the record's timeline.
func (r *Recorder) recordEvent(iface string, ev ccu.Event) {
	at := r.now()
	switch e := ev.(type) {
	case ccu.StateChanged:
		if e.To == ccu.StateConnected {
			r.everReady = true
		}
		entry := timelineEntry{at: at, iface: iface, name: "state " + e.From.String() + " -> " + e.To.String(), result: "ok"}
		if e.To == ccu.StateFailed || e.To == ccu.StateReconnecting {
			entry.result = "fail"
		}
		if e.Err != nil {
			entry.err = e.Err.Error()
		}
		r.capture.step(entry)
	case ccu.ConnectionLost:
		entry := timelineEntry{at: at, iface: iface, name: "connection lost", result: "fail"}
		if e.Err != nil {
			entry.err = e.Err.Error()
		}
		r.capture.step(entry)
	case ccu.RecoveryAttempted:
		entry := timelineEntry{at: at, iface: iface, name: "recovery attempt", result: "ok"}
		if e.Err != nil {
			entry.result, entry.err = "fail", e.Err.Error()
		}
		r.capture.step(entry)
	case ccu.RecoveryFailed:
		r.capture.step(timelineEntry{at: at, iface: iface, name: "recovery exhausted", result: "fail"})
	case ccu.PongMissed:
		r.capture.step(timelineEntry{at: at, iface: iface, name: "pong overdue (" + strconv.Itoa(e.Missed) + ")", result: "fail"})
	case ccu.PongReceived:
		r.capture.pong(iface, e.RTT)
	case ccu.PongUnasked:
		if e.Kind == ccu.UnaskedNotOwed {
			r.capture.step(timelineEntry{at: at, iface: iface, name: "pong under the own id, no ping owed", result: "fail"})
		}
	case ccu.CircuitChanged:
		r.capture.step(timelineEntry{at: at, iface: iface, name: "circuit " + e.From.String() + " -> " + e.To.String(), result: "ok"})
	}
}
