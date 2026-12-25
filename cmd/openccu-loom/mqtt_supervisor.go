// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/addonupdate"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	clientpkg "github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
)

// mqttSupervisor owns the live MQTT stack and supports an atomic
// rebuild (Swap) that replaces broker URL, credentials, topic base,
// or discovery toggles without a daemon restart.
//
// The supervisor exposes one stable [*mqtt.Wiring] for the lifetime
// of the daemon: EventBridge and HubMQTTPublisher hold this pointer
// at construction time and continue publishing through it across
// swaps. Internally Wiring's Bridge is replaced atomically the
// instant Swap commits.
//
// Subscribers (birth sync, command subscriber) cannot share a stable
// handle because they own per-client state on the underlying TCP
// client. The supervisor tears them down and rebuilds them via the
// caller-supplied [SubscriberBuilder] every time the stack is
// swapped.
type mqttSupervisor struct {
	// lifecycleMu serialises whole stack transitions — Start, Swap and
	// Shutdown — against each other. mu only guards the field reads and
	// writes inside them, which is not enough: Swap snapshots the live
	// stack, releases mu to build and connect the replacement, then
	// re-takes mu to commit. Two concurrent Swaps (the config watcher's
	// tick and POST /admin/mqtt/reload are independent callers) therefore
	// capture the same predecessor, both commit, and the loser's
	// fully-connected client plus its subscribers are referenced by
	// nothing that could ever tear them down. Held across the build so a
	// transition is atomic end to end.
	lifecycleMu sync.Mutex

	// refusedURL is the broker_url of the last configuration
	// [mqttSupervisor.brokerURLRefused] refused and logged, so a reload of
	// the same refused configuration does not log again; an accepted
	// configuration clears it. Guarded by lifecycleMu, which every caller
	// holds.
	refusedURL string

	mu     sync.Mutex
	logger *slog.Logger

	// maintenance is handed to every stack generation's bridge. See
	// [mqttSupervisor.SetMaintenance].
	maintenance mqttMaintenanceHooks

	// lifecycleCtx is the daemon-lifetime context [Start] was handed, and the
	// context EVERY stack generation's reconnect loop and health probe runs on
	// — never the context of the call that happened to build the generation.
	//
	// go-mqtt's Lifecycle.Start binds the whole reconnect loop to the context
	// it receives, and both operator-triggered [mqttSupervisor.Swap] callers
	// hand over a short-lived one: the REST reload handler passes the request
	// context, which net/http cancels the instant the response is written, and
	// the config watcher passes a 30 s timeout it cancels as soon as the swap
	// returns. A generation bound to either keeps whatever TCP session it has
	// and never reconnects again — the next broker restart takes every Home
	// Assistant entity to `unavailable` via the LWT, permanently and without a
	// log line, until the daemon process is restarted.
	//
	// Nil until Start runs; [mqttSupervisor.buildSwap] then falls back to the
	// caller's context so a supervisor driven without Start still works.
	lifecycleCtx context.Context //nolint:containedctx // daemon-lifetime ctx governing every stack generation's reconnect loop

	wiring *mqtt.Wiring // stable across swaps; allocated by Start, nil before it

	healthTracker *health.Tracker
	collector     *metrics.MqttCollector // nil when no metrics registry provided
	// channelHidden reports whether the operator has hidden a channel, so the
	// (re)built bridge skips its MQTT state. Nil disables the gate.
	channelHidden func(central, channelAddress string) bool
	// centralNames resolves the centrals the daemon currently serves, for the
	// retained `<base>/info` document every (re)built bridge republishes. Nil
	// falls back to the boot config, which misses a CCU adopted at runtime.
	centralNames func() []string
	subBuilder   SubscriberBuilder
	onConnect    []func(context.Context) // forwarded to every (re)built lifecycle

	current *mqttSwap // nil when no stack is active (MQTT disabled or pre-Start)

	// retry is the background loop that connects again after the boot connect,
	// or the fallback of a [mqttSupervisor.Swap], has failed. Nil while none
	// runs.
	retry *connectRetry
	// retryDelay / retryMaxDelay bound that loop's exponential backoff.
	// Fields rather than constants so a test can drive the loop without
	// waiting out real broker timings.
	retryDelay    time.Duration
	retryMaxDelay time.Duration
	// swapFn is the stack rebuild the connect-retry loop invokes, with
	// lifecycleMu held. It is [mqttSupervisor.swapLocked] in production; a test
	// overrides it so the recovered lifecycle's governing context can be
	// observed without standing up a real broker.
	swapFn func(ctx context.Context, cfg *config.Config) error
}

// connectRetry is one run of the connect-retry loop. The supervisor compares
// the pointer, so a loop that ends late does not clear its successor.
type connectRetry struct {
	cancel context.CancelFunc
}

// Bounds of the boot-connect retry backoff. The upper bound is what an
// operator waits at worst after the broker comes back, and it also paces the
// connect-failure log line each attempt emits.
const (
	defaultMQTTRetryDelay    = 5 * time.Second
	defaultMQTTRetryMaxDelay = 2 * time.Minute
)

// mqttSwap captures the live components of one MQTT stack
// generation. Every Swap creates a fresh mqttSwap and tears the
// previous one down once the new one has connected.
type mqttSwap struct {
	cfg config.NorthMQTT
	// full is the configuration this generation was built from. A swap that
	// had to stop the generation first builds it again from here.
	full         *config.Config
	client       mqtt.Client
	lifecycle    *mqtt.Lifecycle // nil for NoOp client
	bridge       *mqtt.Bridge
	cancelHealth func() // nil when no probe attached
	cancelStats  func() // nil before the maintenance stats loop starts
	stopSubs     func() // nil when no subscribers attached
	// sweep is this generation's dedicated retained-sweep connection, torn
	// down with the rest of the stack. Nil when no broker is configured.
	sweep *mqtt.SweepSubscriber
	// publishLatency times this generation's broker acknowledgements. Each
	// swap builds its own — a reading taken from the predecessor would
	// describe a broker connection that no longer exists, which is exactly
	// the case an operator swaps the config to investigate.
	publishLatency *mqtt.LatencyProbe
	// hooksAttached is set by [mqttSupervisor.announceConnected] once it has
	// forwarded the supervisor's connect callbacks to this generation's
	// lifecycle. Until then [mqttSupervisor.OnConnect] must NOT forward a
	// newly registered callback itself: the swap is published before the
	// callbacks are forwarded, so a callback landing in that window would be
	// registered by both paths and then fire twice on every reconnect —
	// republishing the initial snapshot and re-Starting the hub publisher one
	// extra time per drop. Written and read under mqttSupervisor.mu.
	hooksAttached bool
}

// SubscriberBuilder is the caller-supplied closure the supervisor invokes
// after each successful (re)build of the stack. The closure receives the
// freshly-connected client and the bridge it should route to, builds whatever
// subscribers are needed (birth sync, command subscriber, …), starts them,
// and returns a stop function that tears them down. A non-nil error is
// logged; the stack then runs without subscribers.
type SubscriberBuilder func(ctx context.Context, client mqtt.Client, bridge *mqtt.Bridge) (stop func(), err error)

// newMQTTSupervisor returns a supervisor that has not yet built a
// stack. Call [mqttSupervisor.Start] to materialise the initial
// stack from the boot config.
//
// centralNames resolves the live central set for every stack generation the
// supervisor builds; a nil func makes each generation fall back to the boot
// config. It is a constructor argument rather than a setter because a bridge
// captures the supplier at build time and offers no way to re-point it.
func newMQTTSupervisor(logger *slog.Logger, healthTracker *health.Tracker, centralNames func() []string) *mqttSupervisor {
	if logger == nil {
		logger = slog.Default()
	}
	s := &mqttSupervisor{
		logger:        logger,
		healthTracker: healthTracker,
		centralNames:  centralNames,
		retryDelay:    defaultMQTTRetryDelay,
		retryMaxDelay: defaultMQTTRetryMaxDelay,
	}
	s.swapFn = s.swapLocked
	return s
}

// SetChannelHidden wires the operator-hidden-channel gate that every
// (re)built bridge consults. A nil fn disables the gate.
//
// The bridge captures the gate at build time and offers no setter afterwards,
// so this MUST run before [mqttSupervisor.Start] — a gate installed later
// reaches only the bridges a subsequent Swap builds.
func (s *mqttSupervisor) SetChannelHidden(fn func(central, channelAddress string) bool) {
	s.mu.Lock()
	s.channelHidden = fn
	s.mu.Unlock()
}

// SetMaintenance wires the daemon-side halves of the MQTT maintenance topics
// (ADR 0083) — the root log level and the supervised restart — into every
// stack generation this supervisor builds. Like [mqttSupervisor.SetChannelHidden]
// it must run before [mqttSupervisor.Start]: a bridge captures them at build
// time.
func (s *mqttSupervisor) SetMaintenance(h mqttMaintenanceHooks) {
	s.mu.Lock()
	s.maintenance = h
	s.mu.Unlock()
}

// SetCollector wires the MqttCollector so per-bridge and per-subscriber
// counters are incremented during production operation. Must be called
// before Start (or the first Swap) so the collector reaches every stack
// generation. Safe to call with nil — metrics are silently skipped.
func (s *mqttSupervisor) SetCollector(c *metrics.MqttCollector) {
	s.mu.Lock()
	s.collector = c
	s.mu.Unlock()
}

// OnConnect registers a callback fired on every successful broker
// (re)connect across the supervisor's lifetime — including reconnects
// after a Swap. The callback is forwarded to every lifecycle the
// supervisor builds. Use this for state-republish hooks (e.g.
// HubMQTTPublisher.Start) that must rerun after the broker drops
// retained messages.
//
// Must be called BEFORE Start to fire on the initial connect.
// Callbacks added after Start fire only on subsequent reconnects.
func (s *mqttSupervisor) OnConnect(fn func(context.Context)) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.onConnect = append(s.onConnect, fn)
	cur := s.current
	// Forward only to a generation that has already been handed the callback
	// list; one that has not will pick fn up from s.onConnect itself. Both
	// facts are read under the same lock announceConnected takes, so fn is
	// registered exactly once whichever side of that window it lands on.
	forward := cur != nil && cur.lifecycle != nil && cur.hooksAttached
	s.mu.Unlock()
	if forward {
		cur.lifecycle.OnConnect(fn)
	}
}

// SetSubscriberBuilder installs the subscriber-wiring closure. Idempotent
// — the latest installed builder is used by every subsequent Swap.
// The boot path calls SetSubscriberBuilder after the dependencies the
// builder needs (notably the schedules domain) exist, then calls
// [AttachSubscribers] once to wire subscribers against the live stack
// that [Start] already brought up.
func (s *mqttSupervisor) SetSubscriberBuilder(b SubscriberBuilder) {
	s.mu.Lock()
	s.subBuilder = b
	s.mu.Unlock()
}

// AttachSubscribers invokes the configured [SubscriberBuilder] against the
// currently-active stack. No-op when no builder is configured, when no stack
// is active, or when the stack already has its subscribers. An error from the
// builder is logged and returned; the publish path continues to work without
// subscribers. A boot step — Swap handles re-attachment.
func (s *mqttSupervisor) AttachSubscribers(ctx context.Context) error {
	// The connect-retry loop may be building a stack with its own subscriber
	// set at this moment; two sets would execute every command twice.
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.mu.Lock()
	if s.current == nil || s.subBuilder == nil {
		s.mu.Unlock()
		return nil
	}
	// Already attached — one subscriber set per stack generation.
	if s.current.stopSubs != nil {
		s.mu.Unlock()
		return nil
	}
	client := s.current.client
	bridge := s.current.bridge
	builder := s.subBuilder
	s.mu.Unlock()

	stop, err := builder(ctx, client, bridge)
	if err != nil {
		s.logger.Warn("mqtt.supervisor.subscribers.attach", slog.String("err", err.Error()))
		return err
	}
	s.mu.Lock()
	if s.current != nil {
		s.current.stopSubs = stop
	}
	s.mu.Unlock()
	return nil
}

// Wiring returns the stable [*mqtt.Wiring] pointer used by all downstream
// consumers (EventBridge, HubMQTTPublisher, …). [Start] allocates it whatever
// the boot config says, so a consumer that binds it after Start binds the
// pointer every later stack is installed into. Returns nil only before Start
// has run.
func (s *mqttSupervisor) Wiring() *mqtt.Wiring {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wiring
}

// ensureWiring returns the process-stable Wiring pointing at b, allocating
// it on first use. Every north-bound consumer captures this pointer once at
// composition time, so the supervisor has to keep handing out the same one
// for its whole lifetime; a bridge-less Wiring drops publishes instead of
// routing them, which is exactly what "MQTT is off right now" should do.
func (s *mqttSupervisor) ensureWiring(b *mqtt.Bridge) *mqtt.Wiring {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wiring == nil {
		s.wiring = mqtt.NewWiring(b, s.logger)
		return s.wiring
	}
	s.wiring.SwapBridge(b)
	return s.wiring
}

// CurrentClient returns the active mqtt.Client, or nil when no stack is
// built. Only tests call it.
func (s *mqttSupervisor) CurrentClient() mqtt.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil
	}
	return s.current.client
}

// CurrentBridge returns the active [*mqtt.Bridge], or nil when no stack is
// built. Only tests call it.
func (s *mqttSupervisor) CurrentBridge() *mqtt.Bridge {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil
	}
	return s.current.bridge
}

// Start materialises the initial MQTT stack from cfg and wires the
// subscribers. A nil-or-disabled cfg leaves the supervisor in a
// no-stack state — but with the stable Wiring allocated — and returns nil.
func (s *mqttSupervisor) Start(ctx context.Context, cfg *config.Config) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	// Captured before the disabled branch below: an operator who enables MQTT
	// later reaches Swap without Start ever having built a stack, and that
	// generation's reconnect loop needs the daemon's context just as much.
	s.mu.Lock()
	s.lifecycleCtx = ctx
	s.mu.Unlock()
	// Asked first, so a disabled configuration clears the memory of the
	// last refused URL: a later re-enable with the same URL logs again.
	refused := s.brokerURLRefused(cfg)
	if cfg == nil || !cfg.North.MQTT.Enabled || refused {
		// The Wiring is allocated even with MQTT off, for the same reason the
		// failed-connect branch below allocates it: every consumer binds this
		// pointer once at composition time, so handing them nil is permanent.
		// An operator who enables MQTT later (SPA save + reload, config
		// watcher) would otherwise get a connected broker that no bridge, hub
		// or system-status publisher ever reaches — the Swap installs its
		// bridge into a Wiring nobody holds. A bridge-less Wiring publishes
		// nowhere, so it costs nothing while MQTT stays off.
		s.ensureWiring(nil)
		if cfg != nil && cfg.North.MQTT.Enabled {
			return nil // brokerURLRefused logged why
		}
		s.logger.Info("mqtt.supervisor.start.skipped",
			slog.String("reason", "mqtt disabled in config"))
		return nil
	}
	swap, err := s.buildSwap(ctx, cfg)
	if err != nil {
		// A broker that is not accepting connections yet — the co-located
		// broker add-on still booting is the common case — must not disable
		// the MQTT plane for the process lifetime. Two things make that
		// happen, and both are handled here.
		//
		// First, every consumer captures the [mqtt.Wiring] pointer once at
		// composition time; handing them nil is permanent, and a later Swap
		// builds a Wiring they do not hold. Publishing through a
		// bridge-less Wiring is a no-op, so the stable pointer costs nothing
		// while the link is down.
		//
		// Second, the lifecycle's reconnect loop only starts after a
		// successful first connect, so nothing retries on its own.
		s.ensureWiring(nil)
		s.retryConnect(ctx, cfg)
		return err
	}
	wiring := s.ensureWiring(swap.bridge)
	s.mu.Lock()
	subBuilder := s.subBuilder
	s.current = swap
	s.mu.Unlock()
	// Only now, with the new bridge live behind the shared Wiring, may the
	// connect callbacks run — see [mqttSupervisor.announceConnected].
	s.announceConnected(ctx, swap)

	if subBuilder != nil {
		stop, sErr := subBuilder(ctx, swap.client, wiring.Bridge())
		if sErr != nil {
			// Subscriber failure during initial Start does not abort the
			// daemon — the publish path still works without command
			// subscribers.
			s.logger.Warn("mqtt.supervisor.subscribers.start", slog.String("err", sErr.Error()))
		} else {
			s.mu.Lock()
			// Record against the stack this Start built, not against
			// whatever s.current happens to hold: Shutdown clears it.
			if s.current == swap {
				s.current.stopSubs = stop
			} else {
				stop()
			}
			s.mu.Unlock()
		}
	}
	s.logger.Info("mqtt.supervisor.started",
		slog.String("broker", redactBrokerURL(cfg.North.MQTT.BrokerURL)),
		slog.String("client_id", cfg.North.MQTT.ClientID),
		slog.String("topic_base", cfg.North.MQTT.TopicBase))
	return nil
}

// retryConnect builds the stack for cfg in the background until the broker
// accepts a connection, then returns. It goes through the same path as [Swap],
// so a recovered link installs the new bridge into the Wiring every consumer
// already holds, attaches the subscribers and fires the OnConnect republish
// hooks — i.e. the daemon ends up in the state a successful connect would have
// produced, without a restart.
//
// ctx is the daemon-lifetime context. Only one loop runs at a time. It ends
// when another path has built a stack, when MQTT is switched off, and at
// [Shutdown].
func (s *mqttSupervisor) retryConnect(ctx context.Context, cfg *config.Config) {
	s.mu.Lock()
	if s.retry != nil {
		s.mu.Unlock()
		return
	}
	retryCtx, cancel := context.WithCancel(ctx)
	run := &connectRetry{cancel: cancel}
	s.retry = run
	delay, maxDelay := s.retryDelay, s.retryMaxDelay
	s.mu.Unlock()

	if delay <= 0 {
		delay = defaultMQTTRetryDelay
	}
	if maxDelay < delay {
		maxDelay = delay
	}

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			if s.retry == run {
				s.retry = nil
			}
			s.mu.Unlock()
		}()
		for {
			select {
			case <-retryCtx.Done():
				return
			case <-time.After(delay):
			}
			if s.retryOnce(ctx, retryCtx, cfg) {
				return
			}
			if delay *= 2; delay > maxDelay {
				delay = maxDelay
			}
		}
	}()
}

// retryOnce is one attempt of [mqttSupervisor.retryConnect] and reports
// whether the loop is done. It decides under lifecycleMu, so a loop that
// waited behind a Swap or a Shutdown sees what that transition left behind
// and does not replace it.
//
// The rebuild runs on the daemon-lifetime ctx, NOT retryCtx, which the loop
// cancels the instant it returns. The reconnect loop itself is safe either way
// — every generation runs on [mqttSupervisor.lifecycleCtx] — but the swap's
// own bounded work (the first connect, the subscriber build, the republish
// hooks) would otherwise be racing a cancellation that is about to happen.
// retryCtx governs only the backoff wait and the early exit.
func (s *mqttSupervisor) retryOnce(ctx, retryCtx context.Context, cfg *config.Config) (done bool) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.mu.Lock()
	live := s.current != nil
	s.mu.Unlock()
	if live || retryCtx.Err() != nil {
		return true
	}
	if err := s.swapFn(ctx, cfg); err != nil {
		return false // the connect failure is logged where it happens
	}
	s.logger.Info("mqtt.supervisor.connect.recovered",
		slog.String("broker", redactBrokerURL(cfg.North.MQTT.BrokerURL)))
	return true
}

// stopRetry ends a pending connect-retry loop. The caller holds lifecycleMu,
// except [mqttSupervisor.Shutdown], which must not wait for it.
func (s *mqttSupervisor) stopRetry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retry != nil {
		s.retry.cancel()
		s.retry = nil
	}
}

// Swap rebuilds the MQTT stack from newCfg. The new stack must connect
// successfully before the old one is torn down — on connect failure the
// previous stack continues unchanged and the error is returned.
//
// A swap that keeps a non-empty client_id has to stop the old stack first. On
// connect failure it builds a stack from the previous configuration again, and
// where that fails too it retries in the background; the error is returned
// either way.
//
// Diff filtering is the caller's responsibility (see [mqttDiffersStructurally]).
// A force-swap with byte-identical config is legal but pointless.
func (s *mqttSupervisor) Swap(ctx context.Context, newCfg *config.Config) error {
	if newCfg == nil {
		return errors.New("mqtt.supervisor.swap: nil config")
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.swapLocked(ctx, newCfg)
}

// swapLocked is [mqttSupervisor.Swap] with lifecycleMu held by the caller.
func (s *mqttSupervisor) swapLocked(ctx context.Context, newCfg *config.Config) error {
	start := time.Now()

	// Snapshot current state under the lock.
	s.mu.Lock()
	oldSwap := s.current
	s.mu.Unlock()

	// Disabled → enabled and enabled → disabled are symmetric: build
	// or tear down the stack. Both run through Swap.
	// Asked first, for the reason Start gives.
	refused := s.brokerURLRefused(newCfg)
	if !newCfg.North.MQTT.Enabled || refused {
		s.stopRetry()
		if oldSwap == nil {
			return nil // already disabled
		}
		s.teardown(ctx, oldSwap)
		s.mu.Lock()
		s.current = nil
		// Keep the Wiring alive but point its bridge nowhere so any
		// in-flight Publish becomes a no-op. A future re-enable will
		// install a new bridge.
		if s.wiring != nil {
			s.wiring.SwapBridge(nil)
		}
		s.mu.Unlock()
		s.logger.Info("mqtt.supervisor.swap.disabled",
			slog.Duration("took", time.Since(start)))
		return nil
	}

	// MQTT allows one session per ClientID (MQTT-3.1.4-2: a connect with an
	// id in use takes the session over and the broker closes the old socket).
	// Connecting the new stack while the old one is still up would let the
	// old lifecycle reconnect under the same id and kick the new client while
	// its subscribers are being built. When the id is shared the old stack
	// therefore has to be gone before the new one connects.
	var stopped *mqttSwap
	if oldSwap != nil && newCfg.North.MQTT.ClientID != "" && newCfg.North.MQTT.ClientID == oldSwap.cfg.ClientID {
		s.logger.Info("mqtt.supervisor.swap.same_client_id",
			slog.String("client_id", newCfg.North.MQTT.ClientID),
			slog.String("effect", "old stack stopped before the new one connects"))
		// Not on the caller's cancellation: the old connection must be gone,
		// not merely asked to go, before the id is used again.
		s.teardown(context.WithoutCancel(ctx), oldSwap)
		s.mu.Lock()
		s.current = nil
		s.mu.Unlock()
		s.ensureWiring(nil)
		stopped, oldSwap = oldSwap, nil
	}

	newSwap, err := s.buildSwap(ctx, newCfg)
	if err != nil {
		if stopped != nil {
			s.restore(ctx, stopped)
		}
		return fmt.Errorf("mqtt.supervisor.swap: build new stack: %w", err)
	}
	s.commit(ctx, newSwap, oldSwap)

	s.logger.Info("mqtt.supervisor.swap.completed",
		slog.String("broker", redactBrokerURL(newCfg.North.MQTT.BrokerURL)),
		slog.Duration("took", time.Since(start)))
	return nil
}

// restore builds a stack from the configuration of stopped, a generation
// [mqttSupervisor.swapLocked] tore down for a successor that did not connect.
// The successor's failed connect left no connection behind, so the client id
// is free. A broker that refuses this one too is retried in the background.
//
// It runs on the daemon-lifetime context: the caller's may be a request whose
// client gave up during the failed connect, and that must not cost the bridge.
func (s *mqttSupervisor) restore(ctx context.Context, stopped *mqttSwap) {
	runCtx := s.runContext(ctx)
	prev := *stopped.full
	prev.North.MQTT = stopped.cfg
	sw, err := s.buildSwap(runCtx, &prev) //nolint:contextcheck // see above: the fallback must not end with the caller's request
	if err != nil {
		s.logger.Warn("mqtt.supervisor.swap.fallback_failed",
			slog.String("err", err.Error()),
			slog.String("effect", "MQTT is off; the previous configuration is retried in the background"))
		s.retryConnect(runCtx, &prev) //nolint:contextcheck // the loop outlives the call that started it
		return
	}
	s.commit(runCtx, sw, nil) //nolint:contextcheck // as above
	s.logger.Warn("mqtt.supervisor.swap.fell_back",
		slog.String("broker", redactBrokerURL(prev.North.MQTT.BrokerURL)),
		slog.String("effect", "the new configuration did not connect; the previous one runs again"))
}

// commit makes newSwap the live stack: bridge, connect callbacks and
// subscribers. oldSwap, when there is one, still runs and is torn down here.
// The caller holds lifecycleMu.
func (s *mqttSupervisor) commit(ctx context.Context, newSwap, oldSwap *mqttSwap) {
	// The link is up; a loop still waiting to bring one up is done.
	s.stopRetry()

	// Commit: hot-swap Wiring's bridge so live Publish calls reach
	// the new broker the instant this returns. The old stack's
	// publishers still hold a reference to the old bridge but
	// nothing new is routed through them.
	s.ensureWiring(newSwap.bridge)
	s.mu.Lock()
	s.current = newSwap
	subBuilder := s.subBuilder
	s.mu.Unlock()
	// Republish hooks run against the committed bridge, never against the
	// predecessor — see [mqttSupervisor.announceConnected].
	s.announceConnected(ctx, newSwap)

	// Stop the predecessor's subscribers before the new ones go on the wire.
	// Left to the teardown below, both generations would hold command
	// subscriptions on their own live connections for the length of the
	// build, and the broker would deliver every inbound write to both. The
	// teardown-first path of swapLocked does not cover this: it needs a matching,
	// non-empty `client_id`, and `client_id` has no default (internal/config:
	// NorthMQTT). A doubled write is a doubled physical action — a second
	// PRESS_SHORT, a second program run, a second alarm arm.
	//
	// Only the subscribers stop here, not the stack: the old client and its
	// lifecycle stay up until the new subscriber set is live. The cost is a
	// gap of a few ms in which an inbound command has no listener.
	if oldSwap != nil {
		s.mu.Lock()
		stopOld := oldSwap.stopSubs
		oldSwap.stopSubs = nil
		s.mu.Unlock()
		if stopOld != nil {
			stopOld()
		}
	}
	// Build new subscribers against the new client.
	if subBuilder != nil {
		stop, sErr := subBuilder(ctx, newSwap.client, newSwap.bridge)
		if sErr != nil {
			s.logger.Warn("mqtt.supervisor.swap.subscribers", slog.String("err", sErr.Error()))
		} else {
			s.mu.Lock()
			// Shutdown may have raced in and cleared s.current; stop the
			// subscribers we just built rather than writing through a nil
			// pointer or hanging them off a foreign generation.
			if s.current == newSwap {
				s.current.stopSubs = stop
			} else {
				stop()
			}
			s.mu.Unlock()
		}
	}

	// Tear down the previous stack now that the new one is live.
	if oldSwap != nil {
		s.teardown(ctx, oldSwap)
	}
}

// Shutdown tears down whatever stack is currently active. Safe to
// call without a prior Start. Idempotent.
func (s *mqttSupervisor) Shutdown(ctx context.Context) {
	// End the connect retry before waiting on lifecycleMu, which each of its
	// attempts holds, so that the attempt in flight is the last one. A swap
	// that fails meanwhile may start another loop; the second call ends it.
	s.stopRetry()

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.stopRetry()
	s.mu.Lock()
	swap := s.current
	s.current = nil
	s.mu.Unlock()
	if swap == nil {
		return
	}
	// Retract the bridge's liveness marker before the client disconnects. The
	// broker drops the Last Will of a client that disconnects cleanly, so on
	// a normal stop this publish is the only thing that ever writes the down
	// level to the topic every discovery payload names as an availability
	// source. It runs here rather than in [teardown] because a config swap
	// also tears a stack down, and announcing the bridge offline mid-swap
	// would blink every entity unavailable for the length of a reconnect.
	if swap.bridge != nil {
		if err := swap.bridge.AnnounceOffline(ctx); err != nil {
			s.logger.Warn("mqtt.supervisor.announce_offline", slog.String("err", err.Error()))
		}
	}
	s.teardown(ctx, swap)
}

// brokerURLRefused reports whether cfg enables MQTT with a broker_url that
// carries a user name or password, and logs that at error.
//
// The MQTT client refuses such a URL at connect. A save is refused for it
// ([config.NorthMQTT.ValidateForSave]); a configuration loaded with it — an
// edited file, an older database row — keeps the daemon running with the
// bridge off, because the CCU side, the REST API and the UI do not need the
// broker and are where the operator corrects it. The line names neither the
// URL nor the secret.
//
// It logs once per refused URL: a reload of the same configuration — the
// config watcher, an unrelated section save — leaves the bridge off without
// another line, and the next refusal after an accepted configuration logs
// again.
func (s *mqttSupervisor) brokerURLRefused(cfg *config.Config) bool {
	if cfg == nil || !mqttBrokerURLRefused(cfg.North.MQTT) {
		s.refusedURL = ""
		return false
	}
	if cfg.North.MQTT.BrokerURL != s.refusedURL {
		s.refusedURL = cfg.North.MQTT.BrokerURL
		s.logger.Error("mqtt.broker_url.credentials_refused",
			slog.String("effect", "the MQTT bridge stays off; the daemon, the UI, the REST API and the CCU side keep running"),
			slog.String("fix", "remove user:password@ from north.mqtt.broker_url and set north.mqtt.username and north.mqtt.password"))
	}
	return true
}

// mqttBrokerURLRefused reports whether m enables MQTT with a broker_url the
// supervisor refuses to connect: one with user information. The reload path
// asks it too, so it does not report a refused configuration as swapped.
func mqttBrokerURLRefused(m config.NorthMQTT) bool {
	return m.Enabled && m.BrokerURLHasCredentials()
}

// buildSwap constructs a fresh stack from cfg and starts its lifecycle. The
// returned swap has its health probe wired (if a tracker is configured) but
// no subscribers — the caller attaches those after it has committed the new
// bridge into the shared Wiring.
//
// ctx bounds only the build itself. Everything with a lifetime of its own —
// the reconnect loop, the health probe — runs on [mqttSupervisor.lifecycleCtx]
// instead; see that field for what a short-lived context does to them.
func (s *mqttSupervisor) buildSwap(ctx context.Context, cfg *config.Config) (*mqttSwap, error) {
	s.mu.Lock()
	col := s.collector
	hidden := s.channelHidden
	names := s.centralNames
	maintenance := s.maintenance
	s.mu.Unlock()
	runCtx := s.runContext(ctx)
	stack, err := buildMQTT(cfg, s.logger, col, hidden, names, maintenance)
	if err != nil {
		return nil, fmt.Errorf("mqtt.supervisor.build: %w", err)
	}
	if stack == nil {
		return nil, errors.New("mqtt.supervisor.build: buildMQTT returned nil with MQTT enabled")
	}
	sw := &mqttSwap{
		cfg:    cfg.North.MQTT,
		full:   cfg,
		client: stack.client,
		// Pull the bridge out of the temporary wiring buildMQTT
		// constructed — we discard that wiring and re-use the
		// supervisor's stable one. The bridge object itself is
		// fine to retain.
		bridge:         stack.wiring.Bridge(),
		lifecycle:      stack.lifecycle,
		publishLatency: stack.publishLatency,
		sweep:          stack.sweep,
	}
	if sw.lifecycle != nil {
		// The supervisor's OnConnect callbacks are deliberately NOT forwarded
		// here: Lifecycle.Start performs the first connect synchronously and
		// fires them from inside it, which is before the caller commits this
		// bridge into the shared Wiring — so every republish would route
		// through the predecessor bridge (or, after a failed boot connect,
		// through none at all) and silently reach nothing.
		// [mqttSupervisor.announceConnected] attaches and runs them once the
		// commit has happened.
		//
		//nolint:contextcheck // runCtx is the daemon-lifetime ctx that must govern the reconnect loop, not the build's ctx
		if err := sw.lifecycle.Start(runCtx); err != nil {
			logConnectFailure(s.logger, cfg.North.MQTT, err)
			return nil, fmt.Errorf("lifecycle.Start: %w", err)
		}
	}
	// `<base>/maintenance/stats` (ADR 0083): one loop per generation, on the
	// daemon-lifetime context like the probe below, cancelled with the
	// generation. It returns at once when maintenance or the stats are off.
	statsCtx, cancelStats := context.WithCancel(runCtx) //nolint:contextcheck // the loop outlives the call that built this stack
	sw.cancelStats = cancelStats
	go func() {
		if err := sw.bridge.RunMaintenanceStats(statsCtx); err != nil {
			s.logger.Debug("mqtt.maintenance.stats", slog.String("err", err.Error()))
		}
	}()
	if cs, ok := sw.client.(mqtt.ConnectionStatus); ok && s.healthTracker != nil {
		//nolint:contextcheck // same rationale as the lifecycle above: the probe outlives the call that built this stack
		sw.cancelHealth = mqtt.StartHealthProbe(runCtx, cs, s.healthTracker, mqtt.DefaultProbeInterval)
	}
	return sw, nil
}

// announceConnected hands the supervisor's connect callbacks to the freshly
// built lifecycle — so later reconnects fire them — and runs them once for the
// connect [buildSwap] already performed.
//
// It must be called AFTER the new bridge is committed into the shared Wiring.
// Every callback republishes through that Wiring (hub discovery, the raw-plane
// snapshot), and Lifecycle.Start fires the first connect synchronously, before
// any commit could have happened: a callback attached ahead of Start therefore
// publishes onto the previous bridge, or onto no bridge at all when the boot
// connect had failed. That is what left a recovered link with a live broker and
// no state on it.
//
// The callbacks receive [mqttSupervisor.lifecycleCtx], not the ctx of the call
// that built this generation — the same rule the reconnect loop follows, and
// for the same reason. A connect callback is not pure republish work: the hub
// publisher's callback re-Starts its fan-out worker on the context it is given
// (internal/central/adapter/hub_mqtt_publisher.go), so a reload triggered from
// the SPA would leave that worker bound to the HTTP request and every later hub
// publish — programs, system variables, connectivity, install mode, service and
// alarm messages — queued for a drain loop that has already exited. On a
// later reconnect the lifecycle passes its own run context, which is derived
// from the very same lifecycleCtx, so both paths agree.
func (s *mqttSupervisor) announceConnected(ctx context.Context, sw *mqttSwap) {
	if sw == nil || sw.lifecycle == nil {
		return
	}
	s.mu.Lock()
	hooks := make([]func(context.Context), len(s.onConnect))
	copy(hooks, s.onConnect)
	// From here on [mqttSupervisor.OnConnect] forwards to this generation
	// itself; everything registered before this point is in hooks.
	sw.hooksAttached = true
	s.mu.Unlock()
	runCtx := s.runContext(ctx)
	for _, fn := range hooks {
		sw.lifecycle.OnConnect(fn)
	}
	for _, fn := range hooks {
		fn(runCtx)
	}
}

// runContext returns the context long-lived work this supervisor starts must
// run on: the daemon-lifetime context [Start] captured, or fallback when the
// supervisor was never started (only a test constructs that state).
func (s *mqttSupervisor) runContext(fallback context.Context) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lifecycleCtx != nil {
		return s.lifecycleCtx
	}
	return fallback
}

// teardown runs the per-swap shutdown sequence in safe order:
// subscribers first (so no inbound message hits a half-torn-down
// bridge), then health probe (just a goroutine cancel), then the
// lifecycle (which disconnects the TCP socket).
func (s *mqttSupervisor) teardown(ctx context.Context, sw *mqttSwap) {
	if sw == nil {
		return
	}
	if sw.stopSubs != nil {
		sw.stopSubs()
	}
	if sw.cancelHealth != nil {
		sw.cancelHealth()
	}
	if sw.cancelStats != nil {
		sw.cancelStats()
	}
	// The sweep connection is its own socket and its own session, so the
	// lifecycle below does not reach it. A generation left behind with a live
	// sweep client would keep a second connection — and, after a failed
	// UNSUBSCRIBE, a broad wildcard — standing against the broker for the rest
	// of the process.
	sw.sweep.Close(ctx)
	if sw.lifecycle != nil {
		stopCtx := ctx
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 5*time.Second {
			var cancel context.CancelFunc
			stopCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
		}
		if err := sw.lifecycle.Stop(stopCtx); err != nil {
			s.logger.Warn("mqtt.supervisor.teardown.stop", slog.String("err", err.Error()))
		}
	}
}

// mqttReloadAdapter satisfies handlers.MQTTReloadService by re-assembling the
// effective config and calling mqttSupervisor.Swap. The boot config is
// captured as a last-resort fallback so the adapter still reloads when neither
// an assembler nor a file-watcher is wired.
type mqttReloadAdapter struct {
	sup     mqttSwapper
	deps    *reloadDeps
	bootCfg *config.Config
	logger  *slog.Logger
}

// mqttSwapper is the one supervisor capability the reload adapter needs.
// Naming it keeps the adapter's own logic — which config it hands over, and
// what it records afterwards — testable without standing up a broker stack.
type mqttSwapper interface {
	Swap(ctx context.Context, newCfg *config.Config) error
}

// newMQTTReloadAdapter binds the supervisor + deps bag into a service
// that the REST router can mount.
func newMQTTReloadAdapter(sup *mqttSupervisor, deps *reloadDeps, bootCfg *config.Config, logger *slog.Logger) *mqttReloadAdapter {
	if logger == nil {
		logger = slog.Default()
	}
	a := &mqttReloadAdapter{deps: deps, bootCfg: bootCfg, logger: logger}
	// Guard the typed-nil trap: assigning a nil *mqttSupervisor to the
	// interface field would produce a non-nil interface holding a nil pointer,
	// and the "supervisor unavailable" check in Reload would never fire.
	if sup != nil {
		a.sup = sup
	}
	return a
}

// Available reports whether there is a supervisor to reload.
//
// It exists because [newMQTTReloadAdapter] always returns a non-nil
// adapter — a nil supervisor becomes an adapter that answers every
// Reload with "supervisor unavailable". That is the right answer for an
// operator who asked for a reload explicitly, and the wrong one for the
// config-section save, where "this daemon has no MQTT stack" is not a
// failure to report but a section that simply takes effect at the next
// restart.
func (a *mqttReloadAdapter) Available() bool { return a != nil && a.sup != nil }

// Reload re-derives the effective config and asks the supervisor to swap,
// returning the wall-clock duration of the swap.
//
// The assembly must be fresh: an operator who edits north.mqtt in the SPA
// writes the DB-tier section, which no file-watcher event follows, so reading
// only the last recorded snapshot would rebuild the stack from the config the
// daemon booted with — the reload would appear to succeed while the broker
// link kept the previous credentials. On success the newly assembled config
// becomes the recorded snapshot so subsequent readers agree with the running
// stack.
func (a *mqttReloadAdapter) Reload(ctx context.Context) (time.Duration, error) {
	if a == nil || a.sup == nil {
		return 0, errors.New("mqtt.reload: supervisor unavailable")
	}
	cfg, fresh := a.deps.AssembleConfig(ctx)
	if cfg == nil {
		cfg = a.bootCfg
	}
	if cfg == nil {
		return 0, errors.New("mqtt.reload: no config snapshot available")
	}
	if !fresh {
		a.logger.Warn("mqtt.reload.stale_config",
			slog.String("effect", "reloading from the last recorded snapshot; section edits saved since boot may not be applied"))
	}
	start := time.Now()
	if err := a.sup.Swap(ctx, cfg); err != nil {
		return time.Since(start), err
	}
	a.deps.SetCurrentConfig(cfg)
	return time.Since(start), nil
}

// makeMQTTSubscriberBuilder returns a [SubscriberBuilder] that wires
// the MQTT birth-sync + command-subscriber subscribers against any
// (client, bridge) pair the supervisor presents — initial Start and
// every Swap go through the same path. The captured (reg, valueWriter,
// schedulesDomain, collector) live for the daemon's lifetime, so the
// closure is safe to retain across multiple stack generations.
func makeMQTTSubscriberBuilder(
	lifecycleCtx context.Context,
	reg *central.Registry,
	valueWriter *clientpkg.ValueWriter,
	schedulesDomain *adapter.SchedulesDomain,
	collector *metrics.MqttCollector,
	alarmSink *alarmMQTTSink,
	addonUpdater *addonupdate.Updater,
	selectionLabels mqtt.ValueListLabeler,
	logger *slog.Logger,
) SubscriberBuilder {
	return func(ctx context.Context, client mqtt.Client, bridge *mqtt.Bridge) (func(), error) {
		sub, ok := client.(mqtt.Subscriber)
		if !ok {
			// NoOp client has no Subscriber; nothing to wire.
			return func() {}, nil
		}
		// The birth replay is deliberately not bound to a context this
		// layer owns: the shared runtime detaches it from the delivery,
		// because a replay that dies with the message that triggered it
		// replays nothing. Close is the teardown: it cancels a replay still
		// running and closes the bridge's runtime for good, which is safe
		// because every swap builds a fresh bridge and stops this
		// generation's subscribers before the next one watches.
		//
		// Every early return from here on closes what it already built.
		birthSync := mqtt.NewBirthSync(sub, bridge, logger)
		if err := birthSync.Start(ctx); err != nil {
			birthSync.Close()
			return nil, fmt.Errorf("birth_sync.Start: %w", err)
		}
		// The labeler turns a localised siren tone or light effect the
		// operator picked in HA back into the wire token the device
		// speaks; without it those commands resolve to nothing.
		sink := adapter.NewMQTTCommandSink(reg, valueWriter).WithSelectionLabeler(selectionLabels)
		wpAdapter := scheduleWeekProfileSink{sd: schedulesDomain}
		cmdSub := mqtt.NewCommandSubscriber(sub, bridge.Topics(), sink, logger).
			WithCDPSink(sink).
			WithWeekProfileSink(wpAdapter).
			WithCombinedDPSink(sink).
			WithScheduleSwitchSink(sink).
			WithInstallModeSink(sink).
			// The `<central>` topic segment is TopicSafe-escaped on the
			// way out; the registry is what turns it back into the
			// configured name every sink is keyed on.
			WithCentralNames(reg).
			WithCollector(collector).
			// Capture the daemon-lifetime ctx (not the per-Start/Swap ctx,
			// which on a reload-triggered swap is request-scoped) so command
			// handlers cancel on shutdown but survive a broker swap.
			WithLifecycleContext(lifecycleCtx).
			// `<base>/maintenance/set/{loglevel,restart}` (ADR 0083, spec §7),
			// served by the bridge's instance publisher on this plane's router.
			WithMaintenance(bridge.Instance())
		// The alarm sink is a concrete pointer so the nil case is a clean
		// pointer check — passing a typed-nil through the interface would
		// make the subscriber treat the alarm plane as wired.
		if alarmSink != nil {
			cmdSub = cmdSub.WithAlarmSink(alarmSink)
		}
		// Same nil-pointer-check rationale as the alarm sink above.
		addonSink := newAddonUpdateMQTTSink(addonUpdater)
		if addonSink != nil {
			cmdSub = cmdSub.WithAddonUpdateSink(addonSink)
		}
		if err := cmdSub.Start(ctx); err != nil {
			// Close deliberately does not take this ctx. It unsubscribes
			// every route the failed Start had put up, and an UNSUBSCRIBE
			// sent under a context that is about to be cancelled — a
			// reload's, on the error path — never reaches the broker.
			cmdSub.Close() //nolint:contextcheck // teardown must outlive the caller's ctx; see Close
			birthSync.Close()
			return nil, fmt.Errorf("command_subscriber.Start: %w", err)
		}

		// Add-on self-update (ADR 0057): one daemon-level HA `update`
		// entity, re-published on every broker (re)connect like the hub
		// singletons. OnChange is (re-)subscribed here rather than once at
		// daemon boot because the callback must publish through THIS
		// bridge instance — a broker swap builds a fresh bridge, and the
		// teardown this closure returns drops the previous subscription
		// before Swap installs the new one, so no publisher ever targets a
		// stale bridge.
		var addonUnsub func()
		if addonUpdater != nil {
			disco := bridge.DefaultBuilder()
			if disco == nil {
				disco = mqtt.NewDefaultDiscoveryBuilder(bridge.Topics(), "")
			}
			_ = bridge.PublishHubDiscovery(ctx, disco.BuildAddonUpdateDiscovery())
			publishState := func(st addonupdate.Status) {
				inProgress := st.State == addonupdate.StateChecking ||
					st.State == addonupdate.StateDownloading ||
					st.State == addonupdate.StateInstalling
				if err := bridge.PublishAddonUpdateState(lifecycleCtx, st.CurrentVersion, st.LatestVersion, inProgress); err != nil {
					logger.Warn("mqtt.publish_addon_update_state", slog.String("err", err.Error()))
				}
			}
			publishState(addonUpdater.Status())
			addonUnsub = addonUpdater.OnChange(publishState)
		}

		// The teardown closes both subscribers explicitly: each owns
		// goroutines that exit only on Close, and every stack swap builds a
		// fresh pair. The command plane runs the commands it accepted for at
		// most the shared router's stop budget; the birth replay is
		// cancelled. The addon-update OnChange subscription is bound to the
		// Updater rather than to the mqtt client, so it needs its own
		// unsubscribe.
		//
		// The teardown deliberately takes no context. The command plane's
		// Close unsubscribes before it drains, and an UNSUBSCRIBE sent under
		// a context a shutdown has already cancelled never reaches the broker
		// — see CommandSubscriber.Close.
		return func() { //nolint:contextcheck // teardown must outlive the caller's ctx
			if addonUnsub != nil {
				addonUnsub()
			}
			cmdSub.Close()
			birthSync.Close()
		}, nil
	}
}

// logConnectFailure records everything needed to place a rejected CONNECT
// without touching the broker or the daemon's config: which broker was dialled,
// under which identity and dialect, and — decisively — whether a username and
// password were actually on the wire.
//
// A broker answers a missing credential and a wrong one with the same
// "Not authorized (0x87)", so the error alone cannot distinguish "the operator
// typed the wrong password" from "the daemon sent none". Only the presence
// flags separate those, and they are what turns that ambiguity into a
// one-line diagnosis. Presence and length only — never the secret itself,
// since these lines end up in support logs and diagnostic bundles.
func logConnectFailure(logger *slog.Logger, cfg config.NorthMQTT, err error) {
	if logger == nil {
		return
	}
	protocol := cfg.ProtocolVersion
	if protocol == "" {
		protocol = "5"
	}
	logger.Error("mqtt.connect.failed",
		slog.String("err", err.Error()),
		slog.String("broker", redactBrokerURL(cfg.BrokerURL)),
		slog.String("client_id", cfg.ClientID),
		slog.String("protocol_version", protocol),
		slog.Bool("username_set", cfg.Username != ""),
		slog.Bool("password_set", cfg.Password != ""),
		slog.Int("password_len", len(cfg.Password)))
}

// redactBrokerURL renders a broker URL for a log line without its
// credentials.
//
// The userinfo is split off as [url.Parse] splits it, at the LAST `@` before
// the host, so a password with an `@` in it (`user:p@ss@broker`) is masked
// whole rather than cut at its own `@`. A URL without a scheme
// (`user:pass@host:1883`) parses with the user name as its scheme and the
// rest as an opaque part; everything up to its last `@` is masked. A URL
// that does not parse is not logged at all: there is no telling which part
// of it is the secret.
func redactBrokerURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<unparsable broker_url>"
	}
	if u.User == nil {
		if i := strings.LastIndex(rawURL, "@"); i >= 0 && strings.Contains(u.Opaque, "@") {
			return "***@" + rawURL[i+1:]
		}
		return rawURL
	}
	u.User = nil
	rest := u.String()
	scheme := u.Scheme + "://"
	return scheme + "***@" + strings.TrimPrefix(rest, scheme)
}

// PublishLatency summarises how long the live broker connection is taking to
// acknowledge publishes. An empty summary means one of three things, and the
// Samples/Total pair tells them apart: no stack is active, the deployment
// publishes at QoS 0 (nothing is measurable), or nothing has been published
// yet. None of them is an error.
func (s *mqttSupervisor) PublishLatency() mqtt.LatencyStats {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		return mqtt.LatencyStats{}
	}
	return cur.publishLatency.Stats()
}
