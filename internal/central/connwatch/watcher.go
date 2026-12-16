// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package connwatch

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"sukramj.dev/go-hmrpc/ccu"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// Config configures a [Watcher]. Every hook is optional; each is called on
// the watcher's goroutine, in event order.
type Config struct {
	// Bus receives the translated events. Nil publishes nothing; the
	// recovery bookkeeping and the hooks still run.
	Bus *events.Bus
	// CentralName scopes every published event.
	CentralName string
	// InterfaceID returns the central-scoped interface id the daemon keys
	// interfaces by (central.WireInterfaceID) for the name the connection
	// reports. The connection names its interfaces with [hmenum.Interface]
	// values. Nil uses the bare name.
	InterfaceID func(iface hmenum.Interface) string
	// MaxAttempts is the connection's recovery attempt cap
	// (ccu.RecoveryPolicy.MaxAttempts), reported on every
	// [hmevent.RecoveryAttemptedEvent]. Zero reports no cap.
	MaxAttempts int
	// Logger receives the hook failures and the events this package does
	// not translate. Nil discards them.
	Logger *slog.Logger

	// OnStateChanged receives every interface state transition before it
	// is published as [hmevent.ClientStateChangedEvent], so state a
	// subscriber reads back while handling the event already carries it.
	OnStateChanged func(interfaceID string, iface hmenum.Interface, from, to hmenum.ClientState, reason hmenum.FailureReason)
	// OnPongRTT receives the round-trip time of a keep-alive PONG that
	// answered the latest ping. A PONG that followed missed ones is not
	// reported: it may answer an earlier ping, so its time is only a lower
	// bound and would understate the latency.
	OnPongRTT func(interfaceID string, rtt time.Duration)
	// OnCircuitChanged receives every breaker transition, after it was
	// published as [hmevent.CircuitBreakerStateChangedEvent].
	OnCircuitChanged func(interfaceID string, from, to hmenum.CircuitState)
	// OnCallCoalesced receives every read that joined one in flight, after
	// it was published as [hmevent.RequestCoalescedEvent].
	OnCallCoalesced func(interfaceID string)
	// OnRetryExhausted receives every call that failed on its last
	// allowed attempt.
	OnRetryExhausted func(interfaceID, method string, attempts int, err error)
	// OnReadiness receives the phases of the readiness gate before the
	// first registration.
	OnReadiness func(phase ccu.ReadinessPhase, reason string)
	// OnReGaLiveness receives every change of the periodic checkrega.cgi
	// verdict.
	OnReGaLiveness func(alive bool, reason string)
	// OnInterfaceSetChanged receives every change of an openccu-lite box's
	// interface set: appeared is an interface the box reports that the
	// connection does not carry, !appeared one the connection carries that
	// the box no longer reports. It must not call the connection; it runs
	// on the watcher's goroutine, which the connection does not wait for.
	OnInterfaceSetChanged func(iface hmenum.Interface, appeared bool)
	// Observe receives every event of the connection before it is
	// translated, with the central-scoped id of the interface it names (""
	// for an event about the whole connection). It is the diagnosis
	// recorder's input: the translation folds causes the recorder must
	// tell apart (an overdue PONG and a timed-out call both read as
	// "timeout" on the bus).
	Observe func(interfaceID string, ev ccu.Event)
}

// queued is one reported event with its position in the report order.
type queued struct {
	seq uint64
	ev  ccu.Event
}

// Watcher is the ccu.Watcher of one central's connection. Create it with
// [New] and end it with [Watcher.Close] after the connection is closed.
type Watcher struct {
	cfg Config

	mu     sync.Mutex
	queue  []queued
	seq    uint64 // events reported so far
	closed bool
	wake   chan struct{}
	done   chan struct{}
	exited chan struct{}

	// recMu guards the recovery bookkeeping, which the dispatch goroutine
	// writes and any goroutine reads.
	recMu sync.RWMutex
	rec   map[string]*ifaceRecovery

	// waitMu guards the reconnect waiters.
	waitMu  sync.Mutex
	waiters map[*waiter]struct{}
}

// New returns a watcher and starts its dispatch goroutine.
func New(cfg Config) *Watcher {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	w := &Watcher{
		cfg:     cfg,
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
		exited:  make(chan struct{}),
		rec:     make(map[string]*ifaceRecovery),
		waiters: make(map[*waiter]struct{}),
	}
	go w.run()
	return w
}

// Notify implements ccu.Watcher. It queues e and returns at once; it never
// blocks on the bus or on a hook. Events reported after [Watcher.Close]
// are dropped.
func (w *Watcher) Notify(e ccu.Event) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.seq++
	w.queue = append(w.queue, queued{seq: w.seq, ev: e})
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Close publishes the events still queued, stops the dispatch goroutine
// and returns once it has ended. It is idempotent. Close the connection
// first: its own Close reports the final state changes.
func (w *Watcher) Close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.done)
	}
	w.mu.Unlock()
	<-w.exited
	w.closeWaiters()
}

// run dispatches the queue until Close, then drains what is left.
func (w *Watcher) run() {
	defer close(w.exited)
	for {
		select {
		case <-w.wake:
			w.drain()
		case <-w.done:
			w.drain()
			return
		}
	}
}

// drain dispatches every queued event in order.
func (w *Watcher) drain() {
	for {
		w.mu.Lock()
		batch := w.queue
		w.queue = nil
		w.mu.Unlock()
		if len(batch) == 0 {
			return
		}
		for _, q := range batch {
			w.dispatch(q)
		}
	}
}

// interfaceID returns the daemon's id for the connection's interface name.
func (w *Watcher) interfaceID(name string) string {
	if w.cfg.InterfaceID == nil {
		return name
	}
	return w.cfg.InterfaceID(hmenum.Interface(name))
}

// dispatch translates one event, updates the recovery bookkeeping and
// settles the reconnect waiters it answers.
func (w *Watcher) dispatch(q queued) {
	if w.cfg.Observe != nil {
		id := ""
		if name := eventInterface(q.ev); name != "" {
			id = w.interfaceID(name)
		}
		w.cfg.Observe(id, q.ev)
	}
	switch e := q.ev.(type) {
	case ccu.StateChanged:
		w.stateChanged(e)
	case ccu.ConnectionLost:
		w.publishConnectionLost(e)
	case ccu.RecoveryStarted:
		w.recoveryStarted(e)
	case ccu.RecoveryStageChanged:
		w.recoveryStageChanged(e)
	case ccu.RecoveryAttempted:
		w.recoveryAttempted(e)
	case ccu.RecoveryFailed:
		w.recoveryFailed(e)
	case ccu.RecoveryCompleted:
		w.recoveryCompleted(e)
	case ccu.PongMissed:
		w.pongMissed(e)
	case ccu.PongReceived:
		if e.Missed == 0 && w.cfg.OnPongRTT != nil {
			w.cfg.OnPongRTT(w.interfaceID(e.Interface), e.RTT)
		}
	case ccu.CircuitChanged:
		w.circuitChanged(e)
	case ccu.CallCoalesced:
		w.callCoalesced(e)
	case ccu.RetryExhausted:
		if w.cfg.OnRetryExhausted != nil {
			w.cfg.OnRetryExhausted(w.interfaceID(e.Interface), e.Method, e.Attempts, e.Err)
		}
	case ccu.ReadinessChanged:
		if w.cfg.OnReadiness != nil {
			w.cfg.OnReadiness(e.Phase, e.Reason)
		}
	case ccu.ReGaLivenessChanged:
		if w.cfg.OnReGaLiveness != nil {
			w.cfg.OnReGaLiveness(e.Alive, e.Reason)
		}
	case ccu.InterfaceAppeared:
		if w.cfg.OnInterfaceSetChanged != nil {
			w.cfg.OnInterfaceSetChanged(hmenum.Interface(e.Interface), true)
		}
	case ccu.InterfaceDisappeared:
		if w.cfg.OnInterfaceSetChanged != nil {
			w.cfg.OnInterfaceSetChanged(hmenum.Interface(e.Interface), false)
		}
	case ccu.HookFailed:
		w.cfg.Logger.Warn("connection hook failed",
			slog.String("central", w.cfg.CentralName),
			slog.String("hook", e.Hook),
			slog.String("interface", e.Interface),
			slog.Any("err", e.Err))
	default:
		w.cfg.Logger.Debug("connection event not translated",
			slog.String("central", w.cfg.CentralName),
			slog.String("type", fmt.Sprintf("%T", e)))
	}
	w.settle(q)
}

// stateChanged publishes the client state transition.
func (w *Watcher) stateChanged(e ccu.StateChanged) {
	id := w.interfaceID(e.Interface)
	w.withRecovery(id, func(r *ifaceRecovery) { r.enter(e.To, e.Cause) })
	from, to, reason := ClientState(e.From), ClientState(e.To), FailureReason(e.Cause, e.Err)
	if w.cfg.OnStateChanged != nil {
		w.cfg.OnStateChanged(id, hmenum.Interface(e.Interface), from, to, reason)
	}
	if w.cfg.Bus == nil {
		return
	}
	w.cfg.Bus.Publish(hmevent.ClientStateChangedEvent{
		Base:        hmevent.NewBaseAt(e.Time),
		CentralName: w.cfg.CentralName,
		InterfaceID: id,
		Interface:   hmenum.Interface(e.Interface),
		From:        from,
		To:          to,
		Reason:      reason,
	})
}

// publishConnectionLost publishes the loss of a registered interface.
func (w *Watcher) publishConnectionLost(e ccu.ConnectionLost) {
	if w.cfg.Bus == nil {
		return
	}
	w.cfg.Bus.Publish(hmevent.ConnectionLostEvent{
		Base:        hmevent.NewBaseAt(e.Time),
		CentralName: w.cfg.CentralName,
		InterfaceID: w.interfaceID(e.Interface),
		Reason:      FailureReason(e.Cause, e.Err),
	})
}

// pongMissed publishes an overdue PONG as a pending ping/pong mismatch.
// The connection reports every miss with the number of consecutive ones;
// whether they cost the registration is its decision, made with
// [ccu.SupervisionPolicy.MissedPongs], and arrives as ConnectionLost.
func (w *Watcher) pongMissed(e ccu.PongMissed) {
	if w.cfg.Bus == nil {
		return
	}
	w.cfg.Bus.Publish(hmevent.PingPongMismatchEvent{
		Base:         hmevent.NewBaseAt(e.Time),
		CentralName:  w.cfg.CentralName,
		InterfaceID:  w.interfaceID(e.Interface),
		MismatchType: hmenum.PingPongMismatchPending,
		PendingCount: e.Missed,
	})
}

// circuitChanged publishes a breaker transition.
func (w *Watcher) circuitChanged(e ccu.CircuitChanged) {
	id := w.interfaceID(e.Interface)
	from, to := client.CircuitStateOf(e.From), client.CircuitStateOf(e.To)
	if w.cfg.Bus != nil {
		w.cfg.Bus.Publish(hmevent.CircuitBreakerStateChangedEvent{
			Base:        hmevent.NewBaseAt(e.Time),
			CentralName: w.cfg.CentralName,
			InterfaceID: id,
			From:        from,
			To:          to,
		})
	}
	if w.cfg.OnCircuitChanged != nil {
		w.cfg.OnCircuitChanged(id, from, to)
	}
}

// callCoalesced publishes a read that joined one in flight.
func (w *Watcher) callCoalesced(e ccu.CallCoalesced) {
	id := w.interfaceID(e.Interface)
	if w.cfg.Bus != nil {
		w.cfg.Bus.Publish(hmevent.RequestCoalescedEvent{
			Base:        hmevent.NewBaseAt(e.Time),
			CentralName: w.cfg.CentralName,
			InterfaceID: id,
			Key:         e.Key,
			Waiters:     e.Waiters,
		})
	}
	if w.cfg.OnCallCoalesced != nil {
		w.cfg.OnCallCoalesced(id)
	}
}

// eventInterface returns the interface an event names, or "" for an event
// about the whole connection.
func eventInterface(ev ccu.Event) string {
	switch e := ev.(type) {
	case ccu.StateChanged:
		return e.Interface
	case ccu.ConnectionLost:
		return e.Interface
	case ccu.PongMissed:
		return e.Interface
	case ccu.PongReceived:
		return e.Interface
	case ccu.RecoveryStarted:
		return e.Interface
	case ccu.RecoveryStageChanged:
		return e.Interface
	case ccu.RecoveryAttempted:
		return e.Interface
	case ccu.RecoveryCompleted:
		return e.Interface
	case ccu.RecoveryFailed:
		return e.Interface
	case ccu.CircuitChanged:
		return e.Interface
	case ccu.CallCoalesced:
		return e.Interface
	case ccu.RetryExhausted:
		return e.Interface
	case ccu.HookFailed:
		return e.Interface
	case ccu.InterfaceAppeared:
		return e.Interface
	case ccu.InterfaceDisappeared:
		return e.Interface
	default:
		return ""
	}
}
