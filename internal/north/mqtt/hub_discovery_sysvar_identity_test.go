// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// sysvarUID builds one sysvar discovery payload and returns its unique_id.
func sysvarUID(t *testing.T, spec HubSysvarSpec) string {
	t.Helper()
	b := NewDefaultDiscoveryBuilder(NewTopicBuilder("openccu-loom"), "ccu-01")
	b.SetHubInfoFor("ccu-01", HubInfo{Serial: "3014F711A0001234"})
	item := b.BuildSysvarDiscovery("ccu-01", spec)
	if !item.OK {
		t.Fatalf("expected an OK discovery item for %q", spec.Name)
	}
	var body map[string]any
	if err := json.Unmarshal(item.Payload, &body); err != nil {
		t.Fatalf("unmarshal payload for %q: %v", spec.Name, err)
	}
	uid, _ := body["unique_id"].(string)
	if uid == "" {
		t.Fatalf("no unique_id in the payload for %q", spec.Name)
	}
	return uid
}

// TestSysvarUniqueIDSurvivesPunctuationOnlyNameDifference pins the sysvar
// identity to the CCU's numeric variable id.
//
// The display name is not an identity. [routingkey.HubSlug] collapses
// punctuation and case, so two system variables whose names differ only there
// slugged to the same string and produced byte-identical unique_ids. Home
// Assistant keeps whichever discovery config arrived first and silently drops
// the other variable's entity; because the payload is retained on the broker,
// the loss outlives the daemon that caused it. Nothing on the daemon side
// noticed — both variables published happily to their own distinct state
// topics, and only the entity registry on the far side was one row short.
func TestSysvarUniqueIDSurvivesPunctuationOnlyNameDifference(t *testing.T) {
	t.Parallel()

	a := sysvarUID(t, HubSysvarSpec{Name: "Alarm: Küche", Vid: 4711, ValueType: hmenum.HubValueTypeFloat})
	b := sysvarUID(t, HubSysvarSpec{Name: "Alarm Küche", Vid: 4712, ValueType: hmenum.HubValueTypeFloat})

	if a == b {
		t.Errorf("two system variables collapsed onto one unique_id %q — Home Assistant\n"+
			"registers only the first and drops the second entity outright", a)
	}
}

// TestSysvarUniqueIDIgnoresARename pins the other half of the same decision:
// keying on the numeric id means an operator renaming a variable in the CCU
// WebUI keeps its Home Assistant entity, its history and every automation
// built on it. Under the old name-derived key a rename re-keyed the entity and
// orphaned all three.
func TestSysvarUniqueIDIgnoresARename(t *testing.T) {
	t.Parallel()

	before := sysvarUID(t, HubSysvarSpec{Name: "Heizung Bad", Vid: 9001, ValueType: hmenum.HubValueTypeFloat})
	after := sysvarUID(t, HubSysvarSpec{Name: "Heizung Badezimmer", Vid: 9001, ValueType: hmenum.HubValueTypeFloat})

	if before != after {
		t.Errorf("renaming a system variable re-keyed its entity: %q -> %q", before, after)
	}
}

// TestSysvarUniqueIDFallsBackToTheSlugWithoutAnID covers the spec built before
// the first hub scan has resolved ids. Keying such a sysvar on the literal 0
// would collide with every other unresolved one, which is strictly worse than
// the name-derived key it replaces, so the builder falls back.
func TestSysvarUniqueIDFallsBackToTheSlugWithoutAnID(t *testing.T) {
	t.Parallel()

	uid := sysvarUID(t, HubSysvarSpec{Name: "Alarm Küche", ValueType: hmenum.HubValueTypeFloat})
	slug := sysvarUID(t, HubSysvarSpec{Name: "Alarm-Küche", ValueType: hmenum.HubValueTypeFloat})

	if uid != slug {
		t.Fatalf("without an id both names should still slug alike: %q vs %q", uid, slug)
	}
	withID := sysvarUID(t, HubSysvarSpec{Name: "Alarm Küche", Vid: 12, ValueType: hmenum.HubValueTypeFloat})
	if withID == uid {
		t.Errorf("a resolved id must produce a different key than the slug fallback, both were %q", uid)
	}
}

// sysvarObjectID builds one sysvar discovery item and returns its object id.
func sysvarObjectID(t *testing.T, spec HubSysvarSpec) string {
	t.Helper()
	b := NewDefaultDiscoveryBuilder(NewTopicBuilder("openccu-loom"), "ccu-01")
	b.SetHubInfoFor("ccu-01", HubInfo{Serial: "3014F711A0001234"})
	item := b.BuildSysvarDiscovery("ccu-01", spec)
	if !item.OK {
		t.Fatalf("expected an OK discovery item for %q", spec.Name)
	}
	return item.ObjectID
}

// TestSysvarNamesWithoutLatinLettersKeepTheirOwnObjectIDs: a sysvar name the
// discovery slug keeps nothing of — Cyrillic, CJK, symbols alone — slugged
// to the shared `x`, so two of them on one central shared one config topic
// and Home Assistant kept only the entity published last. Each gets an
// object id of its own now; a name the slug can spell keeps its object id.
//
// Falsifiability: build the object id with the plain discovery slug and the
// two names collapse onto `x`.
func TestSysvarNamesWithoutLatinLettersKeepTheirOwnObjectIDs(t *testing.T) {
	t.Parallel()
	a := sysvarObjectID(t, HubSysvarSpec{Name: "Температура", Vid: 4711, ValueType: hmenum.HubValueTypeFloat})
	b := sysvarObjectID(t, HubSysvarSpec{Name: "温度", Vid: 4712, ValueType: hmenum.HubValueTypeFloat})
	if a == b || a == "x" || b == "x" {
		t.Errorf("object ids %q and %q: two sysvars without Latin letters must not share one", a, b)
	}
	if got := sysvarObjectID(t, HubSysvarSpec{Name: "Alarm Küche", Vid: 4713, ValueType: hmenum.HubValueTypeFloat}); got != "alarm_kueche" {
		t.Errorf("object id of a Latin name = %q, want the unchanged slug alarm_kueche", got)
	}
}

// legacySysvarItem builds a sysvar item on b's own builder, with a serial so
// the builder renders it.
func legacySysvarItem(t *testing.T, b *Bridge, name string, vid int) DiscoveryItem {
	t.Helper()
	disco := b.DefaultBuilder()
	if disco == nil {
		t.Fatal("bridge has no default discovery builder")
	}
	disco.SetHubInfoFor("ccu-01", HubInfo{Name: "ccu-01", Serial: "3014F711A0001234"})
	item := disco.BuildSysvarDiscovery("ccu-01", HubSysvarSpec{Name: name, Vid: vid, ValueType: hmenum.HubValueTypeFloat})
	if !item.OK {
		t.Fatalf("no discovery item for %q", name)
	}
	return item
}

// TestSysvarObjectIDMoveRetractsTheOldConfigFirst pins the order of the move
// from the shared `x` object id to `x_<hash>` in the per-entity form: the old
// config is cleared before the first config under the new id goes out, and
// only once per bridge. Home Assistant would otherwise see the new config
// while the old one still holds the entity, abort the add as a duplicate
// unique_id, and keep the entity missing after the old topic is swept.
//
// Falsifiability: a Latin name keeps its object id and retracts nothing; drop
// the retraction from PublishHubDiscovery and the first publish is the new
// config.
func TestSysvarObjectIDMoveRetractsTheOldConfigFirst(t *testing.T) {
	t.Parallel()
	b, pub := newTestBridge(t)
	ctx := context.Background()
	first := legacySysvarItem(t, b, "Температура", 4711)
	second := legacySysvarItem(t, b, "温度", 4712)
	if first.LegacyObjectID != "x" || second.LegacyObjectID != "x" {
		t.Fatalf("legacy object ids %q, %q, want x", first.LegacyObjectID, second.LegacyObjectID)
	}
	for _, item := range []DiscoveryItem{first, second, first} {
		if err := b.PublishHubDiscovery(ctx, item); err != nil {
			t.Fatalf("PublishHubDiscovery: %v", err)
		}
	}
	oldTopic := b.Topics().DiscoveryConfig(first.Component, first.NodeID, "x")
	newTopic := b.Topics().DiscoveryConfig(first.Component, first.NodeID, first.ObjectID)
	sent := pub.publications()
	firstNew, retractions := -1, 0
	for i, rec := range sent {
		if rec.topic == oldTopic && rec.retain && rec.payload == "" {
			retractions++
			if firstNew >= 0 {
				t.Errorf("the old config %s was retracted after the new one went out", oldTopic)
			}
		}
		if rec.topic == newTopic && rec.payload != "" && firstNew < 0 {
			firstNew = i
		}
	}
	if retractions != 1 {
		t.Errorf("%d retractions of %s, want exactly one before the first new config", retractions, oldTopic)
	}
	if firstNew < 0 {
		t.Fatalf("nothing was published on %s", newTopic)
	}

	latin, latinPub := newTestBridge(t)
	item := legacySysvarItem(t, latin, "Alarm Küche", 4713)
	if item.LegacyObjectID != "" {
		t.Errorf("a Latin name got the legacy object id %q", item.LegacyObjectID)
	}
	if err := latin.PublishHubDiscovery(ctx, item); err != nil {
		t.Fatal(err)
	}
	for _, rec := range latinPub.publications() {
		if rec.payload == "" {
			t.Errorf("a Latin name retracted %s", rec.topic)
		}
	}
}

// TestSysvarObjectIDMoveTombstonesTheOldKeyInTheDocument is the bundle form
// of the same move: the device document carries a platform-only entry for
// the old `x` key ahead of the new `x_<hash>` key, so Home Assistant removes
// the old entity before it adds the new one. The keys are encoded in order
// and `x` sorts first.
//
// Falsifiability: without the tombstone the document carries the new key
// alone and the old entity stays until it collides.
func TestSysvarObjectIDMoveTombstonesTheOldKeyInTheDocument(t *testing.T) {
	t.Parallel()
	b, pub := newTestBridge(t, func(c *BridgeConfig) { c.HADiscoveryBundles = true })
	item := legacySysvarItem(t, b, "Температура", 4711)
	if err := b.PublishHubDiscovery(context.Background(), item); err != nil {
		t.Fatalf("PublishHubDiscovery: %v", err)
	}
	sent := pub.publications()
	if len(sent) == 0 {
		t.Fatal("nothing published")
	}
	doc := sent[len(sent)-1].payload
	var parsed struct {
		Components map[string]map[string]any `json:"cmps"`
	}
	if err := json.Unmarshal([]byte(doc), &parsed); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if parsed.Components == nil {
		var long struct {
			Components map[string]map[string]any `json:"components"`
		}
		if err := json.Unmarshal([]byte(doc), &long); err != nil {
			t.Fatal(err)
		}
		parsed.Components = long.Components
	}
	old, ok := parsed.Components["x"]
	if !ok {
		t.Fatalf("the document carries no entry for the old key x: %s", doc)
	}
	if len(old) != 1 || (old["platform"] == nil && old["p"] == nil) {
		t.Errorf("the old key is %v, want a platform-only tombstone", old)
	}
	if _, ok := parsed.Components[item.ObjectID]; !ok {
		t.Fatalf("the document lacks the new key %s", item.ObjectID)
	}
	if strings.Index(doc, `"x":`) > strings.Index(doc, `"`+item.ObjectID+`":`) {
		t.Errorf("the tombstone for x comes after the new key in %s", doc)
	}
}

// TestLegacyObjectContestedFollowsTheKeySpace: in the per-entity form the
// platform is part of the topic, so only an owner of the same platform holds
// the legacy topic; in a device document every platform shares one key
// space, so any owner of the key does.
func TestLegacyObjectContestedFollowsTheKeySpace(t *testing.T) {
	t.Parallel()
	moved := DiscoveryItem{Component: "sensor", NodeID: "ccu-01_sysvars", ObjectID: "x_12345678", LegacyObjectID: "x", OK: true, Payload: []byte("{}")}
	sameSensor := DiscoveryItem{Component: "sensor", NodeID: "ccu-01_sysvars", ObjectID: "x", OK: true, Payload: []byte("{}")}
	aSwitch := DiscoveryItem{Component: "switch", NodeID: "ccu-01_sysvars", ObjectID: "x", OK: true, Payload: []byte("{}")}
	otherNode := DiscoveryItem{Component: "sensor", NodeID: "ccu-02_sysvars", ObjectID: "x", OK: true, Payload: []byte("{}")}

	perEntity, _ := newTestBridge(t)
	bundles, _ := newTestBridge(t, func(c *BridgeConfig) { c.HADiscoveryBundles = true })
	for _, tc := range []struct {
		name  string
		b     *Bridge
		owner DiscoveryItem
		want  bool
	}{
		{"per-entity, same platform", perEntity, sameSensor, true},
		{"per-entity, other platform", perEntity, aSwitch, false},
		{"per-entity, other node", perEntity, otherNode, false},
		{"document, other platform", bundles, aSwitch, true},
		{"document, other node", bundles, otherNode, false},
	} {
		if got := tc.b.LegacyObjectContested(moved, tc.owner); got != tc.want {
			t.Errorf("%s: contested = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestTheBridgeNeverClearsAKeyItHasPublishedLive pins the bridge's own guard,
// apart from the hub publisher's marks: a moved sysvar's legacy `x` is not
// cleared once this bridge has published a live config on it — an owner
// published before the model listed the moved sysvar. In the per-entity form
// that is the runtime's declared set, in a device document the live key.
//
// Falsifiability: drop the declared-topic check from retractLegacyObject and
// the per-entity case retracts the owner; drop the live-key check from
// Tombstone and the document removes it.
func TestTheBridgeNeverClearsAKeyItHasPublishedLive(t *testing.T) {
	t.Parallel()
	for _, bundles := range []bool{false, true} {
		b, pub := newTestBridge(t, func(c *BridgeConfig) { c.HADiscoveryBundles = bundles })
		ctx := context.Background()
		owner := legacySysvarItem(t, b, "x", 4710)
		moved := legacySysvarItem(t, b, "Температура", 4711)
		if owner.ObjectID != "x" || owner.LegacyObjectID != "" || moved.LegacyObjectID != "x" {
			t.Fatalf("fixture: owner %q/%q, moved legacy %q", owner.ObjectID, owner.LegacyObjectID, moved.LegacyObjectID)
		}
		for _, item := range []DiscoveryItem{owner, moved} {
			if err := b.PublishHubDiscovery(ctx, item); err != nil {
				t.Fatal(err)
			}
		}
		for _, rec := range pub.publications() {
			if !bundles && strings.HasSuffix(rec.topic, "/x/config") && rec.payload == "" {
				t.Errorf("per-entity: the live owner's config %s was retracted", rec.topic)
			}
			if bundles && strings.Contains(rec.payload, `"x":{"platform":"sensor"}`) {
				t.Errorf("document: the live key x was removed: %s", rec.payload)
			}
		}
	}
}

// TestTheContestedKeyIsRemovedInsideTheBootBatch pins the device-document
// form inside the boot batch, where a node's document goes out only at the
// flush: with the moved sysvar published first and its owner after it (an
// owner like `温 x` sorts after the Cyrillic name), a removal left in the
// store would be revived by the owner's put before the flush, and the flushed
// document would carry `x` and the moved key live side by side — the
// duplicate unique_id Home Assistant refuses. The removal goes out in a
// document of its own before the flush.
//
// Falsifiability: leave the moved sysvar's removal in the store only
// (Tombstone without the immediate publish) and no document removes `x`.
func TestTheContestedKeyIsRemovedInsideTheBootBatch(t *testing.T) {
	t.Parallel()
	b, pub := newTestBridge(t, func(c *BridgeConfig) { c.HADiscoveryBundles = true })
	ctx := context.Background()
	moved := legacySysvarItem(t, b, "Температура", 4711)
	owner := legacySysvarItem(t, b, "温 x", 4712)
	if owner.ObjectID != "x" || moved.LegacyObjectID != "x" {
		t.Fatalf("fixture: owner %q, moved legacy %q", owner.ObjectID, moved.LegacyObjectID)
	}
	// The hub publisher marks a contested owner this way.
	owner.LegacyObjectID = owner.ObjectID

	b.BeginBundleBatch()
	for _, item := range []DiscoveryItem{moved, owner} {
		if err := b.PublishHubDiscovery(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.FlushBundles(ctx); err != nil {
		t.Fatalf("FlushBundles: %v", err)
	}

	removed := false
	for _, rec := range pub.publications() {
		if !strings.HasPrefix(rec.topic, "homeassistant/device/") || rec.payload == "" {
			continue
		}
		if strings.Contains(rec.payload, `"x":{"platform":"sensor"}`) {
			removed = true
			continue
		}
		if !removed && (strings.Contains(rec.payload, `"x":{`) || strings.Contains(rec.payload, `"`+moved.ObjectID+`":{`)) {
			t.Fatalf("a document carried x or the moved key live before any removed x: %s", rec.payload)
		}
	}
	if !removed {
		t.Fatal("no document removed the contested key x")
	}
}

// TestALinkedHubEntityMovesBetweenTheHubAndItsDeviceDocument pins a device
// link that changes at runtime in the device-document form: a sysvar linked
// to a device moves from the hub document to the device's document, and
// back when the link goes, each time removed from the document it leaves
// before it is published at its new place, and never refused by the runtime.
//
// Falsifiability: skip the removal from the previous device document and
// the entity stays live there beside its re-add on the hub card.
func TestALinkedHubEntityMovesBetweenTheHubAndItsDeviceDocument(t *testing.T) {
	t.Parallel()
	b, pub := newTestBridge(t, func(c *BridgeConfig) { c.HADiscoveryBundles = true })
	ctx := context.Background()
	disco := b.DefaultBuilder()
	disco.SetHubInfoFor("ccu-01", HubInfo{Name: "ccu-01", Serial: "3014F711A0001234"})
	spec := HubSysvarSpec{Name: "Heizung", Vid: 4711, ValueType: hmenum.HubValueTypeFloat}
	unlinked := disco.BuildSysvarDiscovery("ccu-01", spec)
	spec.DeviceAddress = "0001ABCD"
	linked := disco.BuildSysvarDiscovery("ccu-01", spec)
	if linked.DeviceNodeID == "" || len(linked.HubFrame) == 0 {
		t.Fatalf("fixture: the linked item has no device placement: %+v", linked)
	}

	const hubDoc, devDoc = "homeassistant/device/ccu-01_sysvars/config", "homeassistant/device/ccu-01_0001abcd/config"
	live := func(topic, key string) bool {
		sent := pub.publications()
		for i := len(sent) - 1; i >= 0; i-- {
			if sent[i].topic == topic {
				var doc struct {
					Components map[string]map[string]any `json:"components"`
				}
				if err := json.Unmarshal([]byte(sent[i].payload), &doc); err != nil {
					t.Fatal(err)
				}
				c, ok := doc.Components[key]
				return ok && len(c) > 1
			}
		}
		return false
	}
	for step, item := range []DiscoveryItem{unlinked, linked, unlinked} {
		if err := b.PublishHubDiscovery(ctx, item); err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		onDevice := item.DeviceNodeID != ""
		if live(hubDoc, unlinked.ObjectID) == onDevice {
			t.Errorf("step %d: live in the hub document = %v, want %v", step, onDevice, !onDevice)
		}
		if live(devDoc, linked.DeviceObjectID) != onDevice {
			t.Errorf("step %d: live in the device document = %v, want %v", step, !onDevice, onDevice)
		}
	}
}

// TestALinkedHubEntityKeepsTheCentralLabelOnItsDeviceDocument: a linked hub
// entity published into its device's document labels that document with the
// device's central, as the device's own entities do, so its counters and
// log lines keep the central.
//
// Falsifiability: route it with an empty central and the document's central
// is overwritten with "".
func TestALinkedHubEntityKeepsTheCentralLabelOnItsDeviceDocument(t *testing.T) {
	t.Parallel()
	b, _ := newTestBridge(t, func(c *BridgeConfig) { c.HADiscoveryBundles = true })
	disco := b.DefaultBuilder()
	disco.SetHubInfoFor("ccu-01", HubInfo{Name: "ccu-01", Serial: "3014F711A0001234"})
	item := disco.BuildSysvarDiscovery("ccu-01", HubSysvarSpec{Name: "Heizung", Vid: 4711, ValueType: hmenum.HubValueTypeFloat, DeviceAddress: "0001ABCD"})
	if err := b.PublishHubDiscovery(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	node := naming.ScopedDiscoveryNodeID(b.topics.Base, item.DeviceNodeID)
	b.mu.Lock()
	got := b.bundleCentral[node]
	b.mu.Unlock()
	if got != "ccu-01" {
		t.Errorf("the device document %s is labelled %q, want ccu-01", node, got)
	}
}
