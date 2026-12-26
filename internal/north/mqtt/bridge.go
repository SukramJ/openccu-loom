// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hapublisher "sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/openccu-loom/internal/metrics"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/model/naming"
	pload "github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// QoSProfile holds one QoS per topic category. The daemon leaves
// [BridgeConfig.QoS] empty, so [DefaultQoS] applies.
type QoSProfile struct {
	State     QoS
	Commands  QoS
	Discovery QoS
}

// DefaultQoS mirrors the policy documented in ADR 0011.
var DefaultQoS = QoSProfile{
	State:     QoS0,
	Commands:  QoS1,
	Discovery: QoS1,
}

// Every MQTT status item carries mqtt-smarthome 2.0's status object
// (`{"val": <v>, "ts": <ms>, "lc": <ms>, "hm": {…}}`, ADR 0083) — every
// consumer reads `value_json.val`.

// VisibilitySet is the narrow gate the bridge consults before each
// publish. A parameter that is not visible is silently dropped — no
// error, no MQTT message. Nil means "all visible" (no filter).
// Implement using [github.com/SukramJ/openccu-loom/internal/north/filter.Adapter]
// or any type with the same method.
type VisibilitySet interface {
	// VisibleForChannel reports whether (model, channelType, channelNo,
	// paramset, parameter) should be published. The channel number decides
	// the MASTER-paramset rules that vary per channel.
	VisibleForChannel(model, channelType string, channelNo int, paramset hmenum.ParamsetKey, p hmenum.Parameter) bool
}

// BridgeConfig controls which planes are active and the topic base.
type BridgeConfig struct {
	Base        string
	CentralName string
	// CentralNames lists every configured central, not just the default
	// one. The retained-orphan sweeps need the whole set: a topic that
	// carries a retired spelling of one CCU's name can be the live topic
	// of another CCU, and clearing it would blank a value the daemon
	// still publishes. Empty falls back to CentralName.
	//
	// It is the boot snapshot: prefer CentralNamesSupplier wherever the
	// caller can resolve the live fleet.
	CentralNames []string

	// CentralNamesSupplier resolves the centrals the daemon serves right
	// now. A CCU adopted at runtime never reaches the CentralNames
	// snapshot, so a sweep running after the adopt would judge that CCU's
	// live topics against a fleet it is not part of and clear them. When
	// set, it wins over CentralNames; a nil supplier, or one that returns
	// nothing, falls back to the snapshot.
	CentralNamesSupplier func() []string

	RawEnabled         bool
	HADiscoveryEnabled bool
	// HADiscoveryBundles publishes one retained document per device
	// (`homeassistant/device/<node_id>/config`) instead of one per entity.
	//
	// Off by default, and it must stay a decision an operator makes rather
	// than a default that arrives with an upgrade: switching it on migrates
	// every retained config on the broker, and switching it back off is a
	// second migration in the other direction. Home Assistant keeps the
	// entities across both — measured, see ADR 0070's amendment of
	// 2026-09-10 — but neither direction is free.
	HADiscoveryBundles bool

	// BirthTopic is where Home Assistant announces itself, as configured in
	// its MQTT integration's options; the birth replay listens there. Empty
	// means Home Assistant's default, [HABirthTopic].
	BirthTopic string

	// RetractUnscopedDiscovery lets the retained-config sweeps claim the
	// UNSCOPED node-id namespace (`<central-slug>_…`, `alarm`, `security`,
	// `daemon`) in addition to this daemon's own `<base-slug>_…` one.
	//
	// It is the migration switch for the node-id scope: a daemon that ran
	// under a non-default topic base before the scope existed wrote its
	// configs unscoped, and ADR 0068 obligation 3 says they must be
	// retracted rather than left as phantom entities. It is OFF by default
	// because an unscoped node id is indistinguishable from a live sibling's
	// — turning it on while a default-base daemon shares the broker deletes
	// that daemon's entities, and its device-registry rows with them. See
	// [discoveryNodePrefixes] for the full argument.
	//
	// Meaningless on the default base (the unscoped namespace is already
	// this daemon's own) and deletable once the fleet has been through one
	// release with it.
	RetractUnscopedDiscovery bool

	QoS              QoSProfile
	DiscoveryBuilder DiscoveryBuilder // optional, may be nil

	// SubDevicesEnabled puts each channel group of a multi-channel-group
	// device (HmIP-DRBLI4, HmIP-DRSI4, …), and a device's schedule, on a
	// Home Assistant child device of the device, instead of one flat
	// device with N×K entities. Needs Home Assistant 2026.11.0 or later.
	SubDevicesEnabled bool

	// LastSeenInterval is the shortest gap between two publishes of one
	// device's "last seen" item. The value moves on every report of the
	// device, so without a bound a chatty device would put a broker write
	// on the wire for each telegram. Zero or negative means
	// [DefaultLastSeenInterval].
	LastSeenInterval time.Duration

	// Locale selects the language of daemon-synthesised discovery names (e.g.
	// friendly names for CCU-auto-generated system variables). Passed to the
	// auto-created default discovery builder. Empty falls back to English.
	Locale string

	// Visibility, when non-nil, gates every PublishState call: if the
	// parameter is not visible the publish is silently skipped. Nil
	// disables the gate (all parameters pass through).
	Visibility VisibilitySet

	// ChannelHidden, when non-nil, reports whether the operator has hidden a
	// channel. A hidden channel's state (raw + discovery) is skipped so
	// it disappears from the MQTT plane like it does from the other operation
	// surfaces. Keyed on (central, channel address) because the bridge is
	// daemon-global. Nil disables the gate.
	ChannelHidden func(central, channelAddress string) bool

	// Collector, when non-nil, receives per-publish counter increments
	// for messages_sent, discovery_sent and publish_errors.
	// Nil disables instrumentation (no-op).
	Collector *metrics.MqttCollector

	// Logger receives the diagnostics of the bridge's own discovery
	// runtime — the orphan sweep, the birth replay and the snapshot
	// teardown. Nil means [slog.Default].
	//
	// It exists because that runtime is constructed with the bridge, long
	// before the composition root gets to hand a logger to
	// [NewBirthSync]. Without it the one layer whose failures are
	// invisible from anywhere else logs to a default handler the operator
	// may not have configured.
	Logger *slog.Logger

	// StartedAt is the process start, `info.started`. Zero means when the
	// shared publisher package was initialised.
	StartedAt time.Time

	// Maintenance configures spec §7's maintenance topics. See
	// [MaintenanceConfig].
	Maintenance MaintenanceConfig
}

// DiscoveryBuilder describes the HA payload for one device channel's
// data point. Bridges that don't speak HA Discovery may leave it nil.
//
// The returned `nodeID` and `objectID` are concatenated into the HA
// Discovery topic as `homeassistant/<component>/<nodeID>/<objectID>/config`.
// Builders should use `nodeID` to group entities of one physical
// device (matching HA's device-card grouping convention) and
// `objectID` to disambiguate entities within that device.
type DiscoveryBuilder interface {
	Build(event Event) (component, nodeID, objectID string, payload []byte, ok bool)
}

// Event is the input the bridge translates into wire publishes.
type Event struct {
	// Source, when non-nil, lets the discovery aggregator read the
	// channel's semantic state straight from the model instead of
	// driving every HA-discovery field through a per-parameter wire
	// topic + Jinja template. ADR 0007.
	Source pload.Source

	Central        string
	Interface      string
	DeviceAddress  string
	DeviceName     string
	Model          string
	ChannelNo      int
	ChannelAddress string
	// ChannelType is the CCU channel-type marker
	// (CLIMATECONTROL_RT_TRANSCEIVER, BLIND_VIRTUAL_RECEIVER, …).
	// Drives the channel-aware Custom-DP-Aggregation in the default
	// Discovery builder — when a known custom-domain channel-type is
	// recognised, one HA entity is emitted per channel instead of one
	// per parameter. Empty string falls back to the per-parameter
	// heuristic.
	ChannelType string
	Parameter   string
	// Category is the model-derived [hmenum.DataPointCategory] of the
	// originating data point. The discovery builder uses it to derive
	// the HA component (binary_sensor / sensor / number / switch /
	// climate / cover / lock / light / valve / siren / event / button
	// / select / text / update). Per ADR 0011, every Source must
	// populate this field — the bridge no longer falls back to
	// parameter-name heuristics. An empty (zero-value) Category means
	// "no model classification available"; the discovery builder will
	// return ok=false and skip HA Discovery emission for the event.
	Category hmenum.DataPointCategory
	Value    any

	// Writable carries the descriptor's effective writable flag (bit 1 of
	// OPERATIONS) so the per-parameter Discovery classifier can distinguish
	// read-only STATE (`binary_sensor`) from writable STATE (`switch`) without
	// re-reading the channel descriptor. Defaults to false; the EventBridge sets
	// it from the DP it just observed.
	Writable bool

	// Usage carries the model's [hmenum.DataPointUsage] verdict for the
	// originating data point — the same value the REST plane surfaces as
	// `DataPointSummary.usage`. The per-parameter discovery path consults
	// it to suppress entities the reference stack never creates:
	// `no_create` / `ignored` DPs and the `ce_primary` / `ce_secondary`
	// constituents that are absorbed by the channel's custom-DP
	// aggregate. The zero value (empty string) means "no verdict
	// available" and passes the gate (synthetic events, calculated DPs).
	Usage hmenum.DataPointUsage

	// Device, when non-nil, is consulted by the
	// [DefaultDiscoveryBuilder] for its info partition. Any
	// struct that carries `payload:"info"` tags works — the
	// internal/payload package does the partitioning.
	Device any
	// Channel exposes the originating Channel for HA-Discovery
	// aggregation. The aggregator queries it for the parameter set
	// to decide whether to emit auxiliary topics (LEVEL_2 for tilt,
	// HUMIDITY for thermostat) — without it the aggregator falls
	// back to its assumed-present heuristics.
	Channel ChannelInspector

	// SelectionLabels carries localised entries for the discovery-body
	// lists a custom data point declares via
	// payload.LocalisableSelections, keyed by body field. Empty when
	// nothing needed translating or no labeler is wired.
	//
	// It is filled where the labeler lives — the south-bound event
	// bridge — because the discovery builder has the channel but not the
	// catalogues.
	SelectionLabels map[string][]string

	// Calculated marks the event as carrying a calculated/derived data
	// point (DEW_POINT, ENTHALPY, OPERATING_VOLTAGE_LEVEL, …) rather
	// than a wire VALUES parameter. The discovery builder uses this to
	// route `state_topic` to `calculated/<name>` instead of
	// the wire parameter's item; without it HA reads an empty topic and renders
	// the entity as `unavailable` even though the calculator is
	// actively publishing on the calculated bucket. Mirrors the
	// `BucketCalculated` routing in [EventBridge.publishSlotState].
	Calculated bool

	// Descriptor is the canonical typed source of truth for every
	// descriptor-derived field the discovery builder and the per-DP
	// /config topic consume. Nil means "no descriptor available" —
	// the discovery builder then skips the descriptor-dependent
	// fields (min/max/options/unit_of_measurement/paramset/label)
	// gracefully.
	//
	// Holds one of the typed structs from `internal/payload`
	// (GenericConfig for per-parameter wire DPs, ClimateConfig /
	// LockConfig / … for the custom-DP aggregates). Consumers
	// type-switch on the concrete value.
	Descriptor pload.ConfigPayload
}

// genericDesc returns the descriptor as a [pload.GenericConfig]
// when the event carries a wire-DP descriptor; nil otherwise. Used
// by helpers that only need the generic fields.
func (e Event) genericDesc() *pload.GenericConfig {
	if e.Descriptor == nil {
		return nil
	}
	if d, ok := e.Descriptor.(*pload.GenericConfig); ok {
		return d
	}
	return nil
}

// descMin returns the descriptor minimum bound, or nil when the
// event carries no GenericConfig descriptor.
func (e Event) descMin() *float64 {
	if d := e.genericDesc(); d != nil {
		return d.Min
	}
	return nil
}

// descMax mirrors descMin for the upper bound.
func (e Event) descMax() *float64 {
	if d := e.genericDesc(); d != nil {
		return d.Max
	}
	return nil
}

// descDefault returns the descriptor default value. GenericConfig.Default
// is typed `any` so any numeric value the source supplied is preserved.
func (e Event) descDefault() any {
	if d := e.genericDesc(); d != nil {
		return d.Default
	}
	return nil
}

// descValueList returns the descriptor enum options list.
func (e Event) descValueList() []string {
	if d := e.genericDesc(); d != nil {
		return d.ValueList
	}
	return nil
}

// descValueLabels returns the localised VALUE_LIST labels, index-aligned
// with [Event.descValueList]. Empty when the event carries no labeler-
// resolved labels; the discovery builder then falls back to raw tokens.
func (e Event) descValueLabels() []string {
	if d := e.genericDesc(); d != nil {
		return d.ValueLabels
	}
	return nil
}

// descUnit returns the descriptor unit string.
func (e Event) descUnit() string {
	if d := e.genericDesc(); d != nil {
		return d.Unit
	}
	return ""
}

// canonicalUnit returns the descriptor unit in the spelling the attribute
// rules are keyed by and Home Assistant accepts: the CCU reports a percentage
// as "100%" and quotes some units ([generic.CleanupUnit]).
func (e Event) canonicalUnit() string {
	return generic.CleanupUnit(hmenum.Parameter(e.Parameter), e.descUnit())
}

// descType returns the descriptor wire type.
func (e Event) descType() hmenum.ParameterType {
	if d := e.genericDesc(); d != nil {
		return d.Type
	}
	return ""
}

// descParamset returns the descriptor paramset key.
func (e Event) descParamset() hmenum.ParamsetKey {
	if d := e.genericDesc(); d != nil {
		return d.Paramset
	}
	return ""
}

// visibilityParamset returns the paramset key the visibility gates must
// query. Events without a generic descriptor (custom-DP aggregates,
// press-event synthetics) classify as VALUES — the pre-descriptor
// behaviour — so only descriptor-carrying MASTER events hit the
// default-deny MASTER whitelist.
func (e Event) visibilityParamset() hmenum.ParamsetKey {
	if ps := e.descParamset(); ps != "" {
		return ps
	}
	return hmenum.ParamsetKeyValues
}

// descLabel returns the localised parameter label.
func (e Event) descLabel() string {
	if d := e.genericDesc(); d != nil {
		return d.Label
	}
	return ""
}

// descLabelOmitted reports whether the parameter is marked as
// "primary" in the embedded translation_custom catalogue
// (translation key present, value is the empty string). HA discovery
// emits `name: null` in the payload so the entity id collapses to
// the device name alone — the same effect HA-native integrations
// achieve through `_attr_translation_key` plus an HA-translation
// entry `"name": ""`.
func (e Event) descLabelOmitted() bool {
	if d := e.genericDesc(); d != nil {
		return d.LabelOmitted
	}
	return false
}

// ChannelInspector is the narrow read-side contract on a channel
// the MQTT aggregator needs. Implemented by `internal/model/device`.
// Defining it here keeps the bridge package free of a domain import.
type ChannelInspector interface {
	HasParameter(name string) bool
}

// ChannelNamer is the optional extension on ChannelInspector that exposes the
// CCU-operator-assigned channel name. Used by the HA-Discovery name builder
// for press-event entities so the device card surfaces "Taster Wohnzimmer
// oben links" instead of a bare `ch1`. Falls back silently to the channel
// number when not satisfied (test fakes, channels without a CCU name).
type ChannelNamer interface {
	ChannelName() string
}

// SubDeviceInspector is the optional ChannelInspector extension that lets
// the HA-Discovery builder construct a sub-device `device` block. Channels
// that satisfy it (production: `*device.Channel`) expose enough state to
// compute the sub-device identifier + name. The full sub-device pipeline
// additionally requires the parent device (the `Event.Device` field) to
// satisfy [deviceWithSubDevices] so its `HasSubDevices()` toggle can be
// honoured.
type SubDeviceInspector interface {
	GroupNumber() int
	IsInMultiGroup() bool
	SubDeviceName() string
}

// subDeviceLabeller is the optional [SubDeviceInspector] extension that
// names a sub-device without the parent device's name in it. Production
// channels (`*device.Channel`) satisfy it; a channel that does not keeps its
// [SubDeviceInspector.SubDeviceName].
type subDeviceLabeller interface {
	SubDeviceLabel() (name, number string)
}

// CustomDPNamingInspector is an optional extension on ChannelInspector
// that exposes the custom-DP primary/secondary classification. It is
// what tells [displayChannelName] that a channel carries a custom data
// point at all, and therefore that the model owns its entity name; a
// channel that satisfies the interface but is neither primary nor
// secondary falls through to the legacy channel-number path, as does an
// inspector that omits the interface entirely (test fakes, narrow
// shims).
//
// `*device.Channel` implements it natively, alongside
// [CustomDPDisplayNamer], which is where the name itself comes from.
type CustomDPNamingInspector interface {
	IsCustomDPPrimaryChannel() bool
	IsCustomDPSecondaryChannel() bool
	HasSinglePrimaryCustomDP() bool
}

// CustomDPDisplayNamer is the channel's own entity name for its custom
// data point, as the model composes it
// (device.Channel.CustomDPDisplayName). HA prepends `device.name` when
// it computes `friendly_name`, so the value never repeats it.
//
// The discovery builder asks instead of deriving because the model is
// the naming authority, and the copy that used to live here had already
// drifted: it emitted the `ch<N>` marker for every channel of a
// multi-primary device, including one the operator had named on the CCU
// — where REST, the SPA and the model itself show that name. The two
// other name builders in the discovery package (press events, impulse
// and device-error entities) already preferred the operator's label,
// which is what made this one the outlier rather than the convention.
//
// What the model produces, so the shapes stay findable from here:
// nothing for the device's only primary custom-DP, `ch<N>` for one of
// several primaries on an unnamed channel, `vch<N>` for a secondary
// mirror channel, and the operator's own channel name when there is
// one. The rules and their reference citations live on
// device.BuildCustomDataPointName.
// loom:reachable:reason="satisfied by *device.Channel and reached only through a type assertion in displayChannelName; RTA cannot follow an interface reached by assertion"
type CustomDPDisplayNamer interface {
	CustomDPDisplayName() string
}

// IgnoreMultipleChannelsForNameInspector reads the channel's flag that its
// custom data point is named as if it were the device's only primary. Nothing
// in this package asks for it: the model applies the flag when it composes
// the name (device.BuildCustomDataPointName), and [displayChannelName] takes
// that name. The lock profile sets the flag, so the locks of a device with
// several carry no `ch<N>` marker.
type IgnoreMultipleChannelsForNameInspector interface {
	IgnoreMultipleChannelsForName() bool
}

// ParameterLabeler resolves a (channelType, parameter) pair to its
// localised human-readable label (e.g. `RSSI_DEVICE` →
// `"Signalstärke Gerät"`). Empty return from [ParameterLabel] means
// "no translation available — fall back to a title-cased parameter
// name".
//
// [ParameterLabelOk] is the (label, found) variant. The second
// return value lets callers distinguish a missing entry from an
// explicit-empty translation. An explicit-empty entry signals that
// the parameter is "primary"; HA discovery emits `name: null` in
// the payload so HA renders friendly_name + entity_id from the
// device name alone.
//
// Implementations wrap the OCCU translation archive
// (`*ccudata.Translations`). A nil [ParameterLabeler] is treated as
// "no labels" by callers.
type ParameterLabeler interface {
	ParameterLabel(channelType, parameter string) string
	ParameterLabelOk(channelType, parameter string) (string, bool)
}

// ValueListLabeler is the optional extension a [ParameterLabeler] carries
// when it can also localise the entries of an ENUM parameter's
// VALUE_LIST. The returned slice is index-aligned with the input, and
// every entry is non-empty for a non-empty input token.
//
// It exists because Home Assistant shows an MQTT entity's options
// verbatim: unlike an HA-native integration, a discovered entity has no
// translation file behind it, so a raw "auto_mode" stays "auto_mode" on
// screen forever. The labels are the same ones the REST and UI surfaces
// resolve, so a value reads identically wherever an operator meets it.
//
// loom:reachable:reason="the event bridge asserts its labeler against this interface (b.labels.(mqtt.ValueListLabeler)) before stamping localised enum options, and the labeler the daemon wires in satisfies it; a type reached only through an interface assertion, which the analyzer's callgraph does not resolve"
type ValueListLabeler interface {
	ValueListLabels(channelType, parameter string, values []string) []string
}

// Bridge orchestrates the raw + HA Discovery planes atop a shared
// [Publisher].
type Bridge struct {
	cfg    BridgeConfig
	topics *TopicBuilder
	client Publisher
	// subscriber is the subscribe-capable client this bridge's long-lived
	// subscriptions ride on — the Home Assistant birth watch, via
	// [lateSubscriber]. In production the publish path (`client`) is
	// wrapped in a publish-only circuit breaker, so the raw client must
	// be wired separately via [Bridge.WithSubscriber].
	subscriber Subscriber
	// sweepSub is the subscribe-capable client the retained-store SWEEPS
	// ride on, and it is deliberately a different connection from
	// `subscriber` — see [SweepSubscriber] for the measurement. Falls back
	// to `subscriber` when unwired (tests, and the no-broker NoopClient
	// wiring, where nothing fans out).
	sweepSub Subscriber
	// logger is [BridgeConfig.Logger], defaulted.
	logger *slog.Logger
	mu     sync.Mutex
	// pub is the shared discovery publish runtime (ADR 0070). It owns what
	// this bridge used to keep in two maps of its own: the hash-dedup gate
	// over the last payload published per retained config topic, the claim
	// taken BEFORE a publish reaches the broker so a concurrent orphan sweep
	// cannot retract an entity that is being written right now, the
	// retract-then-publish ordering Home Assistant enforces between the two
	// discovery forms, the birth replay and the sweep itself.
	//
	// Everything that is this daemon's rather than the family's stays on
	// this side: the per-central counters, the per-component validity count,
	// the bundle batching and the ownership predicate the sweep is scoped
	// by. See [newDiscoveryRuntime].
	pub *hapublisher.Runtime
	// state is the shared state publisher the daemon-level and hub planes
	// publish through: one byte dedup gate, one retained-topic index and one
	// renderer, in place of thirty hand-rolled client calls. The
	// per-datapoint plane deliberately does not use it — see
	// [newStatePublisher] for why a byte gate is inert there.
	state *hapublisher.StatePublisher
	// avail is the state publisher the device, CCU, program-role, alarm and
	// Security & Safety `online` items flip through. Under mqtt-smarthome
	// 2.0 a reachability flag is a boolean status item like any other, so
	// this is a [hapublisher.StatePublisher] rather than the shared
	// availability publisher, whose online/offline marker the convention
	// has no place for. Its gate compares `val`, which is the transition
	// gate, and its index is the topic listing and the ownership set:
	// without an index, device availability topics are reachable only by
	// reconstructing their names. It publishes at QoS 1; see
	// [newAvailabilityPublisher].
	avail *hapublisher.StatePublisher
	// instance publishes `<base>/info` and serves the maintenance topics
	// (spec §6, §7). See [newInstance].
	instance *hapublisher.Instance
	// clock tracks `lc` for the status objects this bridge renders itself.
	// See [statusClock].
	clock statusClock
	// hubStatus debounces the per-CCU reachability gate published at
	// `<base>/status/<central>/online`. It holds only the levels the broker
	// took, never the reachability itself — see [hubStatusGate].
	hubStatus *hubStatusGate
	// gates is every dedup gate on this bridge, as one list, so
	// [Bridge.ResetRuntimeGates] resets all of them by construction rather
	// than by a hand-maintained sequence of nil checks. A gate that is
	// built here and not appended here is caught by
	// TestEveryBridgeDedupGateIsRegisteredForReset, which reflects over
	// this struct — the reason the list exists at all is that the fifth
	// gate was added without any of the four reconnect hooks learning
	// about it.
	gates []runtimeGate
	// planesDeclared marks the planes that have completed a discovery
	// pass, so the orphan sweep can tell an orphan from an entity that
	// simply has not been published yet.
	planesDeclared map[string]bool
	// configCache diff-gates ADR 0011 `/config` companion publishes.
	// Config payloads are static descriptor projections (min/max/
	// value_list/unit for generic DPs; modes/preset_modes/min_temp/…
	// for custom-DPs) so they don't change between most events.
	// Without diff-gating every value event would re-publish identical
	// bytes — the broker would normally dedup retained-message
	// rebroadcasts to clients, but a bridge-side gate keeps the
	// outbound traffic genuinely small.
	configCache map[string][]byte
	// configGate is the reconnect gate over configCache. It is a field of
	// its own, rather than a line inside [Bridge.ResetRuntimeGates], so that
	// the reflective audit in TestEveryBridgeDedupGateIsRegisteredForReset
	// can see it: that audit walks Bridge's fields for gate-shaped types,
	// and a bare map is not gate-shaped however it is used. configCache was
	// the field that proved it — a dedup gate one line above rawTopics that
	// the reconnect path did not reach, and that no structural guard could
	// name.
	configGate *configCacheGate
	// rawTopics tracks every retained per-data-point raw-plane state
	// topic this bridge has published (canonical PerDPState + custom-DP
	// slot state; the legacy-alias mirror that used to be the third
	// producer is gone). Device removal walks this
	// set the same way [Bridge.RetractDiscoveryForDevice] walks
	// declared — an address-scoped needle match — so a removed
	// device's retained state does not linger on the broker for
	// non-HA consumers that never see the HA-Discovery retraction.
	rawTopics map[string][]byte
	// bundles accumulates each node's components when
	// [BridgeConfig.HADiscoveryBundles] is on, and is nil otherwise. The nil
	// is the switch: every bundle path checks it rather than re-reading the
	// config, so there is one place the mode is decided.
	bundles *discoveryBundleStore
	// bundleBatch suspends the per-call bundle publish, and bundleDirty
	// names the nodes that changed while it was suspended, mapped to the
	// central to label their counters with. Guarded by mu, like every other
	// publish-path claim.
	bundleBatch bool
	bundleDirty map[string]string
	// bundleCentral maps a node id to the central its document was last
	// published for. The publisher runtime reports a containment by node
	// id alone, so this is how [Bridge.logContained] names the central.
	// Guarded by mu.
	bundleCentral map[string]string
	// bundleDevice maps a node id to the device identifiers of the document
	// last published for it, so [Bridge.publishDeviceBundle] can tell a
	// document that moved to another device. Guarded by mu.
	bundleDevice map[string][]string
	// legacyRetracted names the legacy discovery configs
	// [Bridge.retractLegacyObject] has already cleared on this bridge.
	// Guarded by mu.
	legacyRetracted map[string]bool
	// hubPlacement and hubMovedOut track the linked hub entities this
	// bridge placed in device documents; see [Bridge.placeHubItem]. Keyed
	// by component, hub node and hub object id. Guarded by mu.
	hubPlacement map[string]hubPlace
	hubMovedOut  map[string]bool

	// holds names the discovery configs whose retraction is deferred until
	// the central's model is whole again; see discovery_hold.go. It is not a
	// runtime gate: a broker reconnect must not forget a deferred retraction.
	holds discoveryHolds

	// collector is the optional MqttCollector for per-bridge counters.
	// Nil when no collector was wired in BridgeConfig.Collector.
	collector *metrics.MqttCollector
	// sweepSlot admits one retained-snapshot window at a time. The sweeps
	// share one subscribe client, and that client keys its subscriptions
	// by filter, so two overlapping windows on the same filter truncate
	// each other. Created on first use so a zero-value Bridge is safe.
	sweepSlot chan struct{}
	sweepOnce sync.Once
}

// acquireSweepSlot blocks until this bridge's retained-snapshot slot is
// free, reporting false when ctx is cancelled first.
func (b *Bridge) acquireSweepSlot(ctx context.Context) bool {
	b.sweepOnce.Do(func() { b.sweepSlot = make(chan struct{}, 1) })
	select {
	case b.sweepSlot <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// releaseSweepSlot hands the slot back to the next waiting sweep.
func (b *Bridge) releaseSweepSlot() {
	select {
	case <-b.sweepSlot:
	default:
	}
}

// NewBridge constructs the bridge.
func NewBridge(cfg BridgeConfig, client Publisher) *Bridge {
	if cfg.QoS == (QoSProfile{}) {
		cfg.QoS = DefaultQoS
	}
	topics := NewTopicBuilder(cfg.Base)
	// Adopt the builder's normalised base as the bridge's own. cfg.Base is
	// the operator's raw `north.mqtt.topic_base`, while every publisher goes
	// through the builder, which trims the slashes and fills in the default.
	// The few call sites that assemble a prefix from cfg.Base directly, the
	// retained-orphan sweeps in particular, would otherwise look for topics
	// on a prefix nothing writes the moment a trailing slash is configured.
	cfg.Base = topics.Base
	// Auto-wire the default HA Discovery builder when discovery is
	// enabled but no builder was injected. Without this the
	// `cfg.HADiscoveryEnabled && cfg.DiscoveryBuilder != nil` gate in
	// PublishState always evaluates false — discovery configs are
	// never published even though the operator turned discovery on.
	if cfg.HADiscoveryEnabled && cfg.DiscoveryBuilder == nil {
		cfg.DiscoveryBuilder = NewDefaultDiscoveryBuilder(topics, cfg.CentralName).
			WithSubDevices(cfg.SubDevicesEnabled).
			WithLocale(cfg.Locale)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	b := &Bridge{
		cfg:         cfg,
		topics:      topics,
		client:      client,
		logger:      logger,
		configCache: make(map[string][]byte),
		rawTopics:   make(map[string][]byte),
		collector:   cfg.Collector,
		bundles:     newBundleStoreIf(cfg.HADiscoveryEnabled && cfg.HADiscoveryBundles),
	}
	// Built last, and from the bridge itself: the runtime's transport reads
	// `client` now and resolves the subscribe half per call, because
	// production wires that one only afterwards through
	// [Bridge.WithSubscriber].
	b.pub = newDiscoveryRuntime(b, logger)
	b.state = newStatePublisher(b, logger)
	b.avail = newAvailabilityPublisher(b, logger)
	b.instance = newInstance(b, logger)
	b.hubStatus = newHubStatusGate(hubStatusDwell)
	b.configGate = &configCacheGate{b: b}
	b.gates = []runtimeGate{b.pub, b.state, b.avail, b.hubStatus, b.configGate}
	return b
}

// WithSubscriber wires the subscribe-capable client this bridge's long-lived
// subscriptions need — the Home Assistant birth watch. Production must call
// this with the raw broker client: the Publisher handed to [NewBridge] is a
// publish-only circuit-breaker decorator there, so without this seam the
// birth watch cannot be installed at all. Returns the receiver for call-site
// chaining.
func (b *Bridge) WithSubscriber(s Subscriber) *Bridge {
	b.subscriber = s
	return b
}

// WithSweepSubscriber wires the separate connection the retained-store sweeps
// ride on. Unwired, the sweeps fall back to [Bridge.WithSubscriber]'s client,
// which is right for a test double and wrong against a real broker: every
// sweep filter is a broad wildcard that overlaps the command plane's filters,
// and two overlapping filters on one client run every inbound command handler
// twice for the length of the window. See [SweepSubscriber]. Returns the
// receiver for call-site chaining.
func (b *Bridge) WithSweepSubscriber(s Subscriber) *Bridge {
	b.sweepSub = s
	return b
}

// SweepSubscriber reports the subscribe-capable client this bridge's
// retained-store sweeps would actually ride on, resolved exactly as a sweep
// resolves it: the [Bridge.WithSweepSubscriber] connection when one is wired,
// and the long-lived subscribe client when none is.
//
// It is exported because the invariant it answers is the composition root's
// to hold and the composition root's alone: the object wired here must not be
// the command plane's client. Nothing inside the bridge can check that — both
// are just Subscribers from here — and nothing outside could see the answer.
// The cost of that blind spot is measured: two overlapping wildcard filters on
// one connection make a broker deliver one copy of every inbound command per
// matching subscription, so every command handler runs twice for the length
// of every sweep window. A doubled `PRESS_SHORT`, a doubled program trigger,
// a doubled alarm arm, with nothing in any log.
func (b *Bridge) SweepSubscriber() Subscriber {
	if b == nil {
		return nil
	}
	s, _ := b.cleanupSubscriber()
	return s
}

// SetHubInfo updates the central-level metadata stored on the
// builder. Subsequent discovery payloads (per-device + hub
// entities) carry the populated `sw_version`, `serial_number` and
// `configuration_url` fields. Pass an empty [HubInfo] to clear.
//
// It sets the default HubInfo applied when no per-central entry exists.
// The daemon does not call it; it registers every central through
// [Bridge.SetHubInfoFor].
//
// No-op when the bridge runs without a [DefaultDiscoveryBuilder]
// (e.g. tests that inject a custom builder).
func (b *Bridge) SetHubInfo(info HubInfo) {
	if b == nil || b.cfg.DiscoveryBuilder == nil {
		return
	}
	if dd, ok := b.cfg.DiscoveryBuilder.(*DefaultDiscoveryBuilder); ok {
		dd.WithHubInfo(info)
	}
}

// SetHubInfoFor registers per-central CCU metadata so a multi-CCU
// daemon emits the right device-block (Name / Model / sw_version /
// serial / configuration_url) for each CCU's hub + per-device
// discovery payloads. central must match the value the daemon
// passes into discovery-builder calls (i.e. Unit.Name()).
func (b *Bridge) SetHubInfoFor(centralName string, info HubInfo) {
	if b == nil || b.cfg.DiscoveryBuilder == nil {
		return
	}
	if dd, ok := b.cfg.DiscoveryBuilder.(*DefaultDiscoveryBuilder); ok {
		dd.SetHubInfoFor(centralName, info)
	}
}

// DefaultBuilder returns the bridge's [DefaultDiscoveryBuilder] when
// the configured DiscoveryBuilder is the default implementation, nil
// otherwise. Hub-entity publishers MUST use this shared instance (not
// a fresh builder) so the per-central HubInfo registered via
// [Bridge.SetHubInfoFor] — most importantly the CCU serial that feeds
// every hub unique_id — is visible to the hub discovery builders.
func (b *Bridge) DefaultBuilder() *DefaultDiscoveryBuilder {
	if b == nil || b.cfg.DiscoveryBuilder == nil {
		return nil
	}
	if dd, ok := b.cfg.DiscoveryBuilder.(*DefaultDiscoveryBuilder); ok {
		return dd
	}
	return nil
}

// RepublishDiscovery re-emits every declared Discovery config. The daemon
// calls it on every broker connect, because a broker that restarted without
// its store holds none of the retained configs. The replay on Home
// Assistant's birth message is separate; see [BirthSync].
func (b *Bridge) RepublishDiscovery(ctx context.Context) error {
	// Best-effort per topic, inside the runtime: a breaker that is open for
	// one entity must not abort the replay for every entity behind it,
	// which would leave most of the fleet unavailable after a broker
	// restart. The runtime joins every failure so the caller can log the
	// whole picture.
	_, err := b.pub.Republish(ctx)
	if err != nil {
		// The replay walks the bridge-wide declared set, not one central's
		// own, so no single central can be named for this failure — the
		// label is left blank rather than guessed.
		b.incPublishErrors("")
	}
	return err
}

// AnnounceOnline republishes the instance's `<base>/connected` level and the
// retained `<base>/info` document — the counterparts the Last Will and a
// broker restart clear. The broker client must have been configured with the
// matching will (`connected` = 0).
//
// The level is the one [Bridge.SetConnected] last set, starting at 1 (no
// central reachable yet), so a reconnect never claims more than the daemon
// knows. The info document is composed anew on every call.
func (b *Bridge) AnnounceOnline(ctx context.Context) error {
	// Through the runtime rather than by hand, so the level, its retain flag
	// and the topic cannot drift from the Last Will the composition root
	// configures — [hapublisher.Runtime.Will] returns that will from the same
	// [hapublisher.Config.StatusTopic] this publishes to.
	// Before anything else on a (re)connect: a broker that came back without
	// its retained store holds none of the bytes the dedup gates remember, so
	// they must stop suppressing. See [Bridge.ResetRuntimeGates].
	b.ResetRuntimeGates()
	if err := b.pub.AnnounceOnline(ctx); err != nil {
		return err
	}
	if err := b.instance.AnnounceInfo(ctx); err != nil {
		// Best-effort, like the health document it replaces: the level is
		// what availability reads, and it went out.
		b.logger.Debug("mqtt.info.publish", slog.String("err", err.Error()))
	}
	return nil
}

// SetConnected moves `<base>/connected` between 1 (connected to the broker,
// no central reachable) and 2 (at least one central reachable), and reports
// whether that was a transition. Under `availability_mode: all` every entity
// lists `connected ≥ 2`, so this is the daemon-wide half of availability; a
// central's own `online` item is the per-CCU half.
func (b *Bridge) SetConnected(ctx context.Context, level int) (bool, error) {
	return b.pub.SetConnected(ctx, level)
}

// AnnounceOffline publishes `<base>/connected` = 0 — the counterpart of
// [Bridge.AnnounceOnline] and the same payload the broker publishes as the
// connection's Last Will.
//
// It exists because a graceful stop sends a clean DISCONNECT, and an MQTT
// broker discards the will of a client that disconnects cleanly. Without this
// call a `systemctl stop`, an add-on stop or a `docker stop` leaves the topic
// retained at its running level while nothing is running, so every entity
// whose discovery payload lists it as an availability source — which is all
// of them — stays available in Home Assistant, showing its last value
// forever. A SIGKILL, by contrast, has always been reported correctly by the
// will.
//
// The per-device `online` items are deliberately left untouched. They
// answer "is this device reachable", a property of the CCU-to-device link
// that the daemon can no longer observe once it is gone, and every discovery
// payload declares `availability_mode: all` with `connected` alongside them
// precisely so the whole retained state can be read as "last known, valid
// while the instance runs". A kill cannot rewrite those items either, so
// rewriting them on a clean stop would only make the two shutdown paths
// disagree while destroying the last-known state a restart starts from.
//
// The info document on `<base>/info` is left at its last value for the same
// reason: it describes the run that just ended.
//
// The per-CCU reachability gates go first, before the instance level — see
// [Bridge.announceHubStatusOffline] for the ordering and why the gate needs
// no will of its own.
func (b *Bridge) AnnounceOffline(ctx context.Context) error {
	b.announceHubStatusOffline(ctx)
	return b.pub.AnnounceOffline(ctx)
}

// PublishState emits the HA Discovery config for a device data point's
// current value (idempotent per topic).
//
// It publishes no state of its own. The per-parameter state publish is
// [Bridge.PublishSlotState], which owns the canonical
// `<addr>/<ch>/<bucket>/<param>` shape and the [pload.PerDPState]
// envelope; the custom-DP slot publish is
// [EventBridge.publishCustomDPState].
func (b *Bridge) PublishState(ctx context.Context, ev Event) error {
	return b.announce(ctx, ev.Central, b.describeDataPointDiscovery(ev), true)
}

// PublishDiscoveryOnly publishes ONLY the HA-Discovery payload for the given
// event — no state and no slot-state side effect. HA shows the
// entity as `unavailable` until a wire event populates the slot-state topic,
// but the entity *exists* in HA's registry — the operator sees it on the
// device card from boot, not "after the first observed value".
//
// Visibility-gated identical to [Bridge.PublishState]. Returns nil silently
// when discovery is disabled or the builder declines the event.
func (b *Bridge) PublishDiscoveryOnly(ctx context.Context, ev Event) error {
	return b.announce(ctx, ev.Central, b.describeDataPointDiscovery(ev), true)
}

// --- ADR 0011 publish helpers (per-DP topology) -----------------------

// PublishCustomDPState publishes the curated derived-state JSON for
// a custom-DP at its `<base>/status/…/<ch>/custom/<kind>` item. Unlike
// per-DP wire publishes, the value is a document (the
// custom-DP's own [pload.StatePayload]) — derived fields like
// `hvac_mode`, `preset_mode`, `action`, `lock_state`, … that have no
// single wire-DP analogue.
//
// The aggregate carries derived fields only (ADR 0011); a wire value stays
// on its own parameter's status item.
func (b *Bridge) PublishCustomDPState(ctx context.Context, centralName, iface string, slot pload.TopicSlot, state pload.StatePayload) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	if state == nil {
		state = map[string]any{}
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	topic := b.topics.SlotState(centralName, iface, slot)
	// The aggregate is a document without a primary value, so it is the
	// status object's `val` whole (ADR 0083) — the light's included.
	body, err := b.renderStatus(topic, state, nil, time.Time{})
	if err != nil {
		return err
	}
	// The light's Home Assistant-native twin is the same document, bare:
	// one builder (the source's state), two renderings of it.
	haTopic := b.topics.SlotHAState(centralName, iface, slot)
	var haBody []byte
	if haTopic != "" {
		if haBody, err = json.Marshal(state); err != nil {
			return err
		}
	}
	if err := b.client.Publish(ctx, topic, body, b.cfg.QoS.State, true); err != nil {
		return err
	}
	b.rememberRawTopic(topic)
	if haTopic == "" {
		return nil
	}
	if err := b.client.Publish(ctx, haTopic, haBody, b.cfg.QoS.State, true); err != nil {
		return err
	}
	b.rememberRawTopic(haTopic)
	return nil
}

// haJSONLightKind is the custom-DP kind of every light, the one slot with a
// Home Assistant-native twin under `<base>/ha/…` ([naming.FunctionHA]).
//
// The light entity is declared in Home Assistant's JSON schema
// (`schema: "json"`), whose platform parses the state topic's JSON document
// natively — `state`, `brightness`, `color`, `color_temp_kelvin`, `effect`,
// `color_mode` at the top level — and accepts no value template that could
// reach into a status object's `val` (homeassistant/components/mqtt/light/
// schema_json.py, `_state_received`). The `status` item stays a status
// object like every other one, and the entity reads the twin. Both topics
// are retained, evicted together with the device, and republished together
// on reconnect, because one publish writes both.
const haJSONLightKind = "light"

// configCacheGate is the reconnect gate over [Bridge.configCache], the byte
// dedup cache in front of the ADR 0011 `/config` companions.
//
// It is a named type with a [runtimeGate] method rather than a clause inside
// [Bridge.ResetRuntimeGates] because that method walks a registered list
// rather than naming its gates one by one, and a gate that cannot be
// registered is a gate the reconnect path silently keeps missing.
// configCache was exactly that: a dedup gate one field above `rawTopics`
// that survived every reset, so after a broker restart without a persistent
// retained store the `/config` companions of every data point stayed empty
// for the life of the process — the bridge answering "already published" for
// bytes the broker no longer holds.
type configCacheGate struct{ b *Bridge }

// Reset opens the gate without forgetting which topics it carries.
//
// The distinction is load-bearing, and it is why this is not a `clear`.
// configCache does double duty: the payload is the dedup memory, but the KEY
// is the index that tells [Bridge.RunRawOrphanCleanupOnce] which `/config`
// topics this process owns and [Bridge.RetractRawStateForDevice] which ones
// a removed device has to take with it. Dropping the keys on every reconnect
// would make the next orphan sweep evict every `/config` companion the
// bridge had just republished, and leave a removed device's companions
// behind for good. Dropping only the payload is what a reset means here: the
// topic is still ours, the broker's copy of the bytes is no longer assumed.
func (g *configCacheGate) Reset() {
	if g == nil || g.b == nil {
		return
	}
	g.b.mu.Lock()
	defer g.b.mu.Unlock()
	for topic := range g.b.configCache {
		g.b.configCache[topic] = nil
	}
}

// PublishSlotConfig publishes a [pload.Source.ConfigPayload] map at the
// slot's per-DP config topic — the static-capability companion to
// [PublishSlotState] / [PublishCustomDPState]. Carries fields like modes /
// preset_modes / min_temp / max_temp / temp_step (Climate), supports_tilt /
// inverted_control (Cover), available_tones (Siren), or min / max /
// value_list / unit / multiplier (Generic-DP).
//
// Retained — readers see the latest descriptor on subscribe. Diff-gated
// against the bridge's configCache: the EventBridge calls this on every value
// event so DiscoveryDynamic capabilities (Climate's mode-aware preset_modes)
// are reflected, but identical bytes do not generate any broker traffic.
func (b *Bridge) PublishSlotConfig(ctx context.Context, centralName, iface string, slot pload.TopicSlot, config pload.ConfigPayload) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	if config == nil {
		return nil
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	body, err := json.Marshal(config)
	if err != nil {
		return err
	}
	// Empty JSON object — nothing useful to publish.
	if len(body) == 2 && body[0] == '{' && body[1] == '}' {
		return nil
	}
	topic := b.topics.SlotConfig(centralName, iface, slot)
	b.mu.Lock()
	previous, declared := b.configCache[topic]
	b.mu.Unlock()
	// A declared topic with no remembered payload is one [configCacheGate.Reset]
	// re-opened: the key still names a topic this process owns, and `previous`
	// is nil precisely so this comparison cannot suppress the write. `body` is
	// never empty here — the empty-object case returned above.
	if declared && bytes.Equal(previous, body) {
		return nil
	}
	if err := b.client.Publish(ctx, topic, body, b.cfg.QoS.State, true); err != nil {
		return err
	}
	// Cache only what the broker accepted — see [Bridge.publishDiscovery]
	// for why an attempted-but-failed publish must not suppress the retry.
	b.mu.Lock()
	b.configCache[topic] = body
	b.mu.Unlock()
	return nil
}

// PublishSlotState publishes a [pload.PerDPState] as the status object of the
// slot's per-DP status item: the value in `val`, the observation in `ts`, the
// last change in `lc`, and `available` and `additional_information` under
// `hm`.
//
// Returns nil silently when the raw plane is disabled.
func (b *Bridge) PublishSlotState(ctx context.Context, centralName, iface string, slot pload.TopicSlot, state pload.PerDPState) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	topic := b.topics.SlotState(centralName, iface, slot)
	body, err := b.renderStatus(topic, state.Value, perDPExtension{
		Available:             state.Available,
		AdditionalInformation: state.AdditionalInformation,
	}, state.ObservedAt)
	if err != nil {
		return err
	}
	if err := b.client.Publish(ctx, topic, body, b.cfg.QoS.State, true); err != nil {
		b.incPublishErrors(centralName)
		return err
	}
	b.rememberRawTopic(topic)
	b.incMessagesSent(centralName)
	return nil
}

// PublishDeviceInfo publishes the full device-info document to the
// per-device retained `<addr>/info` topic. The event bridge hands it a
// [pload.DeviceInfo].
func (b *Bridge) PublishDeviceInfo(ctx context.Context, centralName, iface, address string, info pload.InfoPayload) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	topic := b.topics.DeviceInfo(centralName, iface, address)
	body, err := b.renderStatus(topic, info, nil, time.Time{})
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, topic, body, b.cfg.QoS.State, true)
}

// PublishDeviceDiagnostics publishes the per-device diagnostics
// aggregate to `<addr>/diagnostics`. Same shape contract as
// [PublishDeviceInfo] — caller composes the JSON body.
func (b *Bridge) PublishDeviceDiagnostics(ctx context.Context, centralName, iface, address string, diag pload.StatePayload) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	topic := b.topics.DeviceDiagnostics(centralName, iface, address)
	body, err := b.renderStatus(topic, diag, nil, time.Time{})
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, topic, body, b.cfg.QoS.State, true)
}

// DefaultLastSeenInterval is the "last seen" publish interval a bridge
// uses when [BridgeConfig.LastSeenInterval] is not set.
const DefaultLastSeenInterval = 60 * time.Second

// LastSeenInterval is the shortest gap between two publishes of one
// device's "last seen" item: the configured value, or
// [DefaultLastSeenInterval].
func (b *Bridge) LastSeenInterval() time.Duration {
	if b.cfg.LastSeenInterval > 0 {
		return b.cfg.LastSeenInterval
	}
	return DefaultLastSeenInterval
}

// PublishDeviceLastSeen publishes the time the device was last observed
// from the CCU to its retained `<addr>/last_seen` item: `val` is the time
// in RFC 3339 (UTC), `ts` the same instant. Rate limiting is the caller's
// ([BridgeConfig.LastSeenInterval]); this publishes what it is handed.
//
// No-op when the raw plane is disabled or at is zero: a device that was
// never observed has no time to report, and an empty item would read as
// one.
func (b *Bridge) PublishDeviceLastSeen(ctx context.Context, centralName, iface, address string, at time.Time) error {
	if !b.cfg.RawEnabled || at.IsZero() {
		return nil
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	topic := b.topics.DeviceLastSeen(centralName, iface, address)
	body, err := b.renderStatus(topic, at.UTC().Format(time.RFC3339Nano), nil, at)
	if err != nil {
		return err
	}
	if err := b.client.Publish(ctx, topic, body, b.cfg.QoS.State, true); err != nil {
		b.incPublishErrors(centralName)
		return err
	}
	b.rememberRawTopic(topic)
	b.incMessagesSent(centralName)
	return nil
}

// PublishAvailability flips the device's retained `online` status item.
//
// Through the availability publisher, which means the flip is gated on being
// a transition, the item enters an index a sweep can walk, and the
// retraction later leaves at the same QoS. See [newAvailabilityPublisher].
func (b *Bridge) PublishAvailability(ctx context.Context, centralName, iface, address string, online bool) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topic, err := b.deviceAvailabilityTopic(centralName, iface, address)
	if err != nil {
		return err
	}
	_, err = b.publishOnline(ctx, topic, online)
	return err
}

// PublishChannelEventState emits a non-retained aggregate press-event
// JSON payload to the per-channel event topic. Called by the
// EventBridge whenever a PRESS_* parameter fires on a press channel
// (one that exposes at least one PRESS_* parameter). HA reads the
// `event_type` field from the JSON and advances the entity state.
//
// Payload shape: a status object with the event type in `val` —
// `{"val": "<press_short|press_long|…>", "ts": …, "lc": …,
// "hm": {"available": true}}`. On the curated
// doorbell models the press_short fires as HA's standard "ring"
// (matching the announced event_types — HA rejects unannounced types).
//
// The topic is non-retained — HA event entities must receive a fresh
// pulse per keypress, not a stale retained value.
func (b *Bridge) PublishChannelEventState(ctx context.Context, centralName, iface, address string, channel int, model, pressType string) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	buf, err := renderPulse(DoorbellEventType(model, pressType), pulseExtension{Available: true}, time.Time{})
	if err != nil {
		return err
	}
	topic := b.topics.ChannelEvent(b.resolvedCentral(centralName), iface, address, channel)
	// QoS0, non-retained — mirrors HA's event entity contract: each
	// keypress fires a fresh pulse; brokers must not replay a stale press.
	return b.client.Publish(ctx, topic, buf, QoS0, false)
}

// PublishChannelImpulseState emits a non-retained impulse pulse on the
// channel's `impulse` topic. Same envelope as
// [Bridge.PublishChannelEventState]; `eventType` is the lower-cased wire
// parameter (`sequence_ok`).
func (b *Bridge) PublishChannelImpulseState(ctx context.Context, centralName, iface, address string, channel int, eventType string) error {
	return b.publishChannelEventLeaf(ctx, b.topics.ChannelImpulse(b.resolvedCentral(centralName), iface, address, channel), eventType)
}

// PublishChannelDeviceErrorState emits a non-retained device-error pulse on
// the channel's `device_error` topic. `eventType` is the lower-cased wire
// parameter (`error`, `sensor_error`, `error_overheat`, …) — device-error
// parameters are prefix-matched and open-ended, so the set is not closed.
func (b *Bridge) PublishChannelDeviceErrorState(ctx context.Context, centralName, iface, address string, channel int, eventType string) error {
	return b.publishChannelEventLeaf(ctx, b.topics.ChannelDeviceError(b.resolvedCentral(centralName), iface, address, channel), eventType)
}

// publishChannelEventLeaf is the shared body of the per-kind pulse
// publishers. QoS0 and non-retained, like the keypress leaf: an event
// entity must receive a fresh pulse, and a retained one would re-fire on
// every reconnect.
func (b *Bridge) publishChannelEventLeaf(ctx context.Context, topic, eventType string) error {
	if !b.cfg.RawEnabled || topic == "" || eventType == "" {
		return nil
	}
	buf, err := renderPulse(eventType, pulseExtension{Available: true}, time.Time{})
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, topic, buf, QoS0, false)
}

// PublishSysvar emits a sysvar value on the canonical ADR-0011 topic
// owned by the sysvar model object (`<base>/status/<central>/hub/sysvars/
// <name>`). The bridge only fills in `base` and publishes
// the value; it never decides the topic shape.
//
// The publish is retained, which makes a nil value a trap: zero bytes
// on a retained topic is MQTT's retraction, so a sysvar the CCU reports
// as nil used to delete its own state topic and take the entity with
// it. Such a value is refused with [ErrNilValue] instead, leaving the
// last known reading in place; [Bridge.RetractSysvarState] is the one
// way to clear the topic on purpose.
func (b *Bridge) PublishSysvar(ctx context.Context, centralName string, sv pload.MQTTAddressable, value any) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topics := sv.MQTTTopics(b.cfg.Base, b.resolvedCentral(centralName))
	if topics.State == "" {
		return nil
	}
	if value == nil {
		return ErrNilValue
	}
	return b.publishRuntimeStatus(ctx, centralName, topics.State, value, nil)
}

// RetractSysvarState clears the retained raw-plane state topic
// [Bridge.PublishSysvar] wrote for sv, by re-resolving the identical topic
// from sv.MQTTTopics and publishing an empty retained payload to it. Used
// when a whole central is removed at runtime: the per-sysvar OnRemoved hook
// only fires for a sysvar the CCU drops one at a time, never for the whole
// central leaving the registry, so this is the only path that clears it.
// No-op when the raw plane is disabled — nothing was published in the first
// place.
func (b *Bridge) RetractSysvarState(ctx context.Context, centralName string, sv pload.MQTTAddressable) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topics := sv.MQTTTopics(b.cfg.Base, b.resolvedCentral(centralName))
	if topics.State == "" {
		return nil
	}
	return b.evictRuntimeState(ctx, centralName, topics.State)
}

// ProgramRoles returns a source's declared controls, resolved against the bridge's
// runtime context (topic base, resolved central name), which the model
// does not hold. Returns nil for a source that declares none — a single
// control described by MQTTTopics.
func (b *Bridge) ProgramRoles(centralName string, prog pload.MQTTAddressable) []pload.MQTTRole {
	ra, ok := prog.(pload.MQTTRoleAddressable)
	if !ok {
		return nil
	}
	return ra.MQTTRoles(b.cfg.Base, b.resolvedCentral(centralName))
}

// PublishRoleAvailability reports whether one declared control is usable
// right now, on the availability topic that role declared. Roles without
// such a topic are skipped: their availability is fully covered by the
// bridge- and device-level topics.
func (b *Bridge) PublishRoleAvailability(ctx context.Context, role *pload.MQTTRole, available bool) error {
	if !b.cfg.RawEnabled || role.Topics.Availability == "" {
		return nil
	}
	_, err := b.publishOnline(ctx, role.Topics.Availability, available)
	return err
}

// PublishProgram emits the program's active flag on the canonical
// ADR-0011 state topic owned by the program model object — and ONLY
// there. The `…/active` and `…/trigger` `set` items are command topics this
// daemon itself subscribes to, and a broker routes a publisher's own
// messages back to its established subscriptions with Retain=false
// (no No-Local option is used). An earlier state mirror onto
// `…/trigger` therefore executed every program via the daemon's own
// command handler on each state publish — twice per boot, once per
// freshly discovered program, deactivated programs included. See
// TestHubStatePublishesAreDisjointFromCommandSubscriptions.
func (b *Bridge) PublishProgram(ctx context.Context, centralName string, prog pload.MQTTAddressable, active bool) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topics := prog.MQTTTopics(b.cfg.Base, b.resolvedCentral(centralName))
	if topics.State == "" {
		return nil
	}
	return b.publishRuntimeStatus(ctx, centralName, topics.State, active, nil)
}

// RetractProgramTopics clears every retained raw-plane topic
// [Bridge.PublishProgram] and [Bridge.PublishRoleAvailability] wrote for
// prog: its state topic and, for each declared role that owns one (the
// execute button's availability), that role's topic. Built from the same
// prog.MQTTTopics / prog.MQTTRoles resolvers the publish side calls, so the
// retract side can never name a topic the publish side would not also name.
// Used when a whole central is removed at runtime — the per-program
// OnRemoved hook only fires for a program the CCU drops one at a time.
// No-op when the raw plane is disabled.
func (b *Bridge) RetractProgramTopics(ctx context.Context, centralName string, prog pload.MQTTAddressable) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	central := b.resolvedCentral(centralName)
	topics := prog.MQTTTopics(b.cfg.Base, central)
	if topics.State != "" {
		if err := b.evictRuntimeState(ctx, central, topics.State); err != nil {
			return err
		}
	}
	if ra, ok := prog.(pload.MQTTRoleAddressable); ok {
		roles := ra.MQTTRoles(b.cfg.Base, central)
		for i := range roles {
			role := &roles[i]
			if role.Topics.Availability == "" {
				continue
			}
			if err := b.retractOnline(ctx, role.Topics.Availability); err != nil {
				return err
			}
		}
	}
	return nil
}

// PublishInstallMode emits the per-interface install-mode countdown
// (remaining seconds) to the retained topic
// `<base>/status/<central>/hub/install_mode/<iface>`. The reference stack
// exposes one remaining-seconds sensor per interface; each carries its
// own retained state topic.
func (b *Bridge) PublishInstallMode(ctx context.Context, centralName, iface string, seconds int) error {
	if !b.cfg.RawEnabled || iface == "" {
		return nil
	}
	topic := naming.MQTTHubInstallModeForInterface(b.cfg.Base, b.resolvedCentral(centralName), iface)
	return b.publishRuntimeStatus(ctx, centralName, topic, seconds, nil)
}

// RetractInstallMode clears the retained countdown [Bridge.PublishInstallMode]
// wrote for an interface that no longer has a pairing window. No-op when the
// raw plane is disabled.
func (b *Bridge) RetractInstallMode(ctx context.Context, centralName, iface string) error {
	if !b.cfg.RawEnabled || iface == "" {
		return nil
	}
	return b.evictRuntimeState(ctx, centralName,
		naming.MQTTHubInstallModeForInterface(b.cfg.Base, b.resolvedCentral(centralName), iface))
}

// PublishAlarmMessages emits the active alarm-message list to the
// topic owned by the [hub.AlarmMessages] aggregate.
func (b *Bridge) PublishAlarmMessages(ctx context.Context, centralName string, agg pload.MQTTAddressable, items any) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topics := agg.MQTTTopics(b.cfg.Base, b.resolvedCentral(centralName))
	if topics.State == "" {
		return nil
	}
	return b.publishRuntimeStatus(ctx, centralName, topics.State, items, nil)
}

// PublishServiceMessages mirrors PublishAlarmMessages for the
// service-messages aggregate.
func (b *Bridge) PublishServiceMessages(ctx context.Context, centralName string, agg pload.MQTTAddressable, items any) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topics := agg.MQTTTopics(b.cfg.Base, b.resolvedCentral(centralName))
	if topics.State == "" {
		return nil
	}
	return b.publishRuntimeStatus(ctx, centralName, topics.State, items, nil)
}

// PublishInbox emits the pending inbox-device list to the topic
// owned by the inbox aggregate.
func (b *Bridge) PublishInbox(ctx context.Context, centralName string, agg pload.MQTTAddressable, items any) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topics := agg.MQTTTopics(b.cfg.Base, b.resolvedCentral(centralName))
	if topics.State == "" {
		return nil
	}
	return b.publishRuntimeStatus(ctx, centralName, topics.State, items, nil)
}

// ConnectivityPublisher is the contract the [hub.Connectivity]
// aggregate satisfies for per-interface topic resolution. It is a
// per-interface specialisation of [pload.MQTTAddressable] because
// the aggregate spans many interfaces under one model object.
type ConnectivityPublisher interface {
	MQTTTopicsForInterface(base, centralName, iface string) pload.MQTTTopicSet
}

// PublishConnectivity flips the per-interface availability flag at
// the topic owned by the [hub.Connectivity] aggregate.
func (b *Bridge) PublishConnectivity(ctx context.Context, centralName string, conn ConnectivityPublisher, iface string, connected bool) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topics := conn.MQTTTopicsForInterface(b.cfg.Base, b.resolvedCentral(centralName), iface)
	if topics.State == "" {
		return nil
	}
	return b.publishRuntimeStatus(ctx, centralName, topics.State, connected, nil)
}

// dataPointStateTopic returns the state topic for a data-point defined
// by the given coordinates, the VALUES-bucket topic that
// [Bridge.PublishSlotState] writes. Kept as a helper so [Bridge.EvictState]
// builds the topic through one construction path. The raw-plane topic is the only topic that
// EvictState needs to clear; Discovery and slot companion topics are not erased
// because they carry semantic metadata (config, modes, …) that does
// not go stale in the same way a value payload does.
func (b *Bridge) dataPointStateTopic(centralName, iface, address string, channel int, parameter string) string {
	return b.topics.DataPointState(b.resolvedCentral(centralName), iface, address, channel, parameter)
}

// resolvedCentral returns central if non-empty, otherwise the bridge's
// configured default central name. Used by topic helpers that are
// called with an empty central in some synthetic-event flows.
func (b *Bridge) resolvedCentral(centralName string) string {
	if centralName != "" {
		return centralName
	}
	return b.cfg.CentralName
}

// cleanupCentralNames returns every central the retained sweeps have to
// reason about: the live fleet when the composition root wired a supplier,
// the boot snapshot when it only wired the list, otherwise the bridge's
// default central alone.
//
// The supplier is asked on every sweep rather than once at construction
// because a CCU adopted at runtime is in no boot-time list — and a sweep
// that does not know a central clears the topics that central is actively
// publishing.
//
// The fallback keeps a single-CCU deployment covered, and it stays safe
// for a multi-CCU one: a candidate topic is only ever cleared when it is
// no configured central's live topic, so a shorter list clears less, not
// more.
func (b *Bridge) cleanupCentralNames() []string {
	if b.cfg.CentralNamesSupplier != nil {
		if live := b.cfg.CentralNamesSupplier(); len(live) > 0 {
			return live
		}
	}
	if len(b.cfg.CentralNames) > 0 {
		return b.cfg.CentralNames
	}
	if b.cfg.CentralName != "" {
		return []string{b.cfg.CentralName}
	}
	return nil
}

// EvictState publishes an empty retained payload (nil / zero bytes) to the
// raw-plane state topic for the given data point. The daemon does not call it.
// The empty payload deletes the retained message from the broker so that HA — and any other
// subscriber — stops showing a stale value from a previous daemon
// run. Should only be called when the daemon cannot obtain a fresh
// observed value (LoadValue returned observed=false or an error).
//
// EvictState is best-effort: it publishes only to the raw-plane state
// topic (the VALUES-bucket topic [Bridge.PublishSlotState] writes). Discovery and slot
// companion topics are NOT touched — their content is metadata
// (min/max/value_list/modes) that does not go stale like a scalar
// value does.
//
// No-ops when the raw plane is disabled.
func (b *Bridge) EvictState(
	ctx context.Context,
	centralName, iface, address string,
	channel int,
	parameter string,
) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	topic := b.dataPointStateTopic(centralName, iface, address, channel, parameter)
	// An empty payload with retain=true is how MQTT deletes a retained
	// message.
	if err := b.client.Publish(ctx, topic, []byte{}, b.cfg.QoS.State, true); err != nil {
		return err
	}
	// Eviction has to be symmetric with the index that drives retraction.
	// The topic carries nothing any more, so leaving its entry in
	// rawTopics made [Bridge.RetractRawStateForDevice] clear an already
	// cleared topic a second time on device removal — a retained-message
	// delete for a message that no longer exists, counted as a publish
	// and, on a broker that rejects it, as a publish error. The
	// retract-side helper deletes from its maps for exactly this reason;
	// this side now does too.
	b.forgetRawTopic(topic)
	// The next value on the topic starts a new `lc`: nothing is retained to
	// have stood still since.
	b.clock.forget(topic)
	return nil
}

// Topics exposes the builder for adapters that need to subscribe to
// specific command topics.
func (b *Bridge) Topics() *TopicBuilder { return b.topics }

// CommandQoS exposes the bridge's inbound-command QoS
// ([QoSProfile.Commands]).
//
// Nothing calls it: the composition root builds the CommandSubscriber
// without [CommandSubscriber.WithQoS], so inbound subscriptions use that
// type's own QoS1 default. There is no operator setting behind this
// either — BridgeConfig.QoS is never populated from the daemon config.
func (b *Bridge) CommandQoS() QoS { return b.cfg.QoS.Commands }

// PublishSystemStatus publishes one system-status event to the per-central
// status item `<base>/status/<central>/system/status`. Non-retained, QoS 0 —
// the item carries live events, not persistent state. The event's type is
// `val` — the component that changed — and the rest of the event document
// travels under `hm`; the event's own time is `ts`. Returns nil
// when RawEnabled is false (disabled broker plane).
func (b *Bridge) PublishSystemStatus(ctx context.Context, centralName, eventType string, hm any, at time.Time) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	body, err := renderPulse(eventType, hm, at)
	if err != nil {
		return err
	}
	return b.client.Publish(ctx, b.topics.SystemStatus(centralName), body, QoS0, false)
}

// PublishHubSystemHealthScore publishes the system-health score (0–100) to
// the retained item `<base>/status/<central>/system/health_score`. Returns nil when
// RawEnabled is false.
func (b *Bridge) PublishHubSystemHealthScore(ctx context.Context, centralName string, score float64) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	// A negative score is the not-ready sentinel (the central is FAILED, so
	// the score is unknown). Clear the retained topic with an empty payload
	// rather than publishing a bogus "-1", so a reconnecting consumer does
	// not resurrect the stale reading this outage invalidated.
	if score < 0 {
		return b.evictRuntimeState(ctx, centralName, b.topics.HubSystemHealthScore(centralName))
	}
	return b.publishRuntimeStatus(ctx, centralName, b.topics.HubSystemHealthScore(centralName), score, nil)
}

// PublishHubConnectionLatency publishes the aggregated CCU round-trip
// latency (ms) to the retained item `<base>/status/<central>/system/latency`.
// The reference stack exposes ONE central-wide connection-latency sensor
// fed from the aggregated ping/pong metric, not per-interface samples.
// Returns nil when RawEnabled is false.
func (b *Bridge) PublishHubConnectionLatency(ctx context.Context, centralName string, latencyMs float64) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	return b.publishRuntimeStatus(ctx, centralName, b.topics.HubConnectionLatency(centralName), latencyMs, nil)
}

// PublishHubLastEventAge publishes the age (seconds) of the newest
// backend event to the retained topic
// `<base>/status/<central>/system/last_event_age`. Returns nil when RawEnabled
// is false.
func (b *Bridge) PublishHubLastEventAge(ctx context.Context, centralName string, ageSeconds float64) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	return b.publishRuntimeStatus(ctx, centralName, b.topics.HubLastEventAge(centralName), ageSeconds, nil)
}

// PublishHubUpdate publishes the CCU's firmware-update state to the
// retained item `<base>/status/<central>/hub/update` as the `val` document with
// the fields expected by HA's MQTT Update entity:
// `installed_version`, `latest_version`, and `in_progress`.
// Returns nil when RawEnabled is false.
func (b *Bridge) PublishHubUpdate(ctx context.Context, centralName, installedVersion, latestVersion string, inProgress bool) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	payload := struct {
		InstalledVersion string `json:"installed_version"`
		LatestVersion    string `json:"latest_version"`
		InProgress       bool   `json:"in_progress"`
	}{
		InstalledVersion: installedVersion,
		LatestVersion:    latestVersion,
		InProgress:       inProgress,
	}
	return b.publishRuntimeStatus(ctx, centralName, b.topics.HubUpdate(centralName), payload, nil)
}

// RetractHubUpdate clears the retained topic [Bridge.PublishHubUpdate]
// wrote for centralName. Used when a whole central is removed at runtime:
// unlike a program or sysvar there is no OnRemoved hook for this singleton
// at all, so RetractCentral is its only retract path. No-op when the raw
// plane is disabled.
func (b *Bridge) RetractHubUpdate(ctx context.Context, centralName string) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	return b.evictRuntimeState(ctx, centralName, b.topics.HubUpdate(centralName))
}

// PublishAddonUpdateState publishes the CCU add-on self-updater's
// status (ADR 0057) to the retained, daemon-level (no <central>
// segment) item `<base>/status/system/addon_update`, in the same
// `installed_version` / `latest_version` / `in_progress` shape
// [Bridge.PublishHubUpdate] uses so both ride the same HA `update`
// entity contract. Returns nil when RawEnabled is false.
func (b *Bridge) PublishAddonUpdateState(ctx context.Context, installedVersion, latestVersion string, inProgress bool) error {
	if !b.cfg.RawEnabled {
		return nil
	}
	payload := struct {
		InstalledVersion string `json:"installed_version"`
		LatestVersion    string `json:"latest_version"`
		InProgress       bool   `json:"in_progress"`
	}{
		InstalledVersion: installedVersion,
		LatestVersion:    latestVersion,
		InProgress:       inProgress,
	}
	return b.publishRuntimeStatus(ctx, "", b.topics.AddonUpdateState(), payload, nil)
}

// PublishChannelEventDiscovery publishes the HA Discovery payload for
// a press-button channel without going through a synthetic
// value-change event. Boot-time entry point: PublishInitialSnapshot
// calls this for every channel that exposes PRESS_* parameters so
// HA's event entities exist immediately, even before the first button
// press. Without this an HA user wouldn't see button entities until
// somebody actually pressed the button — and many physical buttons
// have no observed value persisted on the CCU between presses.
//
// Routes through the same decision as the runtime [DefaultDiscoveryBuilder.Build] flow: a
// channel that exposes any PRESS_* parameter, one type or several,
// emits one HA `event` entity per channel via [DefaultDiscoveryBuilder.BuildChannelEvent]. The
// per-parameter [DefaultDiscoveryBuilder.Build] heuristic only applies when the event carries
// no channel inspector to aggregate over.
//
// Idempotent — the publisher's dedup gate (`b.pub`) skips a config it
// has already published unchanged.
func (b *Bridge) PublishChannelEventDiscovery(ctx context.Context, ev Event) error {
	return b.announce(ctx, ev.Central, b.describeChannelEventDiscovery(ev), false)
}

// PublishCustomDPDiscovery publishes the aggregate (channel-level)
// HA-Discovery payload for a channel's custom-DP plus any companion
// entities it spawns. ev must carry the custom-DP as ev.Source.
//
// The regular per-DP register-and-load path only emits the aggregate as
// a side effect of an observed VALUES parameter. Write-only custom-DPs
// (HmIP-WRCD text-display) have no readable parameter, so that path
// never fires and the entity never reaches HA. This snapshot helper
// emits the aggregate directly so write-only custom-DPs surface from
// boot. Idempotent — the publisher's dedup gate (`b.pub`) skips a config
// it has already published unchanged.
//
// Companion entities: a text-display custom-DP spawns ONLY a `notify`
// entity (reference parity — TEXT_DISPLAY maps to notify alone; the
// aggregate `text` entity is suppressed in aggregateChannel).
func (b *Bridge) PublishCustomDPDiscovery(ctx context.Context, ev Event) error {
	return b.announce(ctx, ev.Central, b.describeCustomDPDiscovery(ev), false)
}

// Reasons the bridge itself gives a data point no entity, before the
// builder is asked.
const (
	// DiscoveryHiddenParameter means: the parameter visibility rules
	// (ignored and hidden parameters, the MASTER whitelist) leave the
	// parameter off the MQTT plane.
	DiscoveryHiddenParameter DiscoveryReason = "hidden_parameter"
	// DiscoveryNotVisible means: the model marks the data point as not
	// visible, and no custom data point on its channel needs it.
	DiscoveryNotVisible DiscoveryReason = "not_visible"
	// DiscoveryChannelHidden means: the operator hid the channel.
	DiscoveryChannelHidden DiscoveryReason = "channel_hidden"
	// DiscoveryDisabled means: Home Assistant discovery is switched off.
	DiscoveryDisabled DiscoveryReason = "discovery_disabled"
	// DiscoveryNoCustomDataPoint means: the channel's own entity was
	// asked for an event that carries no custom data point.
	DiscoveryNoCustomDataPoint DiscoveryReason = "no_custom_data_point"
	// DiscoveryNoEntity means: the builder has no entity for the subject.
	DiscoveryNoEntity DiscoveryReason = "no_entity"
	// DiscoveryBuilderDeclined means: a builder that states no reason
	// announced nothing.
	DiscoveryBuilderDeclined DiscoveryReason = "builder_declined"
)

// DiscoveryDescription is everything the bridge announces for one event
// on one of its announcing paths: the entity, or the reason there is
// none, and the companion entities that go with it. Announcing publishes
// exactly this; nothing else decides.
type DiscoveryDescription struct {
	Verdict DiscoveryVerdict
	// Companions are announced after the entity: the press button of a
	// writable press, the notify entity of a text display.
	Companions []DiscoveryItem
}

// builderVerdict asks the configured builder. The default builder states
// its reason; any other is asked through [DiscoveryBuilder.Build].
func (b *Bridge) builderVerdict(ev Event) DiscoveryVerdict {
	if dd, ok := b.cfg.DiscoveryBuilder.(*DefaultDiscoveryBuilder); ok {
		return dd.decide(ev)
	}
	component, nodeID, objectID, payload, ok := b.cfg.DiscoveryBuilder.Build(ev)
	if !ok {
		return withhold(DiscoveryBuilderDeclined)
	}
	return DiscoveryVerdict{Component: component, NodeID: nodeID, ObjectID: objectID, Payload: payload, OK: true}
}

// describeDataPointDiscovery is the description for a data point's event:
// the visibility gate (asked with the event's real paramset key — MASTER
// visibility is a default-deny whitelist), the hidden-channel gate, then
// the builder, and the press-button companion whether or not the builder
// announced an entity.
func (b *Bridge) describeDataPointDiscovery(ev Event) DiscoveryDescription {
	if b.cfg.Visibility != nil &&
		!b.cfg.Visibility.VisibleForChannel(ev.Model, ev.ChannelType, ev.ChannelNo, ev.visibilityParamset(), hmenum.Parameter(ev.Parameter)) {
		return DiscoveryDescription{Verdict: withhold(DiscoveryHiddenParameter)}
	}
	if b.cfg.ChannelHidden != nil && b.cfg.ChannelHidden(ev.Central, ev.ChannelAddress) {
		return DiscoveryDescription{Verdict: withhold(DiscoveryChannelHidden)}
	}
	if !b.cfg.HADiscoveryEnabled || b.cfg.DiscoveryBuilder == nil {
		return DiscoveryDescription{Verdict: withhold(DiscoveryDisabled)}
	}
	return DiscoveryDescription{Verdict: b.builderVerdict(ev), Companions: b.pressButtonCompanion(ev)}
}

// describeChannelEventDiscovery is the description for a channel's event
// entity, asked without a value change. The press-button companion goes
// only with an announced entity.
func (b *Bridge) describeChannelEventDiscovery(ev Event) DiscoveryDescription {
	if !b.cfg.HADiscoveryEnabled || b.cfg.DiscoveryBuilder == nil {
		return DiscoveryDescription{Verdict: withhold(DiscoveryDisabled)}
	}
	d := DiscoveryDescription{Verdict: b.builderVerdict(ev)}
	if d.Verdict.OK {
		d.Companions = b.pressButtonCompanion(ev)
	}
	return d
}

// describeCustomDPDiscovery is the description for a channel's custom
// data point, asked directly: a write-only one has no readable parameter
// whose event would announce it. The notify companion of a text display
// goes with it whether or not the builder announced an entity — the
// display's own entity is suppressed and notify is its only surface.
func (b *Bridge) describeCustomDPDiscovery(ev Event) DiscoveryDescription {
	if !b.cfg.HADiscoveryEnabled || b.cfg.DiscoveryBuilder == nil {
		return DiscoveryDescription{Verdict: withhold(DiscoveryDisabled)}
	}
	if ev.Source == nil {
		return DiscoveryDescription{Verdict: withhold(DiscoveryNoCustomDataPoint)}
	}
	return DiscoveryDescription{Verdict: b.builderVerdict(ev), Companions: b.textDisplayNotifyCompanion(ev)}
}

// HoldsRawTopic reports whether this bridge has written the retained raw
// topic since it started and not retracted it. It answers for the topics
// that are written as a consequence of a value arriving rather than by a
// rule that can be asked: the aggregate state of a custom data point is
// one.
func (b *Bridge) HoldsRawTopic(topic string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.rawTopics[topic]
	return ok
}

// RawEnabled reports whether this bridge writes the raw topic plane.
func (b *Bridge) RawEnabled() bool { return b.cfg.RawEnabled }

// DiscoveryEnabled reports whether this bridge announces Home Assistant
// entities at all.
func (b *Bridge) DiscoveryEnabled() bool {
	return b.cfg.HADiscoveryEnabled && b.cfg.DiscoveryBuilder != nil
}

// DiscoveryConfigTopic is the retained topic an entity's config is
// published to, and false when this bridge publishes one document per
// device instead: an entity is then a component of that document and has
// no topic of its own.
func (b *Bridge) DiscoveryConfigTopic(component, nodeID, objectID string) (string, bool) {
	if b.bundles != nil {
		return "", false
	}
	return b.topics.DiscoveryConfig(component, nodeID, objectID), true
}

// describeItem is the description for an entity only the default builder
// knows how to build: discovery has to be on, the default builder has to
// be the configured one, and it has to return an item.
func (b *Bridge) describeItem(build func(*DefaultDiscoveryBuilder) DiscoveryItem) DiscoveryDescription {
	if !b.cfg.HADiscoveryEnabled || b.cfg.DiscoveryBuilder == nil {
		return DiscoveryDescription{Verdict: withhold(DiscoveryDisabled)}
	}
	builder, ok := b.cfg.DiscoveryBuilder.(*DefaultDiscoveryBuilder)
	if !ok {
		return DiscoveryDescription{Verdict: withhold(DiscoveryBuilderDeclined)}
	}
	item := build(builder)
	if !item.OK {
		return DiscoveryDescription{Verdict: withhold(DiscoveryNoEntity)}
	}
	return DiscoveryDescription{Verdict: DiscoveryVerdict{
		Component: item.Component, NodeID: item.NodeID, ObjectID: item.ObjectID, Payload: item.Payload, OK: true,
	}}
}

// DescribeDataPointDiscovery is the description [Bridge.PublishState] and
// [Bridge.PublishDiscoveryOnly] announce from, for a reader that wants
// the decision without the publish.
func (b *Bridge) DescribeDataPointDiscovery(ev Event) DiscoveryDescription {
	return b.describeDataPointDiscovery(ev)
}

// DescribeChannelEventDiscovery is the description
// [Bridge.PublishChannelEventDiscovery] announces from.
func (b *Bridge) DescribeChannelEventDiscovery(ev Event) DiscoveryDescription {
	return b.describeChannelEventDiscovery(ev)
}

// DescribeCustomDPDiscovery is the description
// [Bridge.PublishCustomDPDiscovery] announces from.
func (b *Bridge) DescribeCustomDPDiscovery(ev Event) DiscoveryDescription {
	return b.describeCustomDPDiscovery(ev)
}

// pressButtonCompanion is the press-button entity of a click-event
// parameter the model marked as a button (category=button,
// usage=data_point). Writable presses — virtual-remote actions, a plain
// KEY channel's PRESS_SHORT/PRESS_LONG, and additional_data_points-promoted
// dimmer-input presses — are each exposed as a clickable HA `button`
// (disabled by default) IN ADDITION to the per-channel keypress `event`
// entity that every press channel gets.
//
// None when the configured builder is not the [DefaultDiscoveryBuilder]
// or the event is not a press-button parameter.
func (b *Bridge) pressButtonCompanion(ev Event) []DiscoveryItem {
	dd, ok := b.cfg.DiscoveryBuilder.(*DefaultDiscoveryBuilder)
	if !ok {
		return nil
	}
	if item := dd.BuildPressButton(ev); item.OK {
		return []DiscoveryItem{item}
	}
	return nil
}

// textDisplayNotifyCompanion is the notify entity of a text-display
// custom-DP (HmIP-WRCD). The reference stack maps a TEXT_DISPLAY
// custom-DP onto a `notify` entity ONLY; the aggregate `text` entity is
// suppressed in aggregateChannel, so this is the sole HA surface for the
// display.
//
// None when the configured builder is not the [DefaultDiscoveryBuilder]
// or the event does not carry a text-display custom-DP.
func (b *Bridge) textDisplayNotifyCompanion(ev Event) []DiscoveryItem {
	dd, ok := b.cfg.DiscoveryBuilder.(*DefaultDiscoveryBuilder)
	if !ok {
		return nil
	}
	if item := dd.BuildTextDisplayNotify(ev); item.OK {
		return []DiscoveryItem{item}
	}
	return nil
}

// announce publishes a description: the entity first, then its
// companions. A failing entity publish is returned and stops the
// companions; countEntityError says whether it also counts as a publish
// error of the central, which the data-point paths do and the direct
// snapshot paths do not. A failing companion is counted and swallowed —
// the entity is announced, and the companion is published again on the
// next event or snapshot pass.
func (b *Bridge) announce(ctx context.Context, central string, d DiscoveryDescription, countEntityError bool) error {
	if v := d.Verdict; v.OK {
		if err := b.publishDiscovery(ctx, central, v.Component, v.NodeID, v.ObjectID, v.Payload); err != nil {
			if countEntityError {
				b.incPublishErrors(central)
			}
			return err
		}
	}
	for i := range d.Companions {
		item := &d.Companions[i]
		if err := b.publishDiscovery(ctx, central, item.Component, item.NodeID, item.ObjectID, item.Payload); err != nil {
			b.incPublishErrors(central)
		}
	}
	return nil
}

// RetractDiscoveryForDevice retracts every HA-Discovery config this bridge
// declared for the given device address — publishing an empty retained payload
// to each topic — and drops those entries from the publisher's declared set,
// so the device's entities disappear from Home Assistant at once. The daemon
// does not call this form: on a device removal it knows the central and calls
// [Bridge.RetractDiscoveryForCentralDevice]. Pruning the declared entries additionally stops the dedup gate from
// suppressing a re-publish should the same address reappear later.
//
// The discovery topic shape is
// `homeassistant/<component>/<node_id>/<object_id>/config` where node_id is
// `<central-slug>_<lower(address)>`. This form matches on `_<lower(addr)>/`
// alone, so it reaches the node ids of EVERY central the bridge serves.
// Device addresses are unique per CCU but not across CCUs — the virtual
// remote and the BidCoS pseudo devices carry the identical address on every
// one of them — so prefer [Bridge.RetractDiscoveryForCentralDevice] wherever
// the removal's central is known, and reserve this form for the case where
// the address is to be cleared everywhere.
//
// Returns the number of config topics retracted. A no-op when HA Discovery is
// disabled or the address declared no configs.
func (b *Bridge) RetractDiscoveryForDevice(ctx context.Context, deviceAddress string) int {
	return b.RetractDiscoveryForCentralDevice(ctx, "", deviceAddress)
}

// retractUnscopedDiscovery reports whether the sweeps may claim the unscoped
// node-id namespace as well as this daemon's scoped one. Nil-safe so the
// predicate builders stay usable from tests that construct a bare [Bridge].
func (b *Bridge) retractUnscopedDiscovery() bool {
	if b == nil {
		return false
	}
	return b.cfg.RetractUnscopedDiscovery
}

// RetractDiscoveryForCentralDevice is [Bridge.RetractDiscoveryForDevice]
// scoped to one central: it clears only the configs published under that
// central's node-id namespace.
//
// The scope is the whole point. The declared set is bridge-wide, the
// bridge is daemon-global, and a removal always belongs to exactly one CCU.
// An unscoped needle therefore retracted a second CCU's live entities
// whenever the address repeats verbatim across centrals, which it does for
// every virtual-remote and BidCoS pseudo device — deleting one CCU, or
// resetting its cache, took those entities off the consumer for every other
// CCU until the next daemon restart republished them.
//
// An empty centralName keeps the bridge-wide behaviour.
func (b *Bridge) RetractDiscoveryForCentralDevice(ctx context.Context, centralName, deviceAddress string) int {
	if deviceAddress == "" || !b.cfg.HADiscoveryEnabled {
		return 0
	}
	// The declared set lives in the runtime now, so the needle runs over
	// the topic list it reports and the retraction goes back through it:
	// [hapublisher.Runtime.Retract] clears the broker's retained message
	// and drops both the dedup entry and the in-flight claim, which is
	// exactly what the local map walk used to do by hand.
	matched := b.centralDeviceDiscoveryTopics(centralName, deviceAddress)
	for _, topic := range matched {
		// A retraction settles a deferred one of the same topic.
		b.holds.cancel(topicHoldKey(topic))
		// Best-effort per topic: a publish error is counted but does not
		// abort the sweep — a boot-time orphan-cleanup pass is the
		// backstop. Retracted one at a time so the count is per topic.
		if err := b.pub.Retract(ctx, topic); err != nil {
			b.incPublishErrors(centralName)
		}
	}
	return len(matched)
}

// centralDeviceDiscoveryTopics lists the declared discovery topics of one
// device under the central's node-id namespace — the set
// [Bridge.RetractDiscoveryForCentralDevice] clears and
// [Bridge.HoldDiscoveryForCentralDevice] holds. An empty centralName matches
// the address under any central.
func (b *Bridge) centralDeviceDiscoveryTopics(centralName, deviceAddress string) []string {
	addr := strings.ToLower(deviceAddress)
	match := func(topic string) bool { return strings.Contains(topic, "_"+addr+"/") }
	// Both node-id spellings the sweep recognises: the canonical
	// discovery slug and the plain topic-safe escape an earlier build
	// wrote. A retained config under either belongs to this central.
	if prefixes := discoveryNodePrefixes(b.topics.DiscoveryNodeScope(), b.retractUnscopedDiscovery(), centralName); len(prefixes) > 0 {
		match = func(topic string) bool {
			for _, p := range prefixes {
				if strings.Contains(topic, "/"+p+addr+"/") {
					return true
				}
			}
			return false
		}
	}
	var matched []string
	for _, topic := range b.pub.Declared() {
		if match(strings.ToLower(topic)) {
			matched = append(matched, topic)
		}
	}
	return matched
}

// retractTopicsMatching walks m for every topic match accepts, publishes
// an empty retained payload to clear it from the broker, and removes the
// matched entries from m so a re-declare (e.g. the same address
// re-pairing later) is not suppressed by a stale dedup entry. Used by
// [Bridge.RetractRawStateForDevice] for the rawTopics and configCache
// maps; the discovery retraction goes through the publisher runtime
// instead.
//
// match receives the lower-cased topic, because the two planes spell the
// address differently: discovery node ids lower-case it, raw topics
// upper-case it, and the removal event carries the CCU's own spelling —
// which is mixed case for the virtual remote and the BidCoS pseudo
// devices. A case-sensitive comparison silently matched none of their
// retained topics.
//
// Best-effort: a publish error is counted but does not abort the sweep
// — a boot-time orphan-cleanup pass (where one exists) is the backstop.
//
// centralName labels every counted publish_errors increment; an empty
// value (the bridge-wide retraction forms) leaves the label blank
// rather than attributing a multi-central sweep to one CCU.
func (b *Bridge) retractTopicsMatching(ctx context.Context, centralName string, m map[string][]byte, match func(lowerTopic string) bool, qos QoS) int {
	b.mu.Lock()
	topics := make([]string, 0)
	for topic := range m {
		if match(strings.ToLower(topic)) {
			topics = append(topics, topic)
			delete(m, topic)
		}
	}
	b.mu.Unlock()
	for _, topic := range topics {
		if err := b.client.Publish(ctx, topic, nil, qos, true); err != nil {
			b.incPublishErrors(centralName)
		}
	}
	return len(topics)
}

// topicSegment returns the idx-th `/`-separated segment of topic, or ""
// when the topic has no such segment.
//
// It exists so an address-scoped retraction can ask whether the address
// occupies the position it is published at, rather than whether the
// string appears anywhere in the topic. The two questions differ
// wherever an address collides with another segment's spelling, and on
// a HomeMatic CCU they do: the virtual remote's address is the
// interface id `BidCoS-RF`.
func topicSegment(topic string, idx int) string {
	for range idx {
		i := strings.IndexByte(topic, '/')
		if i < 0 {
			return ""
		}
		topic = topic[i+1:]
	}
	if i := strings.IndexByte(topic, '/'); i >= 0 {
		topic = topic[:i]
	}
	return topic
}

// rememberRawTopic records topic in the address-scoped raw-topic index
// used by [Bridge.RetractRawStateForDevice] to find every retained
// per-data-point state topic a removed device declared, without
// needing the device's channel/parameter list to still exist in the
// domain model at removal time.
func (b *Bridge) rememberRawTopic(topic string) {
	if topic == "" {
		return
	}
	b.mu.Lock()
	b.rawTopics[topic] = nil
	b.mu.Unlock()
}

// forgetRawTopic drops topic from the address-scoped raw-topic index.
//
// The counterpart of [Bridge.rememberRawTopic], called by whoever
// clears a retained topic outside the index-walking retraction helpers
// ([Bridge.EvictState]). The index means "this topic carries a retained
// payload we wrote"; a topic that has just been emptied does not, and a
// stale entry makes the next device-removal sweep retract it again.
func (b *Bridge) forgetRawTopic(topic string) {
	if topic == "" {
		return
	}
	b.mu.Lock()
	delete(b.rawTopics, topic)
	b.mu.Unlock()
}

// publishRawRetained writes body to a retained raw-plane topic and records
// the topic in the address-scoped index — but only once the broker accepted
// it, so a failed publish leaves no claim behind.
//
// Every device-scoped retained publisher must go through this rather than
// calling the client directly: [Bridge.RetractRawStateForDevice] finds a
// topic only through that index, and the boot-time orphan sweep recognises
// only the `<iface>/<addr>/<ch>/<bucket>/<PARAM>` shape. A publisher that
// skips the bookkeeping therefore leaves its retained payload on the broker
// forever after the device is unpaired.
//
// body is the value the publisher rendered; it goes out as the `val` of a
// status object (see [statusValue]). An empty body is not a value: it
// clears the retained item, as it always did.
func (b *Bridge) publishRawRetained(ctx context.Context, topic string, body []byte) error {
	payload := body
	if len(body) > 0 {
		rendered, err := b.renderStatus(topic, statusValue(body), nil, time.Time{})
		if err != nil {
			return err
		}
		payload = rendered
	} else {
		b.clock.forget(topic)
	}
	if err := b.client.Publish(ctx, topic, payload, b.cfg.QoS.State, true); err != nil {
		return err
	}
	b.rememberRawTopic(topic)
	return nil
}

// RetractRawStateForDevice clears every retained raw-plane topic this
// bridge has published for deviceAddress: the per-data-point state
// topics tracked in rawTopics (canonical PerDPState and custom-DP slot
// state), the descriptor-companion
// `/config` topics tracked in configCache, and the device-scoped
// availability / info / diagnostics topics computed directly from
// (centralName, iface, deviceAddress).
//
// Called from the DeviceRemovedEvent path alongside
// [Bridge.RetractDiscoveryForDevice] so non-HA raw-plane consumers see
// a removed device disappear immediately instead of reading a
// permanently stale `available:true` / last-known value. No-op when
// the raw plane is disabled or deviceAddress is empty.
func (b *Bridge) RetractRawStateForDevice(ctx context.Context, centralName, iface, deviceAddress string) int {
	if deviceAddress == "" || !b.cfg.RawEnabled {
		return 0
	}
	if centralName == "" {
		centralName = b.cfg.CentralName
	}
	// Scope the match to the removal's own central. Both indexes are
	// bridge-wide, and a device address is unique per CCU but not across
	// CCUs — the virtual remote and the BidCoS pseudo devices carry the
	// identical address on every one of them, so an address-only needle
	// blanked a second CCU's live retained state. The unscopable
	// legacy-alias mirror that used to be the exception to this is gone:
	// every retained topic this bridge writes now carries the
	// central segment, so the scoping has no hole left in it.
	//
	// The needle matches the ONE segment the address actually occupies,
	// not the address anywhere at any depth: `<base>/<fn>/<central>/<iface>/
	// <addr>/…`, index 1 past the prefix. A `strings.Contains` needle over
	// the whole topic matched the other positions too. The virtual remote
	// is the case that turns that into damage: its device address is
	// literally `BidCoS-RF`, the same string as the interface segment, so
	// removing that one pseudo device blanked every retained topic of the
	// entire BidCos-RF interface — every real wireless device on the CCU
	// — and the hub subtree's sysvar names were reachable the same way.
	addr := strings.ToLower(safe(deviceAddress))
	rawPrefixes := rawCentralPrefixes(b.cfg.Base, centralName)
	match := func(topic string) bool {
		for _, prefix := range rawPrefixes {
			if rest, ok := strings.CutPrefix(topic, strings.ToLower(prefix)); ok {
				return topicSegment(rest, 1) == addr
			}
		}
		return false
	}
	n := b.retractTopicsMatching(ctx, centralName, b.rawTopics, match, b.cfg.QoS.State)
	n += b.retractTopicsMatching(ctx, centralName, b.configCache, match, b.cfg.QoS.State)
	// The availability topic leaves through the availability publisher,
	// which retracts at the level it publishes at and drops the topic from
	// its own index. Naming it from the same slot the publish used is what
	// stops the retraction addressing a string the publish never wrote —
	// as a name reconstructed by hand here, cleared at the state QoS,
	// would.
	if availTopic, err := b.deviceAvailabilityTopic(centralName, iface, deviceAddress); err == nil {
		if err := b.retractOnline(ctx, availTopic); err != nil {
			b.incPublishErrors(centralName)
		} else {
			n++
		}
	}
	for _, topic := range []string{
		b.topics.DeviceInfo(centralName, iface, deviceAddress),
		b.topics.DeviceDiagnostics(centralName, iface, deviceAddress),
	} {
		if err := b.client.Publish(ctx, topic, nil, b.cfg.QoS.State, true); err != nil {
			b.incPublishErrors(centralName)
			continue
		}
		b.clock.forget(topic)
		n++
	}
	return n
}

// publishDiscovery publishes one retained HA-Discovery config through the
// shared dedup cache. An empty payload retracts the config: it is published
// (clearing the retained message) and the topic leaves the `declared` set, so
// that set keeps naming exactly the entities the bridge currently drives.
func (b *Bridge) publishDiscovery(ctx context.Context, centralName, component, nodeID, objectID string, payload []byte) error {
	if b.bundles != nil {
		return b.routeToBundle(ctx, centralName, component, nodeID, objectID, payload)
	}
	topic := b.topics.DiscoveryConfig(component, nodeID, objectID)
	// The mark of the deferred retraction, before the dedup gate: an
	// unchanged config the runtime does not republish is still one the
	// current model declares, and a retraction settles the hold as well.
	b.holds.cancel(topicHoldKey(topic))

	// An empty payload goes through Retract rather than Publish. The two
	// answer different questions: the runtime's dedup gate only retracts
	// what this process declared, which is right for a gate, while a
	// producer dropping an entity has to clear the topic whatever this
	// process knows about it — the retained config it is clearing was very
	// likely written by a previous build.
	if len(payload) == 0 {
		if err := b.pub.Retract(ctx, topic); err != nil {
			b.incPublishErrors(centralName)
			return err
		}
		b.incDiscoverySent(centralName)
		return nil
	}

	// Count what Home Assistant would refuse or silently strip a key from.
	//
	// The payload goes out either way. Home Assistant drops an undeclared
	// key and keeps the rest of the entity, so withholding the config would
	// replace a partly-working entity with no entity at all — strictly
	// worse. The counter is the signal: a non-zero mqtt_discovery_invalid
	// means a builder emits a key the schema does not declare, which is
	// otherwise invisible by construction. Advisories (what Home Assistant
	// accepts and then rewrites) deliberately do not count.
	//
	// The runtime does not do this and deliberately so: which keys a
	// platform declares is catalog knowledge, and whether a violation is
	// worth a counter is this daemon's policy.
	//
	// It is gated on the runtime having actually published, which is the
	// dedup gate this side can no longer see: a boot that re-renders nine
	// thousand identical payloads must raise the counter once per distinct
	// payload, not once per call.
	//
	// The runtime also claims the topic before the publish reaches the
	// broker and records only what the broker accepted. All of that used
	// to live here.
	published, err := b.pub.Publish(ctx, topic, payload)
	if err != nil {
		b.incPublishErrors(centralName)
		return err
	}
	if !published {
		return nil
	}
	if err := ValidateDiscoveryBody(component, payload); errors.Is(err, hadiscovery.ErrInvalidBundle) {
		b.incDiscoveryInvalid(centralName)
	}
	b.incDiscoverySent(centralName)
	return nil
}

// incMessagesSent increments the messages_sent counter for centralName
// when a collector is wired.
func (b *Bridge) incMessagesSent(centralName string) {
	if b.collector != nil {
		b.collector.MessagesSent(centralName).Inc()
	}
}

// incDiscoverySent increments the discovery_sent counter for centralName
// when a collector is wired.
func (b *Bridge) incDiscoverySent(centralName string) {
	if b.collector != nil {
		b.collector.DiscoverySent(centralName).Inc()
	}
}

// incDiscoveryInvalid increments the discovery_invalid counter for
// centralName when a collector is wired.
func (b *Bridge) incDiscoveryInvalid(centralName string) {
	if b.collector != nil {
		b.collector.DiscoveryInvalid(centralName).Inc()
	}
}

// incPublishErrors increments the publish_errors counter for centralName
// when a collector is wired.
func (b *Bridge) incPublishErrors(centralName string) {
	if b.collector != nil {
		b.collector.PublishErrors(centralName).Inc()
	}
}

// ErrNilValue reports that a publisher was handed a nil value where a
// renderable one was required.
//
// It exists to keep an accident from performing a deliberate act. An
// empty payload on a retained topic is MQTT's retraction, so rendering
// nil as zero bytes made "this data point currently reads nothing"
// indistinguishable from "delete this topic" — a sysvar whose value the
// CCU reports as nil silently removed its own state topic, taking the
// entity with it, instead of reporting that it has no value.
//
// Retraction stays reachable, deliberately and by name: the hub
// health-score publisher writes its own empty body as an explicit
// not-ready sentinel, and [Bridge.RetractSysvarState] clears a sysvar
// topic when a whole central leaves. Neither goes through
// [renderValue], so neither is affected.
var ErrNilValue = errors.New("mqtt: nil value is not publishable")

// renderValue converts a primitive Go value into the raw-plane
// payload. Booleans, numbers, and strings map to their canonical
// string form; complex values JSON-encode.
//
// A nil value is an error ([ErrNilValue]), not an empty payload — see
// that error for why.
func renderValue(v any) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		// This daemon's own sentinel rather than the shared
		// [hapublisher.ErrRawNilValue], because callers switch on it: a nil
		// value must not become zero bytes on a retained topic, which is
		// MQTT's retraction and used to delete a nil-reporting sysvar's
		// entity along with its state.
		return nil, ErrNilValue
	case []byte:
		// The one shape where this daemon and the shared renderer disagree.
		// [hapublisher.RenderRawValue] passes a []byte through as raw bytes;
		// this has always JSON-encoded it, which is a quoted base64 string.
		// Nothing in this daemon produces a []byte value — CCU values arrive
		// as bool, int, float or string — so the divergence is unreachable
		// in production, and a value shape nothing produces is not the place
		// to change a published byte on the way past. Both halves are pinned
		// by TestRenderValueMatchesTheSharedRenderer.
		return json.Marshal(x)
	}
	// Everything else is the shared renderer, byte for byte: bools as
	// `true`/`false`, strings unquoted, ints in base 10, float32 at bitSize
	// 32 so the shortest form round-trips through a float32 rather than
	// exposing the widening artefact, float64 as the shortest decimal that
	// parses back to the same float64 — the precision this plane needs
	// and the reason the shared renderer departed from its own reference.
	// Anything else falls through to JSON in both.
	return hapublisher.RenderRawValue(v)
}
