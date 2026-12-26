// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"fmt"
	"log/slog"

	hapublisher "sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"
)

// runtimeQoS states one of this daemon's configured QoS levels in the shared
// publisher's own [hapublisher.QoS] vocabulary.
//
// It exists because the two types disagree about what zero means. A
// [QoSProfile] field is the wire byte, so `QoS.State` is literally `0` and
// that is the level this daemon has always published its state plane at
// ([DefaultQoS]). In the shared publisher, `0` is [hapublisher.QoSUnset] —
// "no opinion" — and every runtime type there reads it as QoS 1. Handing the
// byte straight over would therefore have raised the whole state plane from
// at-most-once to at-least-once on the first boot after this migration:
// a change to every publish's delivery guarantee, with no payload difference
// anywhere for a golden file to catch.
//
// go-hamqtt v0.27.0 added [hapublisher.QoSAtMostOnce] for exactly this, so
// that "unset" and "deliberately QoS 0" stop being the same value. This
// function is the one place the translation happens, and
// TestEveryMovedStatePublishIsAtMostOnce reads the level back off the
// transport call rather than trusting it.
//
// An unrecognised level panics HERE, naming the value. Returning
// [hapublisher.QoSUnset] for it — which this function used to do, on the
// stated belief that the shared constructors would refuse it — is the one
// answer that cannot work: [hapublisher.StateConfig]'s resolution applies
// `QoS.Or(default)` BEFORE any validation, so `QoSUnset` is precisely the
// value that never reaches a check, and it resolves to QoS 1. The default
// arm therefore delivered the silent 0 -> 1 promotion this function exists
// to prevent, for the one input nobody vetted. A panic at the composition
// root, where a bad level is cheap and loud, is what the comment always
// promised.
func runtimeQoS(q QoS) hapublisher.QoS {
	switch q {
	case QoS0:
		return hapublisher.QoSAtMostOnce
	case QoS1:
		return hapublisher.QoSAtLeastOnce
	case QoS2:
		return hapublisher.QoSExactlyOnce
	default:
		panic(fmt.Sprintf("mqtt: unrecognised QoS level %d in BridgeConfig.QoS", int(q)))
	}
}

// newStatePublisher builds the shared state publisher the daemon-level and
// hub planes publish through.
//
// What it adds over a bare client call is the mqtt-smarthome 2.0 status
// object (ADR 0083) with a dedup gate on its `val` and `hm` extension — never
// on `ts`, so a value re-reported unchanged is not republished — the `lc`
// memory, an index of the retained topics this process holds a value for,
// and one renderer: [hapublisher.StatePublisher.PublishStatus]. The
// per-datapoint plane is deliberately NOT on it: its `ts` and `lc` come off
// the CCU event, and every event is published, so it renders the same
// [hapublisher.StatusObject] itself (see [Bridge.PublishSlotState]).
//
// [hapublisher.StateConfig.ExtensionKey] is `hm`, this daemon's one
// project-extension key. [hapublisher.StateConfig.Encoding] is left at its
// zero value: it selects what [hapublisher.StatePublisher.PublishValue]
// renders, and no path in this daemon calls that.
//
// [hapublisher.StateConfig.CommandFilters] carries this daemon's own command
// filter set, so a state publish that would land inside one of its own
// subscriptions is refused with [hapublisher.ErrStateCommandCollision]
// instead of being echoed back into a command handler. That is the hazard
// this daemon actually shipped once — program state mirrored onto the
// program's own `…/trigger` topic, running the program on the CCU on every
// boot and every hub republish, with nothing in the logs.
//
// It used to be unset for want of an accessor. The filters are a pure
// function of the topic base ([commandFilters]), which is what lets the guard
// be armed here, with the [Bridge], rather than waiting for the supervisor to
// build a command subscriber for this stack generation. The sweep
// TestEveryStatePlaneIsDisjointFromCommandSubscriptions stays: it covers all
// six planes including the per-datapoint one, which does not publish through
// this publisher and therefore is not covered by this guard.
func newStatePublisher(b *Bridge, logger *slog.Logger) *hapublisher.StatePublisher {
	return hapublisher.NewStatePublisher(
		hagomqtt.Split(b.client, lateSubscriber{b: b}),
		hapublisher.StateConfig{
			// Stated, not inherited. [hapublisher.StateFor] would take the
			// runtime's QoS, which is this daemon's *discovery* QoS 1, and
			// silently raise the state plane with it.
			QoS: runtimeQoS(b.cfg.QoS.State),
			// The pulse planes do not publish through here yet, but the
			// default is stated for the same reason the state level is: a
			// pulse is QoS 0 by this daemon's policy, not by omission.
			PulseQoS:     hapublisher.QoSAtMostOnce,
			ExtensionKey: statusExtKey,
			// See the paragraph above: the runtime half of the
			// state-vs-command disjointness invariant.
			CommandFilters: commandFilters(b.cfg.Base),
			Logger:         logger,
		},
	)
}

// runtimeGate is the one thing [Bridge.ResetRuntimeGates] needs from a dedup
// gate: the ability to stop suppressing what it remembers.
//
// It is an interface, and the bridge holds the gates as a list, so that
// "every gate is reset on reconnect" is a property of the construction
// rather than of a reader remembering to extend a sequence of nil checks.
// The shape is not theoretical: the per-CCU reachability gate was added as
// the third gate on this bridge and none of the four call sites of this
// method learned about it, which left every CCU-scoped hub entity
// permanently unavailable after any broker restart that lost its retained
// store.
type runtimeGate interface{ Reset() }

// ResetRuntimeGates opens every dedup gate on this bridge without forgetting
// what it carries, so the next publish of each remembered topic goes out
// once even when its value has not changed.
//
// This is the reconnect call, and it is not optional. Every gate suppresses
// a repeat of the bytes the broker last accepted, which is right while the
// broker still holds them — and wrong the moment it does not. A broker
// restarted without a persistent retained store drops every retained state,
// every availability marker and every per-CCU reachability level while this
// process reconnects underneath; without this reset the gates would answer
// "already published" for bytes nothing holds any more, and every entity
// would sit blank, or wrongly available, until its value next happened to
// change. On a sensor that reports on change alone that is forever, and on
// the per-CCU gate of a healthy CCU it is forever by construction: its fold
// only moves when the CCU stops answering.
//
// It walks [Bridge.gates] rather than naming the gates, because naming them
// is what failed: a reset that a new plane has to be added to is a reset a
// new plane will be forgotten by, and the failure is silent in exactly the
// case the reset exists for. A gate built in [NewBridge] and not appended to
// that list is caught by TestEveryBridgeDedupGateIsRegisteredForReset.
//
// It is called from four places: [Bridge.AnnounceOnline], which the
// lifecycle runs on every successful (re)connect; the domain's own boot
// snapshot pass, next to the availability cache it clears for the identical
// reason; and the alarm and security planes' own connect hooks. More than
// once rather than once because the hooks are registered on different
// objects and their order is not fixed, and a reset is idempotent and cheap:
// it publishes nothing, it only stops the next publish being suppressed.
func (b *Bridge) ResetRuntimeGates() {
	if b == nil {
		return
	}
	for _, g := range b.gates {
		if g != nil {
			g.Reset()
		}
	}
}

// publishRuntimeStatus writes one retained daemon- or hub-plane status item
// through the shared state publisher — val as the status object's `val`, hm
// under the `hm` extension (nil omits it) — and keeps this daemon's own
// bookkeeping in step with what the broker actually accepted.
//
// The bookkeeping is split on the gate's answer on purpose. The retained
// topic index has to name the topic either way — a suppressed publish means
// the broker still holds the bytes, so the topic is still one this process
// owns and a retraction still has to reach it — while `messages_sent` counts
// messages, and a publish the gate swallowed is not one. Counting it would
// make the metric describe intent rather than traffic, which is the opposite
// of what an operator reads it for.
func (b *Bridge) publishRuntimeStatus(ctx context.Context, centralName, topic string, val, hm any) error {
	sent, err := b.state.PublishStatus(ctx, topic, hapublisher.Observation{Value: val, Ext: statusExt(hm)})
	if err != nil {
		b.incPublishErrors(centralName)
		return err
	}
	b.rememberRawTopic(topic)
	if sent {
		b.incMessagesSent(centralName)
	}
	return nil
}

// publishRuntimeState is [Bridge.publishRuntimeStatus] for a publisher that
// renders its value to bytes: a JSON document is the status object's `val`
// whole, a bare token is a JSON string. See [statusValue].
func (b *Bridge) publishRuntimeState(ctx context.Context, centralName, topic string, body []byte) error {
	return b.publishRuntimeStatus(ctx, centralName, topic, statusValue(body), nil)
}

// evictRuntimeState clears one retained daemon- or hub-plane topic and drops
// it from both indexes.
//
// Through [hapublisher.StatePublisher.Evict] rather than a zero-length
// publish, because the shared publisher refuses an empty payload on the
// publish path with [hapublisher.ErrEmptyStatePayload] — a retraction is a
// deletion, not a state, and reaching it by handing over no bytes is how
// this daemon's own nil-valued sysvar used to delete its entity. Evict is
// the way to say it deliberately.
func (b *Bridge) evictRuntimeState(ctx context.Context, centralName string, topics ...string) error {
	if err := b.state.Evict(ctx, topics...); err != nil {
		b.incPublishErrors(centralName)
		return err
	}
	for _, t := range topics {
		b.forgetRawTopic(t)
		b.incMessagesSent(centralName)
	}
	return nil
}
