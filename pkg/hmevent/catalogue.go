// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package hmevent

import (
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// itoa converts an integer to its decimal string representation.
func itoa(n int) string { return strconv.Itoa(n) }

// joinStrings joins a slice of strings with ", " separator.
func joinStrings(ss []string) string { return strings.Join(ss, ", ") }

// Event tags. Keep the string form stable — metrics and the internal
// event-bus subscription key both reference it.
const (
	EventTypeCentralStateChanged        EventType = "central.state_changed"
	EventTypeClientStateChanged         EventType = "client.state_changed"
	EventTypeDataPointValueChanged      EventType = "datapoint.value_changed"
	EventTypeDataPointOptimisticRolled  EventType = "datapoint.optimistic_rolled_back"
	EventTypeDataPointOptimisticSettled EventType = "datapoint.optimistic_settled"
	// EventTypeDataPointSourceChanged fires when a wire data point's
	// lifecycle source token transitions (cache → live, live → stale,
	// stale → live). The value itself does not change with the
	// transition; consumers that care about freshness independent of
	// value diffs subscribe to this. See ADR 0019.
	EventTypeDataPointSourceChanged EventType = "datapoint.source_changed"
	// EventTypeCustomDataPointStateChanged labels the WebSocket push
	// that carries a Custom-DP's aggregated state. It is NOT published
	// on the event bus: the event bridge derives the aggregate from
	// the underlying wire-DP change and emits it directly on the
	// CDP-scoped WS topic, so a tile subscribes to one topic per CDP
	// instead of N per-DP topics.
	EventTypeCustomDataPointStateChanged EventType = "custom_data_point.state_changed"
	EventTypeDeviceCreated               EventType = "device.created"
	EventTypeDeviceReleased              EventType = "device.released"
	EventTypeDeviceRemoved               EventType = "device.removed"
	// EventTypeDeviceReplaced fires when the CCU replaced one paired device
	// by another; the removal and the creation fire as well, this event
	// joins the two.
	EventTypeDeviceReplaced EventType = "device.replaced"
	// EventTypeDeviceReadded fires when a paired device was paired again.
	EventTypeDeviceReadded EventType = "device.readded"
	// EventTypeDeviceMetadataChanged fires when an operator renames a
	// device/channel or changes its room/function assignment. It carries no
	// per-field detail — consumers re-derive the current name/room/function
	// from the live model — because every subscriber's response is the same
	// regardless of which field changed: re-materialise the device's
	// north-bound footprint (MQTT HA-discovery name/suggested_area, Matter
	// NodeLabel).
	EventTypeDeviceMetadataChanged EventType = "device.metadata_changed"
	// EventTypeDeviceFirmwareChanged fires when a device's firmware record
	// changes in the model: the installed version (an update completed, or
	// the CCU reports a different version than the one the model held), the
	// available version, or the update lifecycle state.
	EventTypeDeviceFirmwareChanged EventType = "device.firmware_changed"
	// EventTypeDeviceRefreshed fires when a device's VALUES data was
	// observed from the CCU — a pushed event or a targeted read, changed
	// or not, never the bulk reseed — throttled to one event per device per short window. It is the
	// live signal behind the device-level "last refreshed" time; the exact
	// aggregate is [Device.LastRefreshed] on the model.
	EventTypeDeviceRefreshed            EventType = "device.refreshed"
	EventTypeDeviceTrigger              EventType = "device.trigger"
	EventTypeLinkPeerChanged            EventType = "link.peer_changed"
	EventTypeConnectionLost             EventType = "connection.lost"
	EventTypeCircuitBreakerStateChanged EventType = "client.circuit_breaker_state_changed"
	EventTypePingPongMismatch           EventType = "client.pingpong_mismatch"
	EventTypeRequestCoalesced           EventType = "client.request_coalesced"
	EventTypeRecoveryStarted            EventType = "recovery.started"
	EventTypeRecoveryStageChanged       EventType = "recovery.stage_changed"
	EventTypeRecoveryCompleted          EventType = "recovery.completed"
	EventTypeRecoveryFailed             EventType = "recovery.failed"
	EventTypeProgramExecuted            EventType = "hub.program_executed"
	EventTypeProgramChanged             EventType = "hub.program_changed"
	EventTypeSysvarChanged              EventType = "hub.sysvar_changed"
	// EventTypeHubChannelsAssigned fires when the device-association pass
	// (assignHubChannels) changes which physical device one or more system
	// variables / programs are linked to. North-bound adapters re-publish the
	// affected hub-entity discovery so the linked entities move to the correct
	// device card.
	EventTypeHubChannelsAssigned EventType = "hub.channels_assigned"
	EventTypeInstallModeChanged  EventType = "hub.install_mode_changed"
	EventTypeSystemStatusChanged EventType = "system.status_changed"
	EventTypeAlarmMessage        EventType = "hub.alarm_message"
	EventTypeServiceMessage      EventType = "hub.service_message"
	EventTypeConnectivityChanged EventType = "connectivity.changed"
	EventTypeDriftCorrected      EventType = "reconciliation.drift_corrected"
	// EventTypeIncidentRecorded fires after a reliability incident
	// (circuit-breaker trip, ping/pong mismatch, retry-exhausted, …) has
	// been persisted. It mirrors the recorded [IncidentRecordedEvent] onto
	// the central event bus so north-bound consumers (the webhook bridge)
	// see incidents alongside datapoint and system-status events.
	EventTypeIncidentRecorded EventType = "incident.recorded"
	// EventTypeDataRefreshTriggered fires just before a background scheduler job
	// starts its refresh pass. Closes C-SCHED-2.
	EventTypeDataRefreshTriggered EventType = "scheduler.refresh_triggered"
	// EventTypeDataRefreshCompleted fires when a background scheduler job
	// finishes its refresh pass (success or failure). Closes C-SCHED-2.
	EventTypeDataRefreshCompleted EventType = "scheduler.refresh_completed"

	// EventTypeDataFetchCompleted fires when a single data-fetch phase
	// (e.g. VALUES paramset load for one interface) completes. Finer
	// grained than DataRefreshCompleted (which is scheduler-job scoped).
	EventTypeDataFetchCompleted EventType = "data.fetch_completed"

	// EventTypeRPCParameterReceived is the type of the raw-wire-value trace
	// for a CCU callback parameter, meant to precede the value's write to
	// the data-point cache. Its only publisher, EventCoordinator's
	// PublishBackendParameterEvent, has no production caller, so nothing
	// emits it at runtime, and it has no subscriber (declared in the
	// subscriber-coverage guard).
	EventTypeRPCParameterReceived EventType = "rpc.parameter_received"

	// EventTypeDeviceLifecycle is the unified device lifecycle event
	// covering CREATED, DELAYED, UPDATED, REMOVED, and
	// AVAILABILITY_CHANGED sub-types. Python uses a single event with an
	// event_type discriminator; Go adds DELAYED and AVAILABILITY_CHANGED
	// which have no standalone equivalent.
	EventTypeDeviceLifecycle EventType = "device.lifecycle"

	// EventTypeDataPointValueReceived fires when a raw DP value arrives
	// from a CCU callback, before cache write.
	EventTypeDataPointValueReceived EventType = "datapoint.value_received"

	// EventTypeConnectionHealthChanged fires when a connection transitions
	// between healthy and unhealthy.
	EventTypeConnectionHealthChanged EventType = "connection.health_changed"

	// EventTypeCacheInvalidated fires when a cache entry or entire cache
	// is cleared.
	EventTypeCacheInvalidated EventType = "cache.invalidated"

	// EventTypeRecoveryAttempted fires after each per-interface recovery
	// attempt (success or failure).
	EventTypeRecoveryAttempted EventType = "recovery.attempted"

	// EventTypeWeekProfileChanged fires when a week-profile schedule is
	// saved or loaded through [weekprofile.Profile.publish]. The
	// north-bound schedule state travels through the profile's OnChange
	// callbacks; nothing consumes this bus event (declared in the
	// subscriber-coverage guard).
	EventTypeWeekProfileChanged EventType = "weekprofile.changed"

	// EventTypeCentralSouthboundReady fires once a central's southbound
	// bring-up (hub load → device/interface load → callbacks) has completed
	// against a ready CCU. North-bound adapters subscribe to it to publish
	// that central's device snapshot — the per-central counterpart to the
	// one-shot boot snapshot, needed because the bring-up is gated behind
	// CCU readiness and therefore completes asynchronously, per central.
	EventTypeCentralSouthboundReady EventType = "central.southbound_ready"

	// EventTypeCentralReadinessChanged fires each time a central advances
	// through its readiness-gated southbound bring-up (waiting_for_ccu →
	// loading_hub → loading_devices → ready). North-bound adapters subscribe
	// to reflect bring-up progress live, distinguishing "still initializing"
	// from "offline".
	EventTypeCentralReadinessChanged EventType = "central.readiness_changed"

	// EventTypeCentralFeaturesChanged fires when the set of features a
	// central offers changes: its first bring-up resolved the system, or a
	// credential's scopes changed. North-bound surfaces re-read the central's
	// features to show or hide what it can do.
	EventTypeCentralFeaturesChanged EventType = "central.features_changed"

	// EventTypeCentralLivenessProbed fires after every poll of a central's
	// liveness marker (the CCU's boot marker, an openccu-lite box's health
	// read), changed or not: the hub plane's reachability gate re-folds on
	// every tick, and the diagnosis recorder reads the outcome.
	EventTypeCentralLivenessProbed EventType = "central.liveness_probed"

	// EventTypeDiagnosisChanged fires when a diagnosis of a central opens,
	// changes its code or placeholders, or clears (ADR 0098).
	EventTypeDiagnosisChanged EventType = "diagnosis.changed"
)

// ---------- Central / clients ----------

// CentralStateChangedEvent fires when the central state machine
// transitions.
type CentralStateChangedEvent struct {
	Base
	CentralName string
	From        hmenum.CentralState
	To          hmenum.CentralState
	Reason      hmenum.FailureReason
}

// Type implements Event.
func (CentralStateChangedEvent) Type() EventType { return EventTypeCentralStateChanged }

// CentralReadinessChangedEvent fires when a central's readiness-gated
// southbound bring-up advances to a new phase (or its per-interface device
// load counts change). North-bound adapters use it to surface bring-up
// progress live.
type CentralReadinessChangedEvent struct {
	Base
	CentralName      string
	Phase            hmenum.ReadinessPhase
	InterfacesLoaded int
	InterfacesTotal  int
}

// Type implements Event.
func (CentralReadinessChangedEvent) Type() EventType { return EventTypeCentralReadinessChanged }

// CentralFeaturesChangedEvent fires when a central's feature set changes.
// It carries no copy of the set: subscribers read the central's current
// features, so a late reader can never act on a stale snapshot.
type CentralFeaturesChangedEvent struct {
	Base
	CentralName string
}

// Type implements Event.
func (CentralFeaturesChangedEvent) Type() EventType { return EventTypeCentralFeaturesChanged }

// CentralSouthboundReadyEvent fires once a central's southbound bring-up has
// completed against a ready CCU (names loaded with devices). North-bound
// adapters publish that central's snapshot in response.
type CentralSouthboundReadyEvent struct {
	Base
	CentralName string
}

// Type implements Event.
func (CentralSouthboundReadyEvent) Type() EventType { return EventTypeCentralSouthboundReady }

// CentralLivenessProbedEvent carries the outcome of one poll of a
// central's liveness marker. It is published on every poll, so a consumer
// that folds a run of outcomes (the hub plane's gate counts consecutive
// failures to get an answer) sees every one.
type CentralLivenessProbedEvent struct {
	Base
	CentralName string
	Outcome     hmenum.LivenessOutcome
}

// Type implements Event.
func (CentralLivenessProbedEvent) Type() EventType { return EventTypeCentralLivenessProbed }

// DiagnosisState is the lifecycle state of a [Diagnosis].
type DiagnosisState string

// DiagnosisState values.
const (
	// DiagnosisOpen: the condition holds.
	DiagnosisOpen DiagnosisState = "open"
	// DiagnosisCleared: the condition no longer holds; a cleared
	// diagnosis is broadcast once and is not part of the open set.
	DiagnosisCleared DiagnosisState = "cleared"
)

// DiagnosisScope says what a diagnosis is about. CentralName is always
// set; InterfaceID and Device narrow it when the code is about one
// interface or one device.
type DiagnosisScope struct {
	CentralName string
	InterfaceID string
	Device      string
}

// Diagnosis is a condition with a lifecycle (ADR 0098 point 2), keyed by
// (central, kind, scope), with at most one primary code per key. Code,
// Parent, Severity, Responsibility, Shared and Likely come from the
// shared diagnosis catalogue; a producer supplies the code and the
// placeholders, never a text.
type Diagnosis struct {
	Key  string
	Code string
	// Parent is the ancestor chain of Code, nearest first; a consumer that
	// does not know Code falls back to the nearest ancestor it knows.
	Parent         []string
	Kind           string
	Severity       string
	Responsibility string
	Shared         []string
	Likely         bool
	Scope          DiagnosisScope
	// Placeholders holds the values of the placeholders the catalogue
	// declares for Code; a value the producer could not determine is
	// absent.
	Placeholders map[string]string
	// ReportID names the report that proves the diagnosis; empty until
	// reports exist.
	ReportID string
	State    DiagnosisState
	// Since is when the condition opened with this code.
	Since time.Time
}

// DiagnosisChangedEvent fires when a diagnosis opens, changes, or clears.
// A consumer reconciles against the open set (REST) rather than relying
// on having seen every change.
type DiagnosisChangedEvent struct {
	Base
	Diagnosis Diagnosis
}

// Type implements Event.
func (DiagnosisChangedEvent) Type() EventType { return EventTypeDiagnosisChanged }

// ClientStateChangedEvent fires when a client's state machine transitions.
type ClientStateChangedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Interface   hmenum.Interface
	From        hmenum.ClientState
	To          hmenum.ClientState
	Reason      hmenum.FailureReason
}

// Type implements Event.
func (ClientStateChangedEvent) Type() EventType { return EventTypeClientStateChanged }

// CircuitBreakerStateChangedEvent fires on breaker open/close transitions.
type CircuitBreakerStateChangedEvent struct {
	Base
	CentralName string
	InterfaceID string
	From        hmenum.CircuitState
	To          hmenum.CircuitState
}

// Type implements Event.
func (CircuitBreakerStateChangedEvent) Type() EventType { return EventTypeCircuitBreakerStateChanged }

// ConnectionLostEvent fires the moment a client detects a lost connection.
type ConnectionLostEvent struct {
	Base
	CentralName string
	InterfaceID string
	Reason      hmenum.FailureReason
}

// Type implements Event.
func (ConnectionLostEvent) Type() EventType { return EventTypeConnectionLost }

// RequestCoalescedEvent fires when a concurrent RPC request is folded into an
// already-in-flight call.
type RequestCoalescedEvent struct {
	Base
	CentralName string
	InterfaceID string
	// Key is the coalesce key (typically "method:arg-fingerprint").
	Key string
	// Waiters is the number of additional callers piggy-backing on the
	// in-flight request when the coalescer matched.
	Waiters int
}

// Type implements Event.
func (RequestCoalescedEvent) Type() EventType { return EventTypeRequestCoalesced }

// PingPongMismatchEvent fires when ping/pong reconciliation fails.
type PingPongMismatchEvent struct {
	Base
	CentralName  string
	InterfaceID  string
	MismatchType hmenum.PingPongMismatchType
	PendingCount int
	UnknownCount int
}

// Type implements Event.
func (PingPongMismatchEvent) Type() EventType { return EventTypePingPongMismatch }

// ---------- Data points ----------

// DataPointValueChangedEvent fires when a data-point value update lands
// in the cache.
type DataPointValueChangedEvent struct {
	Base
	Key      hmtypes.DataPointKey
	OldValue hmtypes.ParamValue
	NewValue hmtypes.ParamValue
}

// Type implements Event.
func (DataPointValueChangedEvent) Type() EventType { return EventTypeDataPointValueChanged }

// DataPointOptimisticRolledBackEvent fires when an optimistic update is
// reverted.
type DataPointOptimisticRolledBackEvent struct {
	Base
	Key     hmtypes.DataPointKey
	Reason  hmenum.RollbackReason
	Sent    hmtypes.ParamValue
	Present hmtypes.ParamValue
}

// Type implements Event.
func (DataPointOptimisticRolledBackEvent) Type() EventType {
	return EventTypeDataPointOptimisticRolled
}

// DataPointOptimisticSettledEvent fires when a CCU event settles one
// pending optimistic send of a data point. Matched is true when the event
// carried the sent value, false when the CCU reported another one. A send
// that no event settles ends in a [DataPointOptimisticRolledBackEvent].
type DataPointOptimisticSettledEvent struct {
	Base
	Key     hmtypes.DataPointKey
	Matched bool
}

// Type implements Event.
func (DataPointOptimisticSettledEvent) Type() EventType {
	return EventTypeDataPointOptimisticSettled
}

// ---------- Devices ----------

// DeviceCreatedEvent fires when the registry observes a new device.
type DeviceCreatedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Address     string
	Model       string
	Source      hmenum.SourceOfDeviceCreation
}

// Type implements Event.
func (DeviceCreatedEvent) Type() EventType { return EventTypeDeviceCreated }

// DeviceReleasedEvent fires when an operator finishes the onboarding
// wizard and the device may reach the ecosystems.
//
// It exists because releasing is the only moment a fully-built, already
// materialised device becomes publishable. Nothing on the wire changes,
// so no value event carries it, and the device was created long before —
// without this the MQTT discovery, the Matter endpoint set and the
// outbound webhook would keep withholding it until a daemon restart.
type DeviceReleasedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Address     string
}

// Type implements Event.
func (DeviceReleasedEvent) Type() EventType { return EventTypeDeviceReleased }

// DeviceRefreshedEvent fires when at least one VALUES data point of a
// device recorded a fresh observation from the CCU (its RefreshedAt
// moved) — whether the observation came in as a pushed event or through
// an active read, and whether or not the value changed.
//
// The device pipeline publishes it through a per-device throttle, so a
// burst of observations (a paramset read filling every parameter of a
// channel at once) collapses into one event; RefreshedAt carries the
// observation time of the event that opened the window, not the last
// one in it. Consumers that need the exact latest time read
// [Device.LastRefreshed] from the model — this event only tells them it
// moved.
type DeviceRefreshedEvent struct {
	Base
	CentralName   string
	InterfaceID   string
	DeviceAddress string
	// RefreshedAt is the observation timestamp that triggered the event.
	RefreshedAt time.Time
}

// Type implements Event.
func (DeviceRefreshedEvent) Type() EventType { return EventTypeDeviceRefreshed }

// DeviceRemovedEvent fires when the CCU reports a device deletion.
type DeviceRemovedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Address     string
	// ModelTeardown marks a removal that drops the device from the in-memory
	// model without the operator having asked for that device to go: the
	// cache-clear re-init tears the whole model down and immediately re-pulls
	// it from the CCU.
	//
	// It exists because the consumers of this event fall into two groups that
	// want opposite things. The north-bound planes — MQTT retraction, the
	// WebSocket device-lifecycle push, the Matter bridge, the alarm and
	// security indexes — must react either way: a device the CCU no longer
	// reports has to disappear from them, and a teardown is the only moment
	// they learn it. (The MQTT plane defers its retraction until the
	// reloaded model is complete, reading that from the central rather than
	// from this flag, and then retracts only what the model no longer
	// declares.) The persistent VALUES/MASTER cache evictors must not:
	// a scoped cache clear (ADR 0042) already deleted exactly the rows the
	// operator asked for, and evicting on the teardown would drop every other
	// device's cache with it.
	//
	// Suppressing the event entirely for a teardown — the obvious shortcut —
	// silences the first group to protect the second, and a device genuinely
	// gone from the CCU then lingers on every north-bound plane until the
	// next daemon boot.
	ModelTeardown bool
}

// Type implements Event.
func (DeviceRemovedEvent) Type() EventType { return EventTypeDeviceRemoved }

// DeviceReplacedEvent fires when the CCU replaced the device at OldAddress
// by the one at NewAddress, after the model took the replacement in. The
// removal of the old device and the creation of the new one fire on their
// own; only this event says that the two are one replacement, which is
// what a north-bound plane that keyed the old device needs to explain why
// another device now stands in its place.
type DeviceReplacedEvent struct {
	Base
	CentralName string
	InterfaceID string
	OldAddress  string
	NewAddress  string
	// OldModel and NewModel are the device types; the CCU approves a
	// replacement by a compatible device of another type.
	OldModel string
	NewModel string
}

// Type implements Event.
func (DeviceReplacedEvent) Type() EventType { return EventTypeDeviceReplaced }

// DeviceReaddedEvent fires when the CCU reports that a paired device was
// paired again (install mode on a device it already knew). The device
// keeps its address; its descriptions are read again.
type DeviceReaddedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Address     string
}

// Type implements Event.
func (DeviceReaddedEvent) Type() EventType { return EventTypeDeviceReadded }

// DeviceMetadataChangedEvent fires when a device or channel is renamed, or
// its room/function assignment changes. Address is always the device
// address (never a channel address) — a channel-level change still
// republishes the whole device, because MQTT/Matter materialise a device's
// name/area as one unit.
type DeviceMetadataChangedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Address     string
}

// Type implements Event.
func (DeviceMetadataChangedEvent) Type() EventType { return EventTypeDeviceMetadataChanged }

// FirmwareRecord is a device's firmware as the model holds it: the
// installed version, the version the CCU offers, whether the device can be
// updated at all, and the update lifecycle state.
type FirmwareRecord struct {
	Current     string
	Available   string
	Updatable   bool
	UpdateState hmenum.DeviceFirmwareState
}

// DeviceFirmwareChangedEvent fires when a device's firmware record changes
// in the model ([EventTypeDeviceFirmwareChanged]); Previous and Current are
// the record before and after. A WebSocket client's update entity follows
// every change of it; the planes that state only the installed version — the
// Matter bridge serves it as a bridged device's SoftwareVersionString — react
// when [DeviceFirmwareChangedEvent.InstalledChanged].
type DeviceFirmwareChangedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Address     string
	Previous    FirmwareRecord
	Current     FirmwareRecord
}

// InstalledChanged reports whether the installed version moved, the one
// part of the record a bridged device states.
func (e DeviceFirmwareChangedEvent) InstalledChanged() bool {
	return e.Previous.Current != e.Current.Current
}

// Type implements Event.
func (DeviceFirmwareChangedEvent) Type() EventType { return EventTypeDeviceFirmwareChanged }

// HubChannelsAssignedEvent fires when the device-association pass changes the
// device link of at least one system variable or program on a central (a
// variable whose name carries a device/channel identifier is associated with,
// or detached from, that device). It carries no per-entity detail: consumers
// re-derive the current links from the hub model. See assignHubChannels.
type HubChannelsAssignedEvent struct {
	Base
	CentralName string
}

// Type implements Event.
func (HubChannelsAssignedEvent) Type() EventType { return EventTypeHubChannelsAssigned }

// DeviceTriggerEvent fires for non-state device events (keypress,
// impulse, error).
type DeviceTriggerEvent struct {
	Base
	CentralName   string
	InterfaceID   string
	DeviceAddress string
	ChannelNo     int
	EventType_    hmenum.DeviceTriggerEventType //nolint:revive // field shadow avoided; trailing underscore is intentional
	Parameter     string
	Value         hmtypes.ParamValue
}

// Type implements Event.
func (DeviceTriggerEvent) Type() EventType { return EventTypeDeviceTrigger }

// LinkPeerChangedEvent fires when a device's link peers change.
type LinkPeerChangedEvent struct {
	Base
	CentralName string
	Address     string
	Peers       []string
}

// Type implements Event.
func (LinkPeerChangedEvent) Type() EventType { return EventTypeLinkPeerChanged }

// ---------- Recovery ----------

// RecoveryStartedEvent fires when an interface's connection starts a
// recovery attempt.
type RecoveryStartedEvent struct {
	Base
	CentralName string
	InterfaceID string
}

// Type implements Event.
func (RecoveryStartedEvent) Type() EventType { return EventTypeRecoveryStarted }

// RecoveryStageChangedEvent fires on every stage transition during
// recovery.
type RecoveryStageChangedEvent struct {
	Base
	CentralName string
	InterfaceID string
	From        hmenum.RecoveryStage
	To          hmenum.RecoveryStage
	// DurationInOldStageMs is the wall-clock time spent in From before the
	// transition. Non-negative; 0 for the first transition from Idle.
	DurationInOldStageMs int64
}

// Type implements Event.
func (RecoveryStageChangedEvent) Type() EventType { return EventTypeRecoveryStageChanged }

// DataPointSourceChangedEvent fires when a wire data point's
// lifecycle source token transitions between unobserved / cache /
// live / stale without (necessarily) a value change. The event
// bridge subscribes and re-emits the current value on both the WS
// and the MQTT plane (envelope kind "refresh") so downstream
// consumers get a "freshness flipped" signal even when the value
// itself stayed the same. See ADR 0019.
type DataPointSourceChangedEvent struct {
	Base
	CentralName    string
	InterfaceID    string
	ChannelAddress string
	// ParamsetKey identifies the paramset the data point lives in
	// (VALUES / MASTER). Consumers republishing the DP's topic route
	// visibility checks and bucket selection by it; an empty value is
	// treated as VALUES for events from producers predating the field.
	ParamsetKey hmenum.ParamsetKey
	Parameter   string
	OldSource   hmenum.ValueSource
	NewSource   hmenum.ValueSource
	// Value is the current data-point value at the moment the
	// transition fired. Consumers that need to republish a topic
	// without a separate fetch read it from here.
	Value any
}

// Type implements Event.
func (DataPointSourceChangedEvent) Type() EventType { return EventTypeDataPointSourceChanged }

// RecoveryCompletedEvent fires once a recovery attempt finishes.
type RecoveryCompletedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Result      hmenum.RecoveryResult
	Duration    int // milliseconds
}

// Type implements Event.
func (RecoveryCompletedEvent) Type() EventType { return EventTypeRecoveryCompleted }

// RecoveryFailedEvent fires when recovery exhausts retries.
type RecoveryFailedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Reason      hmenum.FailureReason
	Attempts    int
	// TotalDurationMs is the wall-clock time spent in the failed
	// recovery attempt, mirroring Python's `total_duration_ms`.
	TotalDurationMs int64
	// LastStageReached is the recovery stage in flight when
	// the failure was recorded; matches Python's `last_stage_reached`.
	LastStageReached hmenum.RecoveryStage
	// RequiresManualIntervention is true when recovery is exhausted
	// and the operator must intervene (Reason == FailureReasonExhausted).
	RequiresManualIntervention bool
}

// Type implements Event.
func (RecoveryFailedEvent) Type() EventType { return EventTypeRecoveryFailed }

// ---------- Health / hub ----------

// ProgramExecutedEvent fires when a CCU program runs.
type ProgramExecutedEvent struct {
	Base
	CentralName string
	ProgramID   string
	Trigger     hmenum.ProgramTrigger
	Success     bool
	// Source names the surface that asked for the run — the
	// request-context operation stamped by the ingress (e.g.
	// "mqtt:program-trigger", "rest:program-execute"). Empty when the
	// execution path carried no request context. Without it every
	// daemon route reports the same generic trigger tag and a
	// program-ran-twice report cannot be attributed to a surface.
	Source string
}

// Type implements Event.
func (ProgramExecutedEvent) Type() EventType { return EventTypeProgramExecuted }

// ProgramChangedEvent fires when a CCU program's activity flag changes —
// the operator toggled it in the CCU WebUI, or a north-bound client wrote
// it. A CCU program is two controls: the activity flag decides whether it
// reacts at all, and the execution runs it once. A deactivated program
// refuses the execution, so a consumer offering "run now" has to learn
// about the transition to render that control unavailable.
//
// Distinct from [ProgramExecutedEvent], which reports a run.
type ProgramChangedEvent struct {
	Base
	CentralName string
	ProgramID   string
	Active      bool
}

// Type implements Event.
func (ProgramChangedEvent) Type() EventType { return EventTypeProgramChanged }

// SysvarChangedEvent fires when a sysvar's value changes.
type SysvarChangedEvent struct {
	Base
	CentralName string
	Name        string
	OldValue    hmtypes.ParamValue
	NewValue    hmtypes.ParamValue
	ValueType   hmenum.HubValueType
}

// Type implements Event.
func (SysvarChangedEvent) Type() EventType { return EventTypeSysvarChanged }

// InstallModeChangedEvent fires when CCU install mode toggles. The
// install-mode data points are per-interface (HmIP-RF, BidCos-RF), so
// InterfaceID identifies which interface's countdown changed.
type InstallModeChangedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Enabled     bool
	RemainingS  int
}

// Type implements Event.
func (InstallModeChangedEvent) Type() EventType { return EventTypeInstallModeChanged }

// WeekProfileChangedEvent fires when a week-profile schedule is published
// (via Load or Save on a [weekprofile.Profile]). The north-bound schedule
// state travels through the profile's OnChange callbacks; nothing consumes
// this bus event (declared in the subscriber-coverage guard).
type WeekProfileChangedEvent struct {
	Base
	// CentralName scopes the event to the originating central.
	CentralName string
	// ChannelAddress is the channel the profile is attached to.
	ChannelAddress string
	// ProfileKey is the active profile key ("P1".."P6", or "" for non-climate).
	ProfileKey string
}

// Type implements Event.
func (WeekProfileChangedEvent) Type() EventType { return EventTypeWeekProfileChanged }

// SystemStatusChangedEvent carries a coarse-grained system status flip (e.g.
// DEGRADED→RUNNING via central, or metrics flapping).
//
// North-bound adapters (REST /status, WS system.status, MQTT system topic)
// consume the extended payload to render per-interface health.
type SystemStatusChangedEvent struct {
	Base
	CentralName string
	Component   string
	Healthy     bool
	Reason      string

	// InterfaceID is the CCU interface that triggered the status
	// change, when the event is interface-scoped (RPC error, ping-pong
	// mismatch, callback timeout). Empty for central-wide events.
	InterfaceID string

	// ErrorCode carries the CCU-side error class when the event
	// originates from an `error()` RPC callback. Mirrors the
	// `error_code` field
	// `central/rpc_server.py:265`.
	ErrorCode int

	// FailureReason is the categorised failure when the central
	// reports a non-healthy state. Empty when [Healthy] is true.
	FailureReason hmenum.FailureReason

	// CentralState is the post-transition central-state when the event is
	// central-state-scoped.
	CentralState hmenum.CentralState

	// ConnectionState is the post-transition connection-state when
	// the event reflects a transport health change. Free-form
	// string ("up", "down", "degraded") to avoid premature enum
	// commitment.
	ConnectionState string

	// ClientState is the post-transition client-state when an
	// interface client transitioned (one of the
	// [hmenum.ClientState] values).
	ClientState hmenum.ClientState

	// CallbackState reflects the inbound-callback-channel health
	// ("alive", "stale", "missing"). Free-form string.
	CallbackState string

	// DegradedInterfaces lists the interface IDs currently degraded.
	// Empty when no interfaces are in a degraded state.
	DegradedInterfaces []string

	// DegradedInterfaceReasons maps each degraded interface ID to the
	// failure reason that caused the degradation. It is a superset of
	// [DegradedInterfaces]: every key in this map is also present in
	// [DegradedInterfaces]. Populated by [Unit.EvaluateCentralState]
	// when the state machine carries per-interface failure information.
	DegradedInterfaceReasons map[string]hmenum.FailureReason

	// Issues carries structured diagnostic markers (ping-pong,
	// init failures, paramset-fetch errors). Each entry is an
	// opaque code; consumers translate to user-facing strings via
	// the i18n catalogue.
	Issues []string
}

// Type implements Event.
func (SystemStatusChangedEvent) Type() EventType { return EventTypeSystemStatusChanged }

// IncidentRecordedEvent fires after a reliability incident has been
// persisted into the incident store. It carries the same fields as the
// reliability-layer incident record so north-bound consumers can render or
// forward the incident without reaching back into the store. CentralName is
// the multi-CCU scoping dimension and is always set.
type IncidentRecordedEvent struct {
	Base
	CentralName string
	InterfaceID string
	// IncidentType is the incident classification. It is deliberately not
	// named Type to avoid colliding with the Type() Event-interface method.
	IncidentType hmenum.IncidentType
	Severity     hmenum.IncidentSeverity
	Message      string
	Details      string
}

// Type implements Event.
func (IncidentRecordedEvent) Type() EventType { return EventTypeIncidentRecorded }

// ConnectivityChangedEvent fires whenever per-interface reachability
// flips. The reconciliation job is its only producer: it emits one for
// every interface whose state has drifted from the cached value —
// including one with Reachable=false for an interface that has
// disappeared from the CCU's interface list.
//
// The CCU offers no per-interface reachability callback, so this plane
// is poll-bound by design: a radio interface that drops is reported at
// the next reconcile pass, not on the push path. Consumers that gate a
// safety decision on reachability (the alarm domain's central-loss
// policy) inherit that latency.
type ConnectivityChangedEvent struct {
	Base
	CentralName string
	InterfaceID string
	Reachable   bool
	// LatencyMs is the round-trip latency observed during the probe that
	// triggered this event, in milliseconds. Zero when no probe measured
	// latency — e.g. an interface that vanished from the CCU's list.
	LatencyMs float64
	// Unconfirmed marks a reachability the daemon derived from its own
	// view instead of from the CCU's interface list: while a central is
	// not operational the probe cannot run at all, so every interface is
	// reported unreachable because nothing can confirm it — not because
	// the CCU said so.
	//
	// Diagnostic surfaces (MQTT, REST, WebSocket) render it like any
	// other unreachable state; that honesty is the point. Consumers that
	// escalate physically on reachability — the alarm domain's
	// central-loss policy — must ignore it, or a routine CCU reboot
	// sounds the siren on a zone configured to trigger and writes a fault
	// to every armed zone's journal on the default policy.
	Unconfirmed bool
}

// Type implements Event.
func (ConnectivityChangedEvent) Type() EventType { return EventTypeConnectivityChanged }

// DriftCorrectedEvent fires when the reconciliation job observes that
// a cached state diverged from the CCU's reported state and applied
// a correction. Useful for diagnosing stuck push callbacks.
type DriftCorrectedEvent struct {
	Base
	CentralName string
	Component   string // "connectivity" | "system_health" | …
	Detail      string
}

// Type implements Event.
func (DriftCorrectedEvent) Type() EventType { return EventTypeDriftCorrected }

// DataFetchCompletedEvent fires when a single data-fetch phase for one
// interface completes (success or failure). Finer-grained than
// DataRefreshCompletedEvent which is scoped to the entire scheduler job.
type DataFetchCompletedEvent struct {
	Base
	CentralName string
	// InterfaceID is the CCU interface whose data was fetched.
	InterfaceID string
	// Operation names the fetch step (e.g. "values", "paramset_description").
	Operation string
	// Count is the number of data points successfully fetched.
	Count int
	// Success is false when the operation returned an error.
	Success bool
}

// Type implements Event.
func (DataFetchCompletedEvent) Type() EventType { return EventTypeDataFetchCompleted }

// RPCParameterReceivedEvent carries a raw RPC parameter value from a CCU push
// callback, as it would be seen before the write to the data-point cache. It
// is a diagnostic wire trace with no subscriber (declared in the
// subscriber-coverage guard), and its only publisher
// (EventCoordinator.PublishBackendParameterEvent) has no production caller,
// so it is not emitted at runtime. The coerced value change travels as
// [DataPointValueChangedEvent].
type RPCParameterReceivedEvent struct {
	Base
	CentralName    string
	InterfaceID    string
	ChannelAddress string
	Parameter      string
	// RawValue is the raw string representation of the wire value
	// before type conversion. Using string avoids carrying the
	// XML-RPC sum type into the pkg layer.
	RawValue string
}

// Type implements Event.
func (RPCParameterReceivedEvent) Type() EventType { return EventTypeRPCParameterReceived }

// DeviceLifecycleEvent is the unified device lifecycle event covering
// CREATED, DELAYED, UPDATED, REMOVED, and AVAILABILITY_CHANGED
// sub-types. Python uses a single event with an event_type
// discriminator; this type gives Go callers one place to subscribe to
// all device lifecycle changes.
type DeviceLifecycleEvent struct {
	Base
	CentralName string
	InterfaceID string
	Address     string
	// Subtype names the kind of lifecycle transition.
	Subtype hmenum.DeviceLifecycleSubtype
	// Available is populated for AVAILABILITY_CHANGED events.
	Available bool
	// Cause is populated for AVAILABILITY_CHANGED events: what moved the
	// availability.
	Cause hmenum.AvailabilityCause
	// Model is populated for CREATED and UPDATED events.
	Model string
	// Source is populated for CREATED events.
	Source hmenum.SourceOfDeviceCreation
}

// Type implements Event.
func (DeviceLifecycleEvent) Type() EventType { return EventTypeDeviceLifecycle }

// DataRefreshTriggeredEvent fires just before a background scheduler job
// begins its data-refresh pass. It is a diagnostic trace with no subscriber
// (declared in the subscriber-coverage guard); the completion event carries
// the result.
type DataRefreshTriggeredEvent struct {
	Base
	CentralName string
	// JobName is the registered [scheduler.Job.Name]; serves as
	// openccu-loom's `refresh_type` discriminator (Python uses an enum).
	JobName string
	// InterfaceID is the interface scope for the refresh; empty for
	// hub-level (cross-interface) refresh jobs. Matches Python's
	// `interface_id` field which is the event key.
	InterfaceID string
	// Scheduled distinguishes scheduler-driven refreshes (true) from
	// manual force-refresh calls (false). Always true today: the
	// scheduler job publishers in internal/central/jobs.go are the only
	// publishers; the false path is reserved for a manual refresh trigger.
	Scheduled bool
}

// Type implements Event.
func (DataRefreshTriggeredEvent) Type() EventType { return EventTypeDataRefreshTriggered }

// DataRefreshCompletedEvent fires when a background scheduler job finishes a
// data-refresh pass.
type DataRefreshCompletedEvent struct {
	Base
	CentralName string
	// JobName is the registered [scheduler.Job.Name]; openccu-loom's
	// `refresh_type` discriminator.
	JobName string
	// InterfaceID is the interface scope for the refresh; empty for
	// hub-level refreshes.
	InterfaceID string
	// Duration is the wall-clock time the job took, in milliseconds
	// (matches Python's `duration_ms`).
	Duration int64
	// Success is false when the job returned an error.
	Success bool
	// ItemsRefreshed counts the items the job processed (e.g.,
	// device-descriptions fetched, paramsets persisted). Zero when the
	// publisher does not yet thread the count through; future
	// publishers should fill this for richer dashboards.
	ItemsRefreshed int
	// ErrorMessage carries the failure description on Success=false.
	// Empty on success.
	ErrorMessage string
}

// Type implements Event.
func (DataRefreshCompletedEvent) Type() EventType { return EventTypeDataRefreshCompleted }

// DataPointValueReceivedEvent fires when a raw data-point value arrives from
// a CCU callback, before it is written to the cache. The health wiring
// subscribes to it to record per-interface "last event received" activity
// for the UI.
type DataPointValueReceivedEvent struct {
	Base
	CentralName    string
	InterfaceID    string
	ChannelAddress string
	Parameter      string
	// Value is the already-coerced Go value; the raw string form
	// travels as [RPCParameterReceivedEvent].
	Value any
}

// Type implements Event.
func (DataPointValueReceivedEvent) Type() EventType { return EventTypeDataPointValueReceived }

// ConnectionHealthChangedEvent fires when the health status of a client
// connection changes (goes healthy or becomes unhealthy).
type ConnectionHealthChangedEvent struct {
	Base
	CentralName         string
	InterfaceID         string
	IsHealthy           bool
	FailureReason       hmenum.FailureReason
	ConsecutiveFailures int
}

// Type implements Event.
func (ConnectionHealthChangedEvent) Type() EventType { return EventTypeConnectionHealthChanged }

// CacheInvalidatedEvent fires when a cache is cleared or invalidated, either
// for a single device, a whole interface, or the entire daemon.
type CacheInvalidatedEvent struct {
	Base
	CentralName string
	CacheType   hmenum.CacheType
	Reason      hmenum.CacheInvalidationReason
	// Scope is the device address, interface ID, or empty string for a
	// full-cache invalidation.
	Scope           string
	EntriesAffected int
}

// Type implements Event.
func (CacheInvalidatedEvent) Type() EventType { return EventTypeCacheInvalidated }

// RecoveryAttemptedEvent fires after each connection-recovery attempt,
// whether it succeeded or failed, providing per-attempt diagnostics.
type RecoveryAttemptedEvent struct {
	Base
	CentralName   string
	InterfaceID   string
	AttemptNumber int
	MaxAttempts   int
	StageReached  hmenum.RecoveryStage
	Success       bool
	ErrorMessage  string
}

// Type implements Event.
func (RecoveryAttemptedEvent) Type() EventType { return EventTypeRecoveryAttempted }

// IntegrationIssue represents a structured diagnostic problem that requires
// operator attention (ping-pong mismatch, fetch failure, incomplete device
// data, paramset inconsistency). Carried in the Issues field of
// [SystemStatusChangedEvent].
type IntegrationIssue struct {
	// IssueType is the category of problem.
	IssueType hmenum.IntegrationIssueType
	// Severity indicates whether this is a warning or error.
	Severity hmenum.IntegrationIssueSeverity
	// InterfaceID is the CCU interface where the issue occurred.
	InterfaceID string
	// DeviceAddresses lists affected devices (non-empty for
	// IncompleteDeviceData and ParamsetInconsistency issues).
	DeviceAddresses []string
	// MissingParameters lists missing parameter names (non-empty for
	// ParamsetInconsistency issues).
	MissingParameters []string
	// MismatchCount is the ping-pong mismatch counter (PingPongMismatch only).
	MismatchCount int
}

// IssueID returns the canonical identifier that uniquely names this
// issue instance.
func (i IntegrationIssue) IssueID() string {
	return string(i.IssueType) + "_" + i.InterfaceID
}

// TranslationKey returns the i18n catalogue key for this issue type.
func (i IntegrationIssue) TranslationKey() string { return string(i.IssueType) }

// TranslationPlaceholders returns all key/value pairs that should be
// interpolated into the translated string for this issue. The map always
// contains "interface_id"; additional keys depend on the issue type: -
// "mismatch_count" for PingPongMismatch issues (when MismatchCount > 0). -
// "device_count" and "device_addresses" for IncompleteDeviceData and
// ParamsetInconsistency issues (when DeviceAddresses is non-empty). -
// "parameter_count" and "missing_parameters" for ParamsetInconsistency issues
// (when MissingParameters is non-empty).
func (i IntegrationIssue) TranslationPlaceholders() map[string]string {
	result := map[string]string{"interface_id": i.InterfaceID}
	if i.MismatchCount > 0 {
		result["mismatch_count"] = itoa(i.MismatchCount)
	}
	if len(i.DeviceAddresses) > 0 {
		result["device_count"] = itoa(len(i.DeviceAddresses))
		result["device_addresses"] = joinStrings(i.DeviceAddresses)
	}
	if len(i.MissingParameters) > 0 {
		result["parameter_count"] = itoa(len(i.MissingParameters))
		result["missing_parameters"] = joinStrings(i.MissingParameters)
	}
	return result
}
