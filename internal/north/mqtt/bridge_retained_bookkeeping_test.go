// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
	pload "github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestRetractRawStateForDeviceClearsEveryDeviceScopedPublisher pins that
// every retained raw-plane topic a device can own is cleared when the device
// disappears.
//
// Retraction finds a topic only if the publisher recorded it in the
// address-scoped index, and the boot-time orphan sweep only recognises the
// `<iface>/<addr>/<ch>/<bucket>/<PARAM>` shape — so a publisher that skips
// the bookkeeping leaves its retained payload on the broker forever after an
// unpair, and raw-plane consumers keep reading the removed device's last
// known firmware state, week profile or schedule.
func TestRetractRawStateForDeviceClearsEveryDeviceScopedPublisher(t *testing.T) {
	t.Parallel()

	const (
		central = "ccu01"
		iface   = "HmIP-RF"
		addr    = "AABBCCDD1122"
	)
	ctx := context.Background()

	cases := []struct {
		name    string
		publish func(t *testing.T, b *Bridge) string
	}{
		{
			name: "update",
			publish: func(t *testing.T, b *Bridge) string {
				t.Helper()
				if err := b.PublishUpdateState(ctx, central, iface, addr, pload.StatePayload(map[string]any{"firmware": "1.0.0"})); err != nil {
					t.Fatalf("PublishUpdateState: %v", err)
				}
				return b.topics.DeviceUpdateState(central, iface, addr)
			},
		},
		{
			name: "week_profile",
			publish: func(t *testing.T, b *Bridge) string {
				t.Helper()
				if err := b.PublishWeekProfileState(ctx, central, iface, addr, 1, "P2"); err != nil {
					t.Fatalf("PublishWeekProfileState: %v", err)
				}
				return b.topics.WeekProfileState(central, iface, addr, 1)
			},
		},
		{
			name: "schedule_state",
			publish: func(t *testing.T, b *Bridge) string {
				t.Helper()
				if err := b.PublishScheduleEntityState(ctx, central, iface, addr, 1, 3); err != nil {
					t.Fatalf("PublishScheduleEntityState: %v", err)
				}
				return b.topics.ScheduleEntityState(central, iface, addr, 1)
			},
		},
		{
			name: "schedule_attrs",
			publish: func(t *testing.T, b *Bridge) string {
				t.Helper()
				if err := b.PublishScheduleEntityAttrs(ctx, central, iface, addr, 1, map[string]any{"slots": 3}); err != nil {
					t.Fatalf("PublishScheduleEntityAttrs: %v", err)
				}
				return b.topics.ScheduleEntityAttrs(central, iface, addr, 1)
			},
		},
		{
			name: "schedule_switch",
			publish: func(t *testing.T, b *Bridge) string {
				t.Helper()
				if err := b.PublishScheduleSwitchState(ctx, central, iface, addr, 1, "p1", true); err != nil {
					t.Fatalf("PublishScheduleSwitchState: %v", err)
				}
				return b.topics.ScheduleSwitchState(central, iface, addr, 1, "p1")
			},
		},
		{
			name: "combined_timer",
			publish: func(t *testing.T, b *Bridge) string {
				t.Helper()
				if err := b.PublishCombinedState(ctx, central, iface, addr, 1, "duration", "30"); err != nil {
					t.Fatalf("PublishCombinedState(duration): %v", err)
				}
				return b.topics.CombinedState(central, iface, addr, 1, "duration")
			},
		},
		{
			name: "combined_sensor",
			publish: func(t *testing.T, b *Bridge) string {
				t.Helper()
				if err := b.PublishCombinedState(ctx, central, iface, addr, 1, "hs_color", `{"h":1}`); err != nil {
					t.Fatalf("PublishCombinedState(hs_color): %v", err)
				}
				return b.topics.CombinedState(central, iface, addr, 1, "hs_color")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mp := &mockPublisher{}
			b := NewBridge(BridgeConfig{Base: "loom", RawEnabled: true, CentralName: central}, mp)

			topic := tc.publish(t, b)
			before := len(mp.publications())

			b.RetractRawStateForDevice(ctx, central, iface, addr)

			var retracted *publishRecord
			for _, p := range mp.publications()[before:] {
				if p.topic == topic {
					retracted = &p
					break
				}
			}
			if retracted == nil {
				t.Fatalf("removal left the retained payload on %q", topic)
			}
			if retracted.payload != "" {
				t.Fatalf("retract %q: payload = %q, want empty", topic, retracted.payload)
			}
			if !retracted.retain {
				t.Fatalf("retract %q: must be a retained publish", topic)
			}
		})
	}
}

// TestRetractRawStateForDeviceMatchesMixedCaseAddresses pins the raw
// retraction against the one class of address a CCU spells in mixed case.
//
// Every raw topic is written with the address upper-cased, while the
// removal event carries the CCU's own spelling — `HmIP-RCV-1`,
// `BidCoS-RF`, `BidCoS-Wir`. A case-sensitive needle matched none of
// their retained topics, so the virtual remote's last button state and
// its `/config` companion stayed on the broker reading `available: true`
// while its availability topic said the device was gone.
func TestRetractRawStateForDeviceMatchesMixedCaseAddresses(t *testing.T) {
	t.Parallel()

	const (
		central = "ccu01"
		iface   = "HmIP-RF"
		addr    = "HmIP-RCV-1" // the CCU's spelling of the virtual remote
	)
	ctx := context.Background()
	mp := &mockPublisher{}
	b := NewBridge(BridgeConfig{Base: "loom", RawEnabled: true, CentralName: central}, mp)

	slot := pload.TopicSlot{Address: addr, Channel: 1, Bucket: pload.BucketValues, Parameter: "PRESS_SHORT"}
	if err := b.PublishSlotState(ctx, central, iface, slot, pload.PerDPState{Value: true, Available: true}); err != nil {
		t.Fatalf("PublishSlotState: %v", err)
	}
	stateTopic := b.topics.SlotState(central, iface, slot)
	before := len(mp.publications())

	b.RetractRawStateForDevice(ctx, central, iface, addr)

	var found bool
	for _, p := range mp.publications()[before:] {
		if p.topic == stateTopic {
			found = true
			if p.payload != "" || !p.retain {
				t.Fatalf("retract %q: payload=%q retain=%v, want an empty retained publish", stateTopic, p.payload, p.retain)
			}
		}
	}
	if !found {
		t.Fatalf("removal left the retained payload on %q", stateTopic)
	}
	b.mu.Lock()
	_, stillTracked := b.rawTopics[stateTopic]
	b.mu.Unlock()
	if stillTracked {
		t.Fatalf("%q is still in the raw-topic index after retraction", stateTopic)
	}
}

// TestHubDiscoveryRetractionLeavesTheDeclaredSet pins that retracting a hub
// entity — the empty-payload publish the hub publisher emits when the CCU
// operator deletes a program or a system variable — removes the topic from the
// `declared` set instead of parking an empty entry there.
//
// The set is what the retained-orphan sweeps treat as "the entities this build
// drives" and what the HA-birth replay re-publishes. A retracted entity left in
// it shields its own topic from the sweep forever and makes every replay push
// an empty payload to a topic the broker no longer retains.
func TestHubDiscoveryRetractionLeavesTheDeclaredSet(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mp := &mockPublisher{}
	b := NewBridge(BridgeConfig{Base: "loom", HADiscoveryEnabled: true}, mp)
	item := DiscoveryItem{
		Component: "button", NodeID: "ccu01_hub_program", ObjectID: "morning_press",
		Payload: []byte(`{"name":"Morning"}`), OK: true,
	}
	topic := b.topics.DiscoveryConfig(item.Component, item.NodeID, item.ObjectID)

	if err := b.PublishHubDiscovery(ctx, item); err != nil {
		t.Fatalf("PublishHubDiscovery: %v", err)
	}
	if !isDeclared(b, topic) {
		t.Fatalf("%q is not in the declared set after the config was published", topic)
	}

	retraction := item
	retraction.Payload = nil
	if err := b.PublishHubDiscovery(ctx, retraction); err != nil {
		t.Fatalf("PublishHubDiscovery (retraction): %v", err)
	}
	if got := len(mp.publications()); got != 2 {
		t.Fatalf("publications = %d, want 2 (the retraction was swallowed by the dedup gate)", got)
	}
	if isDeclared(b, topic) {
		t.Fatalf("%q is still in the declared set after its config was retracted", topic)
	}

	before := len(mp.publications())
	if err := b.RepublishDiscovery(ctx); err != nil {
		t.Fatalf("RepublishDiscovery: %v", err)
	}
	if got := len(mp.publications()) - before; got != 0 {
		t.Fatalf("republished topics = %d, want 0 (the retracted entity was resurrected)", got)
	}
}

// failingPublisher fails every publish whose topic contains failFor, so a
// test can model a broker outage or an open circuit breaker that affects
// part of the traffic only.
type failingPublisher struct {
	mockPublisher
	failFor string
}

var errPublishRefused = errors.New("broker refused the publish")

func (f *failingPublisher) Publish(ctx context.Context, topic string, payload []byte, qos QoS, retain bool, opts ...PublishOption) error {
	if f.failFor != "" && strings.Contains(topic, f.failFor) {
		return errPublishRefused
	}
	return f.mockPublisher.Publish(ctx, topic, payload, qos, retain, opts...)
}

// TestPublishDiscoveryRepublishesAfterAFailedPublish pins that the dedup
// cache reflects what the broker accepted, not what the daemon attempted.
//
// The production publisher sits behind a publish-only circuit breaker: a
// broker outage during the boot snapshot fails every discovery publish. If
// the payload were cached anyway, the identical payload rebuilt from the next
// value event would hit the dedup gate and publish nothing — the entity would
// stay absent from Home Assistant until an operator restarted HA.
func TestPublishDiscoveryRepublishesAfterAFailedPublish(t *testing.T) {
	t.Parallel()

	mp := &failingPublisher{failFor: "homeassistant/"}
	b := NewBridge(BridgeConfig{Base: "loom", HADiscoveryEnabled: true}, mp)
	ctx := context.Background()
	payload := []byte(`{"name":"Bücherregal"}`)

	if err := b.publishDiscovery(ctx, "ccu01", "switch", "ccu01_aabb", "ch1_state", payload); err == nil {
		t.Fatal("publishDiscovery: want the broker error, got nil")
	}

	mp.failFor = ""
	if err := b.publishDiscovery(ctx, "ccu01", "switch", "ccu01_aabb", "ch1_state", payload); err != nil {
		t.Fatalf("publishDiscovery (broker back): %v", err)
	}
	if got := len(mp.publications()); got != 1 {
		t.Fatalf("publishes after the broker returned = %d, want 1 (the failed payload was cached as declared)", got)
	}
}

// TestPublishSlotConfigRepublishesAfterAFailedPublish is the raw-plane twin
// of the discovery dedup cache: a `meta` companion whose publish failed
// must be retried, not suppressed as already-published.
func TestPublishSlotConfigRepublishesAfterAFailedPublish(t *testing.T) {
	t.Parallel()

	mp := &failingPublisher{failFor: "/meta/"}
	b := NewBridge(BridgeConfig{Base: "loom", RawEnabled: true, CentralName: "ccu01"}, mp)
	ctx := context.Background()
	slot := pload.TopicSlot{Address: "AABBCCDD1122", Channel: 1, Bucket: pload.BucketValues, Parameter: "LEVEL"}
	cfg := pload.ConfigPayload(map[string]any{"min": 0, "max": 100})

	if err := b.PublishSlotConfig(ctx, "ccu01", "HmIP-RF", slot, cfg); err == nil {
		t.Fatal("PublishSlotConfig: want the broker error, got nil")
	}

	mp.failFor = ""
	if err := b.PublishSlotConfig(ctx, "ccu01", "HmIP-RF", slot, cfg); err != nil {
		t.Fatalf("PublishSlotConfig (broker back): %v", err)
	}
	if got := len(mp.publications()); got != 1 {
		t.Fatalf("publishes after the broker returned = %d, want 1 (the failed payload was cached)", got)
	}
}

// TestSlotConfigIsReseededAfterABrokerReconnect is the `/config` companion's
// half of the reconnect contract, and the reason [configCacheGate] exists.
//
// The bridge suppresses a `/config` publish whose bytes it has already put on
// the broker, which is right while the broker still holds them. A broker
// restarted without a persistent retained store holds none of them, and
// nothing rebuilds the bridge on that path — it is only rebuilt on a config
// reload. So without a reset the cache answers "already published" for bytes
// nothing holds, and because the payload is a static descriptor projection
// that changes only when the device's descriptors do, "until it next changes"
// means for the life of the process: every data point's descriptor companion
// stays empty, and every reader of min/max/value_list/unit reads nothing.
//
// This is the defect #811 fixed for the per-CCU reachability gate, one field
// below it in the same struct and left live.
func TestSlotConfigIsReseededAfterABrokerReconnect(t *testing.T) {
	t.Parallel()

	mp := &failingPublisher{}
	b := NewBridge(BridgeConfig{Base: "loom", RawEnabled: true, CentralName: "ccu01"}, mp)
	ctx := context.Background()
	slot := pload.TopicSlot{Address: "AABBCCDD1122", Channel: 1, Bucket: pload.BucketValues, Parameter: "LEVEL"}
	cfg := pload.ConfigPayload(map[string]any{"min": 0, "max": 100})

	if err := b.PublishSlotConfig(ctx, "ccu01", "HmIP-RF", slot, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seeded := len(mp.publications())
	if seeded != 1 {
		t.Fatalf("the seed never reached the broker: publishes = %d, want 1", seeded)
	}
	// Unchanged descriptors are suppressed while the broker holds the bytes.
	if err := b.PublishSlotConfig(ctx, "ccu01", "HmIP-RF", slot, cfg); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	if got := len(mp.publications()); got != seeded {
		t.Fatalf("an identical republish wrote %d messages, want 0 — the dedup gate is not gating", got-seeded)
	}

	// The broker restarts and loses its retained store; the daemon's
	// reconnect hooks run, and the snapshot pass re-offers the same bytes.
	b.ResetRuntimeGates()
	if err := b.PublishSlotConfig(ctx, "ccu01", "HmIP-RF", slot, cfg); err != nil {
		t.Fatalf("reseed: %v", err)
	}
	if got := len(mp.publications()); got != seeded+1 {
		t.Fatal("the `/config` companion was not republished after the reconnect, so the broker " +
			"holds no descriptor bytes for this data point and no reader ever sees min/max/" +
			"value_list/unit again for the life of the process")
	}
}

// TestAReconnectKeepsTheConfigTopicsThisProcessOwns pins the other half of
// that reset: it opens the gate without forgetting the topic set.
//
// The `/config` cache is two things at once. The payload is the dedup memory;
// the KEY is the index that tells the raw-orphan sweep which `/config` topics
// this process published and the device-removal path which ones to retract. A
// reset that cleared the map would open the gate correctly and, at the next
// sweep, evict every `/config` companion the bridge had just rewritten —
// turning a reconnect into a fleet-wide wipe of the descriptor plane.
func TestAReconnectKeepsTheConfigTopicsThisProcessOwns(t *testing.T) {
	t.Parallel()

	mp := &failingPublisher{}
	b := NewBridge(BridgeConfig{Base: "loom", RawEnabled: true, CentralName: "ccu01"}, mp)
	ctx := context.Background()
	slot := pload.TopicSlot{Address: "AABBCCDD1122", Channel: 1, Bucket: pload.BucketValues, Parameter: "LEVEL"}
	if err := b.PublishSlotConfig(ctx, "ccu01", "HmIP-RF", slot,
		pload.ConfigPayload(map[string]any{"min": 0, "max": 100})); err != nil {
		t.Fatalf("seed: %v", err)
	}
	topic := mp.publications()[0].topic

	b.ResetRuntimeGates()

	b.mu.Lock()
	_, owned := b.configCache[topic]
	b.mu.Unlock()
	if !owned {
		t.Errorf("the reconnect reset dropped %q from the `/config` index: the next orphan sweep "+
			"reads it as a topic no live model claims and evicts it, and a device removed "+
			"afterwards leaves its descriptor companions behind for good", topic)
	}
}

// TestRepublishDiscoveryContinuesPastAFailedTopic pins that the HA-birth
// replay is best-effort per topic. A breaker that is open for one topic must
// not abort the replay for every entity behind it — that would leave most of
// the fleet unavailable after a broker restart.
func TestRepublishDiscoveryContinuesPastAFailedTopic(t *testing.T) {
	t.Parallel()

	mp := &failingPublisher{}
	b := NewBridge(BridgeConfig{Base: "loom", HADiscoveryEnabled: true}, mp)
	ctx := context.Background()
	for _, object := range []string{"ch1_state", "ch2_state", "ch3_state"} {
		if err := b.publishDiscovery(ctx, "ccu01", "switch", "ccu01_aabb", object, []byte(`{"o":"`+object+`"}`)); err != nil {
			t.Fatalf("publishDiscovery(%s): %v", object, err)
		}
	}

	mp.failFor = "ch2_state"
	before := len(mp.publications())
	err := b.RepublishDiscovery(ctx)
	if err == nil {
		t.Fatal("RepublishDiscovery: want the failing topic reported, got nil")
	}
	if got := len(mp.publications()) - before; got != 2 {
		t.Fatalf("republished topics = %d, want 2 (the replay aborted on the first failure)", got)
	}
}

// TestRetractionForOneCentralLeavesTheOtherCentralsTopics pins the scope of
// device retraction on a daemon serving two CCUs.
//
// Device addresses are unique per CCU but not across CCUs: the virtual
// remote and the BidCoS pseudo devices carry the identical address on every
// one of them. An address-only match therefore reached the second CCU's
// live entities whenever the first CCU was deleted or had its cache reset —
// the entities vanished from Home Assistant, and their raw-plane state was
// blanked, until the next daemon restart republished them.
func TestRetractionForOneCentralLeavesTheOtherCentralsTopics(t *testing.T) {
	t.Parallel()

	const (
		centralA = "ccu-a"
		centralB = "ccu-b"
		iface    = "BidCos-RF"
		addr     = "BidCoS-RF" // repeats verbatim on every CCU
	)
	ctx := context.Background()
	mp := &mockPublisher{}
	b := NewBridge(BridgeConfig{
		Base: "loom", CentralName: centralA, CentralNames: []string{centralA, centralB},
		RawEnabled: true, HADiscoveryEnabled: true,
	}, mp)

	slot := pload.TopicSlot{Address: addr, Channel: 1, Bucket: pload.BucketValues, Parameter: "PRESS_SHORT"}
	discoveryTopics := map[string]string{}
	stateTopics := map[string]string{}
	for _, central := range []string{centralA, centralB} {
		if err := b.PublishSlotState(ctx, central, iface, slot,
			pload.PerDPState{Value: true, Available: true}); err != nil {
			t.Fatalf("%s: PublishSlotState: %v", central, err)
		}
		stateTopics[central] = b.topics.SlotState(central, iface, slot)

		nodeID := naming.NewDevicePathData(hmtypes.ParseWireInterfaceID(iface), addr).DiscoveryNodeID(central)
		if err := b.publishDiscovery(ctx, central, "event", nodeID, "1_press_short",
			[]byte(`{"name":"`+central+`"}`)); err != nil {
			t.Fatalf("%s: publishDiscovery: %v", central, err)
		}
		discoveryTopics[central] = b.topics.DiscoveryConfig("event", nodeID, "1_press_short")
	}
	if discoveryTopics[centralA] == discoveryTopics[centralB] {
		t.Fatalf("both centrals produced the same discovery topic %q — the fixture cannot show the scoping",
			discoveryTopics[centralA])
	}

	b.RetractDiscoveryForCentralDevice(ctx, centralA, addr)
	b.RetractRawStateForDevice(ctx, centralA, iface, addr)

	declaredA := isDeclared(b, discoveryTopics[centralA])
	declaredB := isDeclared(b, discoveryTopics[centralB])
	b.mu.Lock()
	_, rawA := b.rawTopics[stateTopics[centralA]]
	_, rawB := b.rawTopics[stateTopics[centralB]]
	b.mu.Unlock()

	if declaredA {
		t.Errorf("the removed central's discovery config %q survived", discoveryTopics[centralA])
	}
	if rawA {
		t.Errorf("the removed central's raw state topic %q survived", stateTopics[centralA])
	}
	if !declaredB {
		t.Errorf("removing %s retracted %s's discovery config %q", centralA, centralB, discoveryTopics[centralB])
	}
	if !rawB {
		t.Errorf("removing %s retracted %s's raw state topic %q", centralA, centralB, stateTopics[centralB])
	}

	cleared := map[string]bool{}
	for _, p := range mp.publications() {
		if p.retain && p.payload == "" {
			cleared[p.topic] = true
		}
	}
	if !cleared[discoveryTopics[centralA]] || !cleared[stateTopics[centralA]] {
		t.Errorf("the removed central's topics were not cleared on the broker: %v", cleared)
	}
	if cleared[discoveryTopics[centralB]] || cleared[stateTopics[centralB]] {
		t.Errorf("the surviving central's topics were cleared on the broker: %v", cleared)
	}
}

// TestRetractRawStateMatchesTheAddressSegmentOnly pins the retraction
// needle to the one segment the address actually occupies.
//
// The needle used to be `strings.Contains(topic, "/"+addr+"/")`, which
// matches the address at any depth. On a HomeMatic CCU that is not
// hypothetical: the virtual remote's device address is literally
// `BidCoS-RF`, the same string as the interface segment every wireless
// device publishes under. Removing that one pseudo device therefore
// blanked the retained state of every real BidCos-RF device on the CCU,
// and the entities went unavailable until the next daemon restart.
//
// The legacy mirror's `<addr>_<ch>_<param>` leaf and the hub subtree's
// sysvar names were reachable the same way.
func TestRetractRawStateMatchesTheAddressSegmentOnly(t *testing.T) {
	t.Parallel()

	const (
		central = "ccu-01"
		iface   = "BidCos-RF"
		// The virtual remote: its address collides with the interface
		// segment, case-insensitively.
		victim = "BidCoS-RF"
	)
	ctx := context.Background()
	mp := &mockPublisher{}
	b := NewBridge(BridgeConfig{
		Base: "loom", CentralName: central,
		RawEnabled: true, HADiscoveryEnabled: true,
	}, mp)

	// A real wireless device on the same interface — the bystander.
	bystander := pload.TopicSlot{Address: "VEQ0123456", Channel: 1, Bucket: pload.BucketValues, Parameter: "LEVEL"}
	if err := b.PublishSlotState(ctx, central, iface, bystander,
		pload.PerDPState{Value: 0.5, Available: true}); err != nil {
		t.Fatalf("PublishSlotState(bystander): %v", err)
	}
	bystanderTopic := b.topics.SlotState(central, iface, bystander)

	// The device being removed.
	own := pload.TopicSlot{Address: victim, Channel: 1, Bucket: pload.BucketValues, Parameter: "PRESS_SHORT"}
	if err := b.PublishSlotState(ctx, central, iface, own,
		pload.PerDPState{Value: true, Available: true}); err != nil {
		t.Fatalf("PublishSlotState(victim): %v", err)
	}
	ownTopic := b.topics.SlotState(central, iface, own)

	// A hub sysvar whose name happens to spell the address. Same needle,
	// same collision, different subtree.
	sysvarTopic := naming.MQTTHubSysvarState("loom", central, victim)
	if err := b.publishRawRetained(ctx, sysvarTopic, []byte("true")); err != nil {
		t.Fatalf("publishRawRetained(sysvar): %v", err)
	}

	b.RetractRawStateForDevice(ctx, central, iface, victim)

	b.mu.Lock()
	_, ownSurvived := b.rawTopics[ownTopic]
	_, bystanderSurvived := b.rawTopics[bystanderTopic]
	_, sysvarSurvived := b.rawTopics[sysvarTopic]
	b.mu.Unlock()

	if ownSurvived {
		t.Errorf("the removed device's own topic %q was not retracted", ownTopic)
	}
	if !bystanderSurvived {
		t.Errorf("a different device's topic %q was retracted — the address matched the interface segment", bystanderTopic)
	}
	if !sysvarSurvived {
		t.Errorf("hub sysvar topic %q was retracted by a device removal", sysvarTopic)
	}
	for _, s := range mp.sent {
		if s.topic == bystanderTopic && s.payload == "" {
			t.Errorf("a different device's retained state at %q was blanked on the broker", bystanderTopic)
		}
		if s.topic == sysvarTopic && s.payload == "" {
			t.Errorf("hub sysvar %q was blanked on the broker by a device removal", sysvarTopic)
		}
	}
}
