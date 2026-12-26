// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"

	hacatalog "sukramj.dev/go-ha-catalog"
	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"
)

// LastSeenEvent carries the per-device context for the "last seen"
// diagnostic sensor. Like [UpdateEvent] it is device-level: the entity
// names no channel.
type LastSeenEvent struct {
	// Central is the CCU identifier (required for topic scoping).
	Central string
	// Interface is the CCU interface identifier (e.g. "HmIP-RF").
	Interface string
	// DeviceAddress is the base device address (without channel suffix).
	DeviceAddress string
	// DeviceName is the human-readable device name used in the HA device block.
	DeviceName string
	// Model is the CCU device model string (e.g. "HmIP-eTRV-2").
	Model string
	// Device, when non-nil, is consulted by deviceDescriptor for the
	// `payload:"info"` map — same as Event.Device.
	Device any
}

// lastSeenEntityKey is the entity's key in the shared model and the
// `parameter` segment its unique id is derived from
// (`loom_<address>_last_seen`). A data point's unique id always carries a
// channel, so a device-level key cannot collide with one.
const lastSeenEntityKey = "last_seen"

// lastSeenValueTemplate reads the RFC 3339 time out of the status object
// [Bridge.PublishDeviceLastSeen] writes; Home Assistant's timestamp sensor
// parses that form natively.
const lastSeenValueTemplate = "{{ value_json.val }}"

// lastSeenTopicLayout renders the entity's topics through this daemon's
// own [TopicBuilder], for the reason [updateTopicLayout] gives: the slot
// pins one device, and the builder is the authority on how its topics are
// spelled.
type lastSeenTopicLayout struct {
	d       *DefaultDiscoveryBuilder
	ev      LastSeenEvent
	central string
}

// State implements the shared model's topic layout.
func (l lastSeenTopicLayout) State(hamodel.Slot) string {
	return l.d.TopicBuilder.DeviceLastSeen(l.central, l.ev.Interface, l.ev.DeviceAddress)
}

// Command implements the shared model's topic layout. The sensor reads
// only; nothing projects a command topic from it.
func (lastSeenTopicLayout) Command(hamodel.Slot) string { return "" }

// Availability implements the shared model's topic layout: the per-device
// availability topic every device entity on this daemon carries.
func (l lastSeenTopicLayout) Availability(hamodel.Slot) string {
	return l.d.TopicBuilder.DeviceAvailability(l.central, l.ev.Interface, l.ev.DeviceAddress)
}

// Bridge implements the shared model's topic layout.
func (l lastSeenTopicLayout) Bridge() string { return l.d.TopicBuilder.Connected() }

// BuildLastSeenDiscovery builds the HA Discovery `sensor` payload for one
// device's "last seen" entity: a timestamp sensor in the diagnostic
// category, disabled by default because most installations never look at
// it and every enabled one is a recorder row per report.
//
// The identity follows the firmware-update entity's
// ([DefaultDiscoveryBuilder.BuildUpdateDiscovery]): an unscoped unique id
// from the device address, a central-scoped node id, and the unique id as
// the entity-id seed.
//
// Returns DiscoveryItem{OK: false} when the device descriptor carries no
// identity, when the unique id cannot be scoped, or when rendering fails.
func (d *DefaultDiscoveryBuilder) BuildLastSeenDiscovery(centralName string, ev LastSeenEvent) DiscoveryItem {
	uniqueID, scoped := d.scopedUniqueID(centralName, ev.DeviceAddress, lastSeenEntityKey, "")
	if !scoped {
		return DiscoveryItem{}
	}
	nodeID := discoveryNodeID(centralName, ev.DeviceAddress)

	// No Channel, so the sub-device branch cannot fire: the time the
	// device was last heard belongs to the whole physical device.
	mockEv := Event{
		Central:       centralName,
		Interface:     ev.Interface,
		DeviceAddress: ev.DeviceAddress,
		DeviceName:    ev.DeviceName,
		Model:         ev.Model,
		Device:        ev.Device,
	}
	dev := modelDeviceFromInfo(deviceDescriptor(mockEv, d.hubURLFor(mockEv), d.SubDevicesEnabled, d.tr(subDeviceGroupLabelKey)))
	if dev == nil {
		return DiscoveryItem{}
	}

	entity := &hamodel.Basic{
		EntityKey:      lastSeenEntityKey,
		EntityPlatform: hacatalog.PlatformSensor,
		Description: hamodel.Description{
			// Relative to the device: Home Assistant prefixes the device
			// name when it composes the entity id.
			NameKey:       "discovery.last_seen",
			DeviceClass:   hamodel.DeviceClass(hacatalog.SensorDeviceClassTimestamp),
			Category:      hacatalog.EntityCategoryDiagnostic,
			Enabled:       new(false),
			ValueTemplate: lastSeenValueTemplate,
		},
		Binds: []hamodel.Binding{
			{
				Role: hamodel.RoleState, Mode: hamodel.Read,
				Slot: hamodel.S(dev.UID(), "", hamodel.BucketUnset, lastSeenEntityKey).In(centralName, ev.Interface),
			},
		},
	}

	ctx := updateDiscoveryContext{
		Layout:     lastSeenTopicLayout{d: d, ev: ev, central: centralName},
		Lang:       d.Locale,
		Enc:        hadiscovery.RawEncoding,
		Translator: d.tr,
		uniqueID:   uniqueID,
		nodeID:     nodeID,
	}

	comp, err := hadiscovery.RenderComponent(ctx, dev, entity, *BuildOriginInfo())
	if err != nil {
		return DiscoveryItem{}
	}
	buf, err := comp.EntityJSON()
	if err != nil {
		return DiscoveryItem{}
	}
	return DiscoveryItem{
		Component: string(HAComponentSensor),
		NodeID:    nodeID,
		ObjectID:  uniqueID,
		Payload:   buf,
		OK:        true,
	}
}

// PublishLastSeenDiscovery publishes the HA Discovery payload for a
// device's "last seen" entity, retained and deduplicated through the
// shared discovery cache. No-op when HA discovery is disabled or the
// builder declines the event.
func (b *Bridge) PublishLastSeenDiscovery(ctx context.Context, centralName string, ev LastSeenEvent) error {
	return b.announce(ctx, centralName, b.DescribeLastSeenDiscovery(centralName, ev), false)
}

// DescribeLastSeenDiscovery is the description for a device's "last seen"
// entity: the entity [Bridge.PublishLastSeenDiscovery] announces, or the
// reason there is none.
func (b *Bridge) DescribeLastSeenDiscovery(centralName string, ev LastSeenEvent) DiscoveryDescription {
	return b.describeItem(func(d *DefaultDiscoveryBuilder) DiscoveryItem { return d.BuildLastSeenDiscovery(centralName, ev) })
}
