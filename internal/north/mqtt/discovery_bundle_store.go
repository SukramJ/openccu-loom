// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package mqtt

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"sync"

	hacatalog "sukramj.dev/go-ha-catalog"
	hadiscovery "sukramj.dev/go-hamqtt/discovery"
)

// discoveryBundleStore accumulates the components of one node so they can be
// published as a single retained document.
//
// It exists because the two forms of Home Assistant discovery need opposite
// shapes of the same information. The per-entity form is a stream: eight
// planes in this package — device datapoints, combined projections, channel
// aggregates, schedules, week profiles, the hub, the alarm panel, security —
// each emit one entity at a time as events arrive, and each publish is
// complete in itself. A device bundle is a document: every component of a
// node in one message, so one entity changing means republishing all of them.
//
// Nothing here publishes. The store is the seam between the streaming
// producers and a document consumer, and keeping it a plain value with no
// broker access is what lets the bundle shape be tested without a broker.
type discoveryBundleStore struct {
	mu    sync.Mutex
	nodes map[string]*bundleNode
}

// bundleNode is one node's accumulated document.
type bundleNode struct {
	device *hadiscovery.DeviceInfo
	origin *hadiscovery.Origin
	// components is keyed by object id, which is what the per-entity form
	// puts in the topic and what the bundle form puts in the `components`
	// map. Keeping the same key in both is what makes a component's identity
	// survive the migration.
	//
	// The value is the decoded per-entity body, not a typed Component. See
	// [discoveryBundleStore.Put].
	components map[string]map[string]any
	// platforms remembers each component's platform even after it is
	// removed. Home Assistant deletes a component from a bundle only when
	// its entry is present and carries a platform and nothing else — an
	// empty object leaves the entity in place — so a removal has to know
	// what the thing used to be.
	platforms map[string]string
	// removed are the object ids to publish as platform-only tombstones.
	removed map[string]struct{}
	// children are the node's Home Assistant child devices by their first
	// identifier, and childOf says which component sits on which. Like
	// platforms, childOf outlives a removal, so a tombstone is published on
	// the child device its entity was on.
	children map[string]hadiscovery.ChildDeviceInfo
	childOf  map[string]string
}

// hangsOn reports whether satellite names parent as its `via_device`.
func hangsOn(satellite, parent *hadiscovery.DeviceInfo) bool {
	return satellite.ViaDevice != "" && slices.Contains(parent.Identifiers, satellite.ViaDevice)
}

func newDiscoveryBundleStore() *discoveryBundleStore {
	return &discoveryBundleStore{nodes: map[string]*bundleNode{}}
}

// Put records one component under its node, from the exact bytes the
// per-entity form would have published for it.
//
// It takes the marshalled body rather than a typed
// [hadiscovery.Component] — which is what #758 chose — and the reason is
// arithmetic. The producers build a typed component and marshal it; there
// are 54 such construction sites across 11 files, and threading the typed
// value down to the publish would touch every one. Taking the body converts
// the whole fan-in at the single point they already funnel through.
//
// It is also the stronger contract. A component inside a bundle then carries
// byte-for-byte the keys and values the per-entity config carried, so the
// migration cannot quietly change an entity while re-shaping the document
// around it — which is the property the whole of step 13 has to preserve.
//
// The one cost is a JSON round-trip: an integer comes back as a float64 and
// is re-encoded from one. That is exact below 2^53, and no discovery key
// carries a larger number — the biggest are timestamps and message-expiry
// seconds.
//
// The device and origin blocks are lifted out here. A bundle carries them
// once at the top, and a component that repeated them would be describing a
// device inside a device. The per-entity form needs them on every config,
// which is why the producers set them and why this is where they come off
// again.
func (s *discoveryBundleStore) Put(nodeID, objectID, platform string, body []byte) error {
	if nodeID == "" || objectID == "" {
		return nil
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return fmt.Errorf("bundle store: %s/%s: %w", nodeID, objectID, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	node, ok := s.nodes[nodeID]
	if !ok {
		node = &bundleNode{
			components: map[string]map[string]any{},
			platforms:  map[string]string{},
			removed:    map[string]struct{}{},
			children:   map[string]hadiscovery.ChildDeviceInfo{},
			childOf:    map[string]string{},
		}
		s.nodes[nodeID] = node
	}
	// First writer wins for the frame. Every component of one node carries
	// the same device block, so a later one can only repeat it — but the
	// hub and alarm planes attach a *narrower* block to some of their
	// entities, and letting those overwrite would shrink the device Home
	// Assistant already knows.
	//
	// The child device is the one part of the block that is per component:
	// the per-entity form says "this entity sits on that child of the
	// device" inside the device block, and a document says it by listing
	// the component under the child (`child_devices`). So it comes off the
	// block before the block is kept, and is recorded against the
	// component — a block that kept it would be refused, with the whole
	// document.
	dev, hasDevice := decodeInto[hadiscovery.DeviceInfo](decoded["device"])
	delete(node.childOf, objectID)
	if hasDevice && dev.ChildDevice != nil && len(dev.ChildDevice.Identifiers) > 0 {
		id := dev.ChildDevice.Identifiers[0]
		node.children[id] = *dev.ChildDevice
		node.childOf[objectID] = id
	}
	dev.ChildDevice = nil
	// The one block that does replace the first: the device the kept block
	// names as its `via_device`. A document has room for one device, and a
	// component whose per-entity block describes a device of its own hung
	// on the node's device — the schedule, with sub-devices off — sits in
	// the node's document all the same. Kept because it arrived first, that
	// block would move every entity of the device onto it.
	if hasDevice && (node.device == nil || hangsOn(node.device, &dev) || fuller(node.device, &dev)) {
		node.device = &dev
	}
	if node.origin == nil {
		if org, ok := decodeInto[hadiscovery.Origin](decoded["origin"]); ok {
			node.origin = &org
		}
	}
	delete(decoded, "device")
	delete(decoded, "origin")

	node.components[objectID] = decoded
	if platform != "" {
		node.platforms[objectID] = platform
	}
	delete(node.removed, objectID)
	return nil
}

// Tombstone marks objectID deleted under nodeID with the given platform,
// whether or not this store ever held it: the entry an earlier build
// published under an object id this one no longer uses. Unlike [Remove] it
// needs no earlier [Put], because the component to delete was written by
// another process. A later Put of the same object id revives it.
func (s *discoveryBundleStore) Tombstone(nodeID, objectID, platform string) {
	if nodeID == "" || objectID == "" || platform == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	node, ok := s.nodes[nodeID]
	if !ok {
		node = &bundleNode{
			components: map[string]map[string]any{},
			platforms:  map[string]string{},
			removed:    map[string]struct{}{},
			children:   map[string]hadiscovery.ChildDeviceInfo{},
			childOf:    map[string]string{},
		}
		s.nodes[nodeID] = node
	}
	if _, live := node.components[objectID]; live {
		return
	}
	node.platforms[objectID] = platform
	node.removed[objectID] = struct{}{}
}

// TombstoneWithFrame is [Tombstone] for the key's own live owner, published
// before the owner is: it takes the document's device and origin from the
// owner's body when the node has none yet, so the document that removes the
// key can be rendered, and it marks the key removed only while it is not
// live. It reports whether it marked it.
func (s *discoveryBundleStore) TombstoneWithFrame(nodeID, objectID, platform string, body []byte) bool {
	if nodeID == "" || objectID == "" || platform == "" {
		return false
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	node, ok := s.nodes[nodeID]
	if !ok {
		node = &bundleNode{
			components: map[string]map[string]any{},
			platforms:  map[string]string{},
			removed:    map[string]struct{}{},
			children:   map[string]hadiscovery.ChildDeviceInfo{},
			childOf:    map[string]string{},
		}
		s.nodes[nodeID] = node
	}
	if _, live := node.components[objectID]; live {
		return false
	}
	if node.device == nil {
		if dev, ok := decodeInto[hadiscovery.DeviceInfo](decoded["device"]); ok {
			dev.ChildDevice = nil
			node.device = &dev
		}
	}
	if node.origin == nil {
		if org, ok := decodeInto[hadiscovery.Origin](decoded["origin"]); ok {
			node.origin = &org
		}
	}
	node.platforms[objectID] = platform
	node.removed[objectID] = struct{}{}
	return true
}

// fuller reports whether next describes the same device as kept and kept is
// only its bare identity: a hub entity linked to a physical device carries
// the device's identifier and the central as via_device, nothing more, and
// may reach the device's document before the device's own entities do.
// Their block is the device's description, so it replaces the bare one.
func fuller(kept, next *hadiscovery.DeviceInfo) bool {
	return kept.Name == "" && next.Name != "" && slices.Equal(kept.Identifiers, next.Identifiers)
}

// decodeInto re-reads one decoded sub-object into a typed value. The frame
// blocks are the only part of a component this store interprets rather than
// carries through, because they are the only part it has to move.
func decodeInto[T any](v any) (T, bool) {
	var out T
	obj, ok := v.(map[string]any)
	if !ok || len(obj) == 0 {
		return out, false
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return out, false
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, false
	}
	return out, true
}

// Remove marks a component deleted. It stays in the document as a
// platform-only entry, because that is the only thing Home Assistant reads as
// a deletion — dropping the key leaves the entity in place forever.
func (s *discoveryBundleStore) Remove(nodeID, objectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, ok := s.nodes[nodeID]
	if !ok {
		return
	}
	if _, known := node.platforms[objectID]; !known {
		// Never seen, so there is nothing for Home Assistant to delete and
		// no platform to name. A tombstone without one is an empty object,
		// which Home Assistant ignores.
		return
	}
	delete(node.components, objectID)
	node.removed[objectID] = struct{}{}
}

// Bundle renders the node's document, or reports false when the node has
// nothing to say.
//
// A node with only tombstones still renders: that is how the last entity of a
// device is retracted without abandoning the retained topic.
func (s *discoveryBundleStore) Bundle(nodeID string) (*hadiscovery.Bundle, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, ok := s.nodes[nodeID]
	if !ok || (len(node.components) == 0 && len(node.removed) == 0) {
		return nil, false
	}
	// Home Assistant refuses a bundle with no device block, and a bundle
	// whose device block has no identifiers registers a device under
	// nothing. Neither is worth publishing.
	if node.device == nil || len(node.device.Identifiers) == 0 {
		return nil, false
	}

	bundle := &hadiscovery.Bundle{
		NodeID:     nodeID,
		Device:     *node.device,
		Components: make(map[string]hadiscovery.Component, len(node.components)+len(node.removed)),
	}
	if node.origin != nil {
		bundle.Origin = *node.origin
	}
	// Extra is the whole body. It marshals flattened, so a component in the
	// bundle is exactly the per-entity body plus the `platform` key the
	// bundle form requires and the per-entity form has no place for.
	for k := range node.components {
		bundle.Components[k] = hadiscovery.Component{
			Platform: hacatalog.Platform(node.platforms[k]),
			Extra:    node.components[k],
		}
	}
	for k := range node.removed {
		bundle.Components[k] = hadiscovery.Component{Platform: hacatalog.Platform(node.platforms[k])}
	}
	// Sorted, so the document's `child_devices` list is the same bytes on
	// every publish and the publisher's hash dedup holds.
	for _, k := range bundle.Keys() {
		if id, ok := node.childOf[k]; ok {
			bundle.AssignChild(node.children[id], k)
		}
	}
	return bundle, true
}

// Nodes lists the node ids the store holds, in stable order.
func (s *discoveryBundleStore) Nodes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]string, 0, len(s.nodes))
	for k := range s.nodes {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LiveObjects lists the object ids of the node's components that are not
// tombstones, in stable order. A tombstone already tells Home Assistant the
// entity is gone, so only a live component has a retraction left to defer.
func (s *discoveryBundleStore) LiveObjects(nodeID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, ok := s.nodes[nodeID]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(node.components))
	for k := range node.components {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
