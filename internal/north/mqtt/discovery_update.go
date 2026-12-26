// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"encoding/json"

	hacatalog "sukramj.dev/go-ha-catalog"
	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"

	"github.com/SukramJ/openccu-loom/internal/payload"
)

// UpdateEvent carries the per-device context needed to build discovery
// and state topics for an HA `update` entity. It is separate from the
// per-channel [Event] type because the update entity is device-level
// (no channel number).
type UpdateEvent struct {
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
	// Update is the firmware-update source. Must be non-nil: it is what
	// marks the device as updatable at all, and a device with no firmware
	// surface gets no entity.
	Update payload.HADiscoveryComponentBuilder
}

// updateEntityKey is the entity's key in the shared model and the
// `parameter` segment the unique id is derived from. The published
// `loom_<address>_update` spelling is a function of it, so it is a
// constant rather than a literal repeated at both call sites.
const updateEntityKey = "update"

// updateValueTemplate reads the installed version out of the four-field
// firmware document [Bridge.PublishUpdateState] publishes. The status item
// carries that document whole as its `val` (ADR 0083: a document without a
// primary value), so the template reaches into it.
const updateValueTemplate = "{{ value_json.val.firmware }}"

// updateLatestVersionTemplate reads the target version out of the same
// document. Home Assistant compares it against the installed version to
// decide whether the entity reports an available update.
const updateLatestVersionTemplate = "{{ value_json.val.latest_firmware }}"

// updateJSONAttributesTemplate republishes the whole firmware document as
// entity attributes, so an operator can inspect all four fields
// (firmware, latest_firmware, in_progress, firmware_update_state) from the
// entity rather than from the broker.
const updateJSONAttributesTemplate = hadiscovery.StatusAttributesTemplate

// updateDocumentTemplate hands Home Assistant's update platform the status
// object's `val` — a document in the platform's own state schema
// (installed_version, latest_version, in_progress) — as JSON, which the
// platform parses natively.
const updateDocumentTemplate = "{{ value_json.val | tojson }}"

// updateEntity is the per-device firmware updater on the shared model: a
// [hamodel.Basic] with one description and a single readable binding.
//
// It reads and never writes. Home Assistant's `update` entity would
// publish its install payload straight to the broker on a button press,
// and nothing in the daemon subscribes to that topic — a device flash is
// gated behind the operator-confirmed `POST /devices/{addr}/firmware/update`
// instead, for the same reason the CCU's own firmware update is. Declaring
// no writable binding is what keeps `command_topic` off the payload: the
// render pipeline projects that key from a write binding, and the `update`
// platform does accept it.
type updateEntity struct {
	hamodel.Basic

	stateTopic string
	title      string
}

// BuildDiscovery implements [hadiscovery.Builder] for the keys the model
// does not carry.
//
// All four are platform `update`'s own vocabulary —
// latest_version_topic, latest_version_template, title and
// display_precision — and belong in
// the platform's typed [hadiscovery.UpdateFields] rather than in a
// description that says what an entity is. `display_precision` is update's
// own spelling too: the model's Precision projects to
// `suggested_display_precision`, which this platform does not declare and
// Home Assistant would drop in silence.
func (e *updateEntity) BuildDiscovery(_ hadiscovery.Context, comp *hadiscovery.Component) error {
	comp.Fields = hadiscovery.UpdateFields{
		LatestVersionTopic:    e.stateTopic,
		LatestVersionTemplate: updateLatestVersionTemplate,
		Title:                 e.title,
		DisplayPrecision:      new(0),
	}
	return nil
}

// updateTopicLayout renders this plane's topics through this daemon's own
// [TopicBuilder], so the render pipeline produces exactly the strings
// already retained on the broker rather than a second spelling of them.
//
// The slot arguments are unused. An update entity pins one device, and
// [TopicBuilder] is the authority on how this daemon spells that device's
// update state, install and availability topics; deriving them from the
// slot again would be a second implementation of the same schema with
// nothing keeping the two in step.
type updateTopicLayout struct {
	d       *DefaultDiscoveryBuilder
	ev      UpdateEvent
	central string
}

// State implements the shared model's topic layout.
func (l updateTopicLayout) State(hamodel.Slot) string {
	return l.d.TopicBuilder.DeviceUpdateState(l.central, l.ev.Interface, l.ev.DeviceAddress)
}

// Command implements the shared model's topic layout.
//
// The entity declares no write binding, so nothing projects this string
// onto the payload. It still answers with the canonical install topic
// rather than the empty string, so the spelling has one home if the
// command path is ever wired.
func (l updateTopicLayout) Command(hamodel.Slot) string {
	return l.d.TopicBuilder.DeviceUpdateCommand(l.central, l.ev.Interface, l.ev.DeviceAddress)
}

// Availability implements the shared model's topic layout: the per-device
// availability topic, which is the second of the two entries every device
// entity on this daemon carries.
func (l updateTopicLayout) Availability(hamodel.Slot) string {
	return l.d.TopicBuilder.DeviceAvailability(l.central, l.ev.Interface, l.ev.DeviceAddress)
}

// Bridge implements the shared model's topic layout.
func (l updateTopicLayout) Bridge() string { return l.d.TopicBuilder.Connected() }

// updateDiscoveryContext is the render context for this plane: the
// standard one with this daemon's identity strings substituted.
//
// They are overridden because Home Assistant has no migration path for any
// of them, and this plane derives them two different ways from one event —
// the unique id (and the entity-id seed with it) from the device address
// alone, the node id from a slugged central plus that address. No single
// derivation could produce both.
type updateDiscoveryContext struct {
	hadiscovery.StdContext

	uniqueID string
	nodeID   string
}

// Availability implements [hadiscovery.Context]: the standard resolution,
// rewritten into the ADR 0083 vocabulary by [conventionAvailability].
func (c updateDiscoveryContext) Availability(dev *hamodel.Device, e hamodel.Entity) []hadiscovery.AvailabilityEntry {
	return conventionAvailability(c.StdContext.Availability(dev, e), c.Layout.Bridge())
}

// UniqueID implements [hadiscovery.Context] with the id this daemon
// already publishes. It carries no central for a hardware address, which is
// globally unique: scoping it would re-key every firmware-update entity on
// every fleet at once. Only an address that repeats across CCUs carries the
// central's serial (see [DefaultDiscoveryBuilder.scopedUniqueID]).
func (c updateDiscoveryContext) UniqueID(*hamodel.Device, hamodel.Entity) string {
	return c.uniqueID
}

// NodeID implements [hadiscovery.Context]. It is central-scoped, so the
// same device on two centrals publishes under two node ids.
func (c updateDiscoveryContext) NodeID(*hamodel.Device) string { return c.nodeID }

// ObjectID implements [hadiscovery.Context]. This plane is one that DOES
// publish an entity-id seed: `default_entity_id` is part of every update
// config. The seed is the unique id — the same string the discovery
// topic's object-id segment carries — and the pipeline prefixes the
// platform itself.
func (c updateDiscoveryContext) ObjectID(*hamodel.Device, hamodel.Entity) string {
	return c.uniqueID
}

// updateSlot is the coordinate of the device's firmware datapoint.
//
// The context renders every topic from the [TopicBuilder], so the slot's
// job here is to be a valid, stable coordinate carrying the read mode the
// render pipeline projects `state_topic` from. The channel is empty
// because the update entity is device-level — it is the one entity on this
// daemon that names no channel at all.
func updateSlot(dev *hamodel.Device, centralName string, ev UpdateEvent) hamodel.Slot {
	return hamodel.S(dev.UID(), "", hamodel.BucketUnset, updateEntityKey).
		In(centralName, ev.Interface)
}

// BuildUpdateDiscovery builds the HA Discovery `update` payload for one
// device's firmware-update entity.
//
// The payload is rendered by the shared model's per-entity discovery form
// ([hadiscovery.RenderComponent]), which attaches the device and origin
// blocks and omits `platform`.
//
// Returns DiscoveryItem{OK: false} when ev.Update is nil, when the device
// descriptor carries no identity, when the unique id cannot be scoped, or
// when rendering or marshalling fails.
func (d *DefaultDiscoveryBuilder) BuildUpdateDiscovery(centralName string, ev UpdateEvent) DiscoveryItem {
	if ev.Update == nil {
		return DiscoveryItem{}
	}
	// unique_id does three jobs — the entity key, the discovery topic's
	// object-id segment and the entity-id seed — and Home Assistant can
	// migrate none of them.
	uniqueID, scoped := d.scopedUniqueID(centralName, ev.DeviceAddress, updateEntityKey, "")
	if !scoped {
		return DiscoveryItem{}
	}
	nodeID := discoveryNodeID(centralName, ev.DeviceAddress)

	// Compose the Event-like value needed by deviceDescriptor. It carries
	// no Channel, so the sub-device branch cannot fire: the update entity
	// is device-level and has no channel to inspect a group on. That is
	// deliberate — an update entity re-homed onto a sub-device card would
	// report the firmware of the whole physical device from a slice of it.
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

	stateTopic := d.TopicBuilder.DeviceUpdateState(centralName, ev.Interface, ev.DeviceAddress)
	entity := &updateEntity{
		EntityKey:      updateEntityKey,
		EntityPlatform: hacatalog.PlatformUpdate,
		Description: hamodel.Description{
			// HA composes entity_id as `<device-slug>_<entity-name-slug>`,
			// so the entity `name` must NOT contain the device name again
			// (otherwise the slug stutters into
			// "update.alarmsirene_fl_alarmsirene_fl_firmware"). Keep the
			// name relative to the device and let HA prefix.
			NameKey:       "discovery.firmware",
			DeviceClass:   hamodel.DeviceClass(hacatalog.UpdateDeviceClassFirmware),
			Category:      hacatalog.EntityCategoryConfig,
			ValueTemplate: updateValueTemplate,
			// The whole firmware document, republished as entity
			// attributes so an operator can inspect all four fields
			// from the entity rather than from the broker.
			JSONAttributesTopic:    stateTopic,
			JSONAttributesTemplate: updateJSONAttributesTemplate,
		},
		Binds: []hamodel.Binding{
			{Role: hamodel.RoleState, Mode: hamodel.Read, Slot: updateSlot(dev, centralName, ev)},
		},
		stateTopic: stateTopic,
		// The title is the model string, not a translated label: it names
		// the firmware's product, and the CCU's model spelling is what an
		// operator matches against eQ-3's release notes.
		title: ev.Model + " Firmware",
	}

	ctx := updateDiscoveryContext{
		Layout: updateTopicLayout{d: d, ev: ev, central: centralName},
		Lang:   d.Locale,
		// The description's own template wins over the encoding, so
		// this decides nothing on this plane; it only says what an unset
		// template would have produced.
		Enc:        hadiscovery.RawEncoding,
		Translator: d.tr,
		uniqueID:   uniqueID,
		nodeID:     nodeID,
	}

	comp, err := hadiscovery.RenderComponent(ctx, dev, entity, *BuildOriginInfo())
	if err != nil {
		return DiscoveryItem{}
	}
	// EntityJSON, not json.Marshal: the component keeps its platform so the
	// caller can name the topic segment, and Home Assistant declares the key
	// on no platform -- its extra=REMOVE_EXTRA schemas would drop it with no
	// error on the wire and no log line.
	buf, err := comp.EntityJSON()
	if err != nil {
		return DiscoveryItem{}
	}
	return DiscoveryItem{
		Component: string(HAComponentUpdate),
		NodeID:    nodeID,
		ObjectID:  uniqueID,
		Payload:   buf,
		OK:        true,
	}
}

// PublishUpdateDiscovery publishes the HA Discovery payload for a
// device's firmware-update entity. The payload is retained and
// deduplicated through the same cache as all other discovery messages.
//
// No-ops when HA discovery is disabled on the bridge, when
// BuildUpdateDiscovery returns OK=false, or when no DefaultDiscoveryBuilder
// is wired.
func (b *Bridge) PublishUpdateDiscovery(ctx context.Context, centralName string, ev UpdateEvent) error {
	return b.announce(ctx, centralName, b.DescribeUpdateDiscovery(centralName, ev), false)
}

// DescribeUpdateDiscovery is the description for a device's firmware-update entity: the entity
// [Bridge.PublishUpdateDiscovery] announces, or the reason there is none.
func (b *Bridge) DescribeUpdateDiscovery(centralName string, ev UpdateEvent) DiscoveryDescription {
	return b.describeItem(func(d *DefaultDiscoveryBuilder) DiscoveryItem { return d.BuildUpdateDiscovery(centralName, ev) })
}

// PublishUpdateState publishes the firmware document to the per-device
// retained update state topic, as the `val` of its status object. The
// document's fields:
//
//   - firmware: the installed version
//   - latest_firmware: the target version
//   - in_progress: whether an update runs
//   - firmware_update_state: the CCU's state string
//
// A nil state is published as an empty document. No-op when the raw plane is
// disabled.
func (b *Bridge) PublishUpdateState(ctx context.Context, centralName, iface, address string, state payload.StatePayload) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	if state == nil {
		state = map[string]any{}
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	topic := b.topics.DeviceUpdateState(centralName, iface, address)
	return b.publishRawRetained(ctx, topic, body)
}
