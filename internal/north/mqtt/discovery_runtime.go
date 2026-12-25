// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package mqtt

import (
	"context"
	"log/slog"

	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"
	hapublisher "sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"
	hatopic "sukramj.dev/go-hamqtt/topic"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
)

// newDiscoveryRuntime builds the shared publisher runtime this bridge keeps
// its retained discovery state in.
//
// The runtime owns what used to be `b.declared` and `b.announced`: the
// hash-dedup gate, the claim taken before a publish reaches the broker, the
// birth replay and the orphan sweep. ADR 0070 put it in the shared module
// precisely so the six consumers stop each keeping their own copy of those
// four maps and the ordering rules around them.
//
// What stays on this side is what is not policy: the per-central metric
// labels, the validity counter, the bundle batching and the ownership
// predicate the sweep is scoped by. Those are this daemon's, and the runtime
// takes a callback or a parameter for each rather than a guess.
func newDiscoveryRuntime(b *Bridge, logger *slog.Logger) *hapublisher.Runtime {
	return hapublisher.New(hagomqtt.Split(b.client, lateSubscriber{b: b}), discoveryRuntimeConfig(b, logger))
}

// discoveryRuntimeConfig is the runtime's configuration, split out from
// [newDiscoveryRuntime] so the one invariant it carries — that the status
// topic the runtime publishes to is the topic the declaring side renders
// for [hamodel.LevelBridge] — is assertable without a broker.
func discoveryRuntimeConfig(b *Bridge, logger *slog.Logger) hapublisher.Config {
	return hapublisher.Config{
		Prefix: naming.DiscoveryTopicPrefix,
		// The daemon's own availability topic, in the daemon's own tree —
		// the one the Last Will clears and every discovery payload's
		// `availability` entry names. Handing it to the runtime is what
		// makes [hapublisher.Runtime.Will] describe the will the composition
		// root actually configures; TestDiscoveryRuntimeWillMatchesLWT pins
		// the two together.
		StatusTopic: b.topics.Connected(),
		// …and the layout is what makes that literal checkable rather than
		// free-form. [hapublisher.New] compares the two and panics at the
		// composition root on a disagreement, which is the only place a
		// disagreement is cheap: this is the one string every entity's
		// availability list references, and under the default
		// `availability_mode: "all"` a single typo greys out the whole fleet
		// with nothing on the wire naming the cause.
		Layout: bridgeStatusLayout{base: b.topics.Base},
		QoS:    runtimeQoS(b.cfg.QoS.Discovery),
		// Empty leaves the runtime's default, Home Assistant's own
		// `homeassistant/status`.
		BirthTopic: b.cfg.BirthTopic,
		OnResync: func(replayed int, err error) {
			if err != nil {
				logger.Warn("mqtt.birth_sync.republish", slog.String("err", err.Error()))
				return
			}
			logger.Info("mqtt.birth_sync.republished", slog.Int("replayed", replayed))
		},
		// Containment publishes the document Home Assistant would accept
		// instead of the one rendered: a component it refuses — no
		// `platform`, an unsupported one, no `unique_id` — is withheld and
		// the rest of the device still arrives. Without it one such
		// component costs the whole device, because a missing platform or
		// unique_id refuses the document as a whole
		// (homeassistant/components/mqtt/schemas.py:194-227,
		// discovery.py:304-313), and a component that fails its own
		// platform schema would be refused by Home Assistant anyway
		// (mqtt/entity.py:324-347), so withholding it loses nothing.
		//
		// StripWarnings stays false. A strippable finding is a key Home
		// Assistant removes on receipt (the discovery schemas run with
		// extra=REMOVE_EXTRA) or a state class it only logs about, so
		// stripping it here would not change the entity Home Assistant
		// ends up with — it would only change the bytes on the wire, and
		// the per-entity and bundle forms are kept byte-identical per
		// component on purpose (see [discoveryBundleStore.Put]).
		//
		// The ignore set is the keys this daemon publishes deliberately,
		// so `translation_key` is neither withheld nor counted.
		Contain: &hadiscovery.ContainOptions{
			Ignore:        discoveryKeysHomeAssistantIgnores,
			StripWarnings: false,
		},
		OnContained: func(nodeID string, c *hadiscovery.Containment) {
			b.logContained(nodeID, c)
		},
		Logger: logger,
	}
}

// bridgeStatusLayout is the [hatopic.SmartHomeLayout] the publisher runtime
// is configured with. It answers which topic [hamodel.LevelBridge] is — the
// instance's `<base>/connected` — and, by being a SmartHomeLayout at all,
// switches the runtime into mqtt-smarthome 2.0's vocabulary: the Last Will
// and [Bridge.AnnounceOffline] write `0`, [Bridge.AnnounceOnline] republishes
// the level [hapublisher.Runtime.SetConnected] last set (ADR 0083).
//
// Its Bridge answer comes from [alarmBridgeStatusTopic], the derivation the
// daemon-level planes' own availability lists use, while the config's
// StatusTopic comes from [TopicBuilder.Connected]. That is the whole point of
// handing the runtime a layout at all: [hapublisher.New] compares the two
// and panics at the composition root on a disagreement, so if the second
// derivation ever stops agreeing with the first — a base normalised
// differently, a segment respelled — the daemon refuses to start instead of
// coming up with a fleet whose availability sources nobody writes to.
// Connected must equal Bridge too; the runtime refuses a layout where it
// does not.
//
// State, Command and Availability deliberately return the empty string. This
// layout is not a render layout and names no state, command or per-entity
// availability topic; the shared module's own rule is that a layout answering
// for a coordinate it does not own is worse than a compile error, because a
// deterministic topic nobody subscribes to looks like an answer.
type bridgeStatusLayout struct{ base string }

var _ hatopic.SmartHomeLayout = bridgeStatusLayout{}

// State implements [hatopic.Layout].
func (bridgeStatusLayout) State(hamodel.Slot) string { return "" }

// Command implements [hatopic.Layout].
func (bridgeStatusLayout) Command(hamodel.Slot) string { return "" }

// Availability implements [hatopic.Layout].
func (bridgeStatusLayout) Availability(hamodel.Slot) string { return "" }

// Bridge implements [hatopic.Layout].
func (l bridgeStatusLayout) Bridge() string { return alarmBridgeStatusTopic(l.base) }

// Connected implements [hatopic.SmartHomeLayout].
func (l bridgeStatusLayout) Connected() string { return alarmBridgeStatusTopic(l.base) }

// Info implements [hatopic.SmartHomeLayout].
func (l bridgeStatusLayout) Info() string { return NewTopicBuilder(l.base).Info() }

// Maintenance implements [hatopic.SmartHomeLayout].
func (l bridgeStatusLayout) Maintenance(item ...string) string {
	return NewTopicBuilder(l.base).Maintenance(item...)
}

// lateSubscriber is the subscribe side of the shared runtime. It resolves the
// bridge's subscribe clients at call time rather than at construction.
//
// [hagomqtt.Split] wants the publisher and the subscriber up front, and this
// bridge has only the first of them when [NewBridge] runs: production wires
// the subscribe path afterwards through [Bridge.WithSubscriber], because the
// publish path it was handed is a publish-only circuit-breaker decorator.
// Resolving per call also keeps the existing fallback — a publish client that
// happens to satisfy [Client], which is how the tests and the no-broker
// wiring reach it — in the one place that already decides it.
//
// The runtime subscribes for two reasons and each has its own client. The Home
// Assistant birth watch has to outlive every sweep window, so it stays on
// [Bridge.subscribeClient]: the sweep connection is torn down when a window
// closes and dropped outright when an UNSUBSCRIBE fails, so a birth watch on
// it would end silently and Home Assistant restarts would stop replaying
// discovery. Every other filter is the snapshot of a discovery sweep
// ([hapublisher.Runtime.Sweep]) and goes to [Bridge.cleanupSubscriber], as
// the bridge's own sweeps do.
type lateSubscriber struct{ b *Bridge }

// clientFor returns the client filter is subscribed on.
func (s lateSubscriber) clientFor(filter string) (Subscriber, bool) {
	if filter == s.b.BirthTopic() {
		return s.b.subscribeClient()
	}
	return s.b.cleanupSubscriber()
}

// Subscribe implements [Subscriber].
func (s lateSubscriber) Subscribe(
	ctx context.Context,
	filter string,
	qos QoS,
	handler MessageHandler,
	opts ...SubscribeOption,
) (SubscribeResult, error) {
	sub, ok := s.clientFor(filter)
	if !ok {
		return SubscribeResult{}, errCleanupClientLacksSubscribe
	}
	return sub.Subscribe(ctx, filter, qos, handler, opts...)
}

// Unsubscribe implements [Subscriber].
func (s lateSubscriber) Unsubscribe(ctx context.Context, filter string) error {
	sub, ok := s.clientFor(filter)
	if !ok {
		return errCleanupClientLacksSubscribe
	}
	return sub.Unsubscribe(ctx, filter)
}

// LastWill is the Last Will the daemon's availability policy assumes,
// rendered by the shared runtime from the same status topic
// [Bridge.AnnounceOnline] and [Bridge.AnnounceOffline] publish to.
//
// It is returned as data because a will belongs to CONNECT, and CONNECT
// happens before a bridge exists — the composition root builds the client
// first. So this is not what configures the will; it is what the will is
// checked against (TestConfiguredLastWillMatchesTheBridgePolicy), which is
// the half that actually failed in the family. Two reference bridges
// configure a will whose topic no published entity references, so the broker
// dutifully writes "offline" on a hard crash and every entity stays
// available forever, showing its last value. A will nobody reads is
// indistinguishable from no will at all.
//
// The QoS the runtime reports is deliberately not carried into the returned
// value: this daemon has always connected with the will at the CONNECT
// default, and raising it would change the wire for no measured gain.
func (b *Bridge) LastWill() (Will, error) {
	w, err := b.pub.Will()
	if err != nil {
		return Will{}, err
	}
	return Will{Topic: w.Topic, Payload: w.Payload, Retain: w.Retain}, nil
}
