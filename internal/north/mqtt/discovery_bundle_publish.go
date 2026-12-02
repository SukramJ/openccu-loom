// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package mqtt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hapublisher "sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
)

// publishDeviceBundle puts one node's whole discovery document on the broker,
// in the only order Home Assistant accepts.
//
// The order is not a preference, and it is not this daemon's to keep any
// more. Measured against a live instance (ADR 0070, amendment of
// 2026-09-10), publishing a bundle while a per-entity config for the same
// unique id is still retained is refused:
//
//	WARNING [mqtt.entity] Received a conflicting MQTT discovery message …
//	previously discovered on topic homeassistant/sensor/…/config; the
//	conflicting discovery message was received on topic
//	homeassistant/device/…/config
//
// A log line on the consumer's side is the entire signal. That measurement
// is now written beside the code that acts on it, in
// [hapublisher.Runtime.PublishBundle]: it retracts the superseded per-entity
// topics first, aborts before the bundle if a retraction fails, and skips
// the pair entirely when the document has not moved. The one difference from
// what this daemon did by hand is that a superseded topic is retracted once
// per process rather than on every change of the document — after the first
// retraction the broker holds nothing there, and a boot that rewrites a
// device forty times used to send forty rounds of them.
//
// What is left here is what the runtime deliberately did not take: the store
// lookup, the per-central counters and the per-component validity count.
//
// The runtime contains the document before it publishes it (see
// [discoveryRuntimeConfig]): a component Home Assistant would refuse is
// withheld, the rest is published. The store keeps the withheld component as
// rendered, so it stays declared here and is never turned into a
// platform-only tombstone — the store writes one only for an object a
// producer explicitly retracted. A tombstone would delete the entity and its
// registry entry; an omitted key leaves Home Assistant's entity as it was.
func (b *Bridge) publishDeviceBundle(ctx context.Context, centralName, nodeID string, store *discoveryBundleStore) error {
	if !b.cfg.HADiscoveryEnabled || store == nil {
		return nil
	}
	bundle, ok := store.Bundle(nodeID)
	if !ok {
		return nil
	}
	// The hub card is split over one document per hub node, each with the
	// central's device block; Home Assistant merges them into one device,
	// which is the intent, so they share it explicitly. No other document
	// does: a physical device has exactly one.
	bundle.SharedDevice = isHubNode(bundle.NodeID) && isCentralDevice(bundle.Device)
	b.rememberBundleCentral(bundle.NodeID, centralName)
	retracted, err := b.retractMovedBundle(ctx, centralName, bundle)
	if err != nil {
		return fmt.Errorf("publish bundle %s: %w", nodeID, err)
	}
	published, err := b.pub.PublishBundle(ctx, bundle)
	if err == nil {
		b.rememberBundleDevice(bundle)
	}
	if err != nil {
		if retracted {
			// The old document is gone and the new one did not land, so the
			// node has no entities in Home Assistant until its next change or
			// the next birth replay publishes it again.
			b.logger.Warn("mqtt.bundle.moved_publish_failed",
				slog.String("central", centralName),
				slog.String("node", bundle.NodeID),
				slog.String("err", err.Error()),
				slog.String("effect", "the device's entities are absent from Home Assistant until the document is published again"))
		}
		b.incPublishErrors(centralName)
		if errors.Is(err, hadiscovery.ErrUnpublishable) {
			// Nothing reached the broker, so this is the only place the
			// components that made the document unpublishable are counted.
			b.countInvalidComponents(centralName, bundle)
		}
		return fmt.Errorf("publish bundle %s: %w", nodeID, err)
	}
	if !published {
		return nil
	}
	b.countInvalidComponents(centralName, bundle)
	b.incDiscoverySent(centralName)
	return nil
}

// retractMovedBundle clears a node's document before one for another device
// replaces it.
//
// A document has room for one device, and which one depends on the entities
// the store holds: with sub-devices off, a schedule entity's block describes
// a device of its own, and the physical device takes the document over once
// one of its own entities arrives. Outside a batch the two arrive as two
// publishes, so the node's topic first carries the schedule's device and then
// the physical one. The publisher runtime refuses the second document while
// the first is still its own — Home Assistant would otherwise keep the first
// device beside the second, silently — and expects the move to go through a
// retraction. Retracting first lets the entities come back on the device the
// store now names; their unique ids are unchanged, so Home Assistant restores
// their registry entries: removing an entity keeps it in the registry's
// deleted_entities, keyed on (domain, platform, unique_id), and creating one
// with the same key takes its name, area, labels, options and, when it is
// still free, its entity_id back
// (homeassistant/helpers/entity_registry.py:1685-1710 and :1827-1845 at core
// 2026.11.3).
//
// It reports whether it retracted, so a failed publish after it can say
// that the node is now absent from Home Assistant.
func (b *Bridge) retractMovedBundle(ctx context.Context, centralName string, bundle *hadiscovery.Bundle) (bool, error) {
	b.mu.Lock()
	prev, ok := b.bundleDevice[bundle.NodeID]
	b.mu.Unlock()
	if !ok || sharesIdentifier(prev, bundle.Device.Identifiers) {
		return false, nil
	}
	if err := b.pub.Retract(ctx, hapublisher.BundleConfigTopic(naming.DiscoveryTopicPrefix, bundle.NodeID)); err != nil {
		b.incPublishErrors(centralName)
		return false, fmt.Errorf("retract the document of device %v: %w", prev, err)
	}
	b.mu.Lock()
	delete(b.bundleDevice, bundle.NodeID)
	b.mu.Unlock()
	return true, nil
}

// isCentralDevice reports whether a document's device block is a central's
// hub card: its one identifier is a [centralDeviceIdentifier] and it has no
// connection. The prefix alone could match a physical device of a central
// named `central`, whose scoped identifier starts the same way, which is
// why the caller also asks [isHubNode].
func isCentralDevice(dev hadiscovery.DeviceInfo) bool {
	return len(dev.Identifiers) == 1 && len(dev.Connections) == 0 &&
		strings.HasPrefix(dev.Identifiers[0], centralDeviceIdentifierPrefix)
}

// hubNodeKinds are the hub nodes [hubNodeID] names, each one document of
// the central's hub card.
var hubNodeKinds = []string{"central", "connectivity", "messages", "programs", "system", "sysvars"}

// isHubNode reports whether a (scoped) node id is one of a central's hub
// nodes. A device node id ends in the device's address, which none of the
// kinds spells.
func isHubNode(nodeID string) bool {
	for _, kind := range hubNodeKinds {
		if strings.HasSuffix(nodeID, "_"+kind) {
			return true
		}
	}
	return false
}

// rememberBundleDevice records the device identifiers of the document just
// handed to the runtime, for [Bridge.retractMovedBundle].
func (b *Bridge) rememberBundleDevice(bundle *hadiscovery.Bundle) {
	if len(bundle.Device.Identifiers) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bundleDevice == nil {
		b.bundleDevice = map[string][]string{}
	}
	b.bundleDevice[bundle.NodeID] = append([]string(nil), bundle.Device.Identifiers...)
}

// sharesIdentifier reports whether two identifier lists name one device, as
// Home Assistant's device registry decides it: any identifier in common.
// With no identifier on either side there is nothing to compare.
func sharesIdentifier(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	for _, id := range a {
		if slices.Contains(b, id) {
			return true
		}
	}
	return false
}

// countInvalidComponents raises mqtt_discovery_invalid once per component
// Home Assistant would refuse or alter: every component [hadiscovery.Inspect]
// attributes a finding to, error or warning.
//
// Per component rather than per document, because that is the granularity at
// which Home Assistant decides: a component's own schema failure costs that
// entity (homeassistant/components/mqtt/entity.py:324-347), an unknown key is
// stripped from it (extra=REMOVE_EXTRA), and a missing platform or unique_id,
// which would refuse the whole document, is withheld by the runtime's
// containment instead. The bundle counted is the one rendered, before
// containment, so a withheld component is counted here and only here.
//
// It stays on this side of the ADR 0070 boundary because it is a metrics
// policy rather than publish mechanics. It runs on a document the runtime
// reports as actually published, so a boot that re-renders an unchanged
// fleet raises the counter once per distinct document rather than once per
// call — which is what the dedup gate used to buy it here.
func (b *Bridge) countInvalidComponents(centralName string, bundle *hadiscovery.Bundle) {
	findings := hadiscovery.Inspect(bundle, hadiscovery.InspectOptions{Ignore: discoveryKeysHomeAssistantIgnores})
	seen := map[string]bool{}
	for _, f := range findings {
		if f.Component == "" || seen[f.Component] {
			continue
		}
		seen[f.Component] = true
		b.incDiscoveryInvalid(centralName)
	}
}

// rememberBundleCentral records which central a node's document belongs to,
// for [Bridge.logContained].
func (b *Bridge) rememberBundleCentral(nodeID, centralName string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bundleCentral == nil {
		b.bundleCentral = map[string]string{}
	}
	b.bundleCentral[nodeID] = centralName
}

// logContained is the runtime's [hapublisher.Config.OnContained] hook: one
// warning per withheld component, naming the central, the device, the
// component and the finding kinds that withheld it.
//
// It only logs. The counter is raised by [Bridge.countInvalidComponents]
// once per distinct published document; the hook runs on every publish
// call, an unchanged document included, so counting here as well would
// count a withheld component twice and again on every re-render.
func (b *Bridge) logContained(nodeID string, c *hadiscovery.Containment) {
	if c == nil || len(c.Withheld) == 0 {
		return
	}
	b.mu.Lock()
	centralName := b.bundleCentral[nodeID]
	b.mu.Unlock()
	device := ""
	if c.Bundle != nil {
		device = c.Bundle.Device.Name
	}
	for _, key := range c.Findings.FailingComponents() {
		if _, withheld := c.Withheld[key]; !withheld {
			continue
		}
		errs := c.Findings.ForComponent(key).Errors()
		kinds := make([]string, 0, len(errs))
		reasons := make([]string, 0, len(errs))
		for _, f := range errs {
			kinds = append(kinds, string(f.Kind))
			reasons = append(reasons, f.Message)
		}
		b.logger.Warn("mqtt.discovery.component_withheld",
			slog.String("central", centralName),
			slog.String("node_id", nodeID),
			slog.String("device", device),
			slog.String("component", key),
			slog.String("kind", strings.Join(kinds, ",")),
			slog.String("reason", strings.Join(reasons, "; ")))
	}
}
