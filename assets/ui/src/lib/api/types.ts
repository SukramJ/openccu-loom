// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// REST DTOs. Types that have a matching openapi.yaml schema are
// re-exported from types.generated.ts so the SPA tracks the contract
// automatically; the remaining hand-written definitions are the ones
// with no openapi schema at all (generic wrappers like Paginated, the
// SPA-internal normalized WS event shapes, and diagnostics/inbox/log
// surfaces not yet modelled in the spec).
import type { components } from "./types.generated";

export type DeviceFirmwareFileEntry = components["schemas"]["DeviceFirmwareFileEntry"];
export type DeviceFirmwareOffer = components["schemas"]["DeviceFirmwareOffer"];
export type DeviceFirmwareFileChange = components["schemas"]["DeviceFirmwareFileChange"];

// DeviceSummary re-exported from generated schema — openapi.yaml now
// carries every field the Go DTO emits (central, model_label, model_icon,
// update_available, has_sub_devices, master_pushes_config_pending,
// functions) with updatable / update_available / has_sub_devices /
// master_pushes_config_pending marked required to match the always-emitted
// Go json tags.
export type DeviceSummary = components["schemas"]["DeviceSummary"];

// ChannelSummary re-exported from generated schema — matches SPA usage.
// Generated adds: category, paramset_keys, room; those are additive and safe.
export type ChannelSummary = components["schemas"]["ChannelSummary"];

// CustomDPSummary re-exported from generated schema.
// Generated adds: state (live state snapshot). Additive, safe for SPA.
export type CustomDPSummary = components["schemas"]["CustomDPSummary"];

/** Wire-side lifecycle token for a data point. See ADR 0019. */
export type DataPointSource = "unobserved" | "cache" | "live" | "stale";

// DataPointSummary and UIHint re-exported from generated schema.
// Generated adds: category, data_point_type, usage — additive, safe.
export type DataPointSummary = components["schemas"]["DataPointSummary"];

/** Per-DP UI classification the daemon computes via `pkg/hmui.HintFor`. */
export type UIHint = NonNullable<
  components["schemas"]["DataPointSummary"]["ui_hint"]
>;

// DeviceDetail re-exported from generated schema. openapi.yaml now marks
// firmware / availability / channels required (the handler always emits
// them), so the generated members are non-optional and SPA callers can
// index detail.channels without a guard. firmware keeps the capitalized
// keys (Current/Available/Updatable/UpdateState) the Go DTO marshals from
// device.FirmwareInfo; availability uses the capitalized keys the Go DTO
// marshals from device.AvailabilityInfo (IsReachable/LastUpdated/...).
export type DeviceDetail = components["schemas"]["DeviceDetail"];
export type DeviceProjection = components["schemas"]["DeviceProjection"];
export type ProjectionPlane = components["schemas"]["ProjectionPlane"];
export type ProjectionEntry = components["schemas"]["ProjectionEntry"];
export type CommunicationTestResult =
  components["schemas"]["CommunicationTestResult"];
export type TeamCandidate = components["schemas"]["TeamCandidate"];

// RxMode re-exported from generated schema — the named flags decoded from a
// device's CCU RX_MODE bitmask. The `wakeup` / `lazy_config` bits mark a
// battery device that only applies pending configuration on its next wakeup.
export type RxMode = components["schemas"]["RxMode"];

// Paginated is generic — not generated (openapi-typescript generates per-endpoint
// response types, not a generic wrapper). Keep hand-written.
export type Paginated<T> = {
  items: T[];
  page: number;
  per_page: number;
  total: number;
};

/** Shape of the WS envelope the daemon publishes on /api/v1/events.
 *  Every named variant is produced by ws.ts normalizeEvent() from a real
 *  broadcast; the trailing catch-all carries the wire type and payload of
 *  everything the SPA consumes unnormalized. */
export type EventEnvelope =
  | { type: "data_point"; payload: DataPointChangedEvent }
  | { type: "custom_data_point"; payload: CustomDataPointStateEvent }
  | { type: "sysvar"; payload: SysvarChangedEvent }
  | { type: "device_availability"; payload: DeviceAvailabilityEvent }
  | { type: "device_refreshed"; payload: DeviceRefreshedEvent }
  | { type: string; payload: unknown };

// DataPointChangedEvent is the SPA's internal normalized shape produced by
// ws.ts normalizeEvent(). It differs from the wire's DataPointValueChangedPayload
// (channel_address vs. device_address+channel, fewer fields). Keep hand-written.
export type DataPointChangedEvent = {
  central: string;
  interface: string;
  channel_address: string;
  parameter: string;
  value: unknown;
  // Mirrors DataPointSummary.display_value / the WS wire payload's
  // display_value: `value` expressed in the reported unit. Present only
  // when the projection is non-trivial; absent means `value` already is
  // displayable. Carried through so a view seeded from REST and updated
  // from this event never shows the reading jump between a scaled and a
  // raw number for the same data point.
  display_value?: number;
};

/** Aggregated state snapshot for a Custom-DP. Emitted whenever a
 *  wire-DP on the CDP's channel changes — gives SPA tiles one
 *  subscription per CDP instead of one per slot. */
// CustomDataPointStateEvent is the SPA's normalized shape from ws.ts normalizeEvent().
// It differs from the wire's CustomDataPointStateChangedPayload in field set.
export type CustomDataPointStateEvent = {
  central: string;
  device_address: string;
  channel: number;
  name: string;
  kind?: string;
  state: Record<string, unknown>;
};

// DeviceAvailabilityEvent is the SPA's normalized shape from ws.ts
// normalizeEvent(), produced from the daemon's `device.availability_changed`
// broadcast (wire: DeviceAvailabilityChangedPayload). The wire payload also
// carries interface_id, which no SPA surface keys on.
export type DeviceAvailabilityEvent = {
  central: string;
  address: string;
  available: boolean;
};

// DeviceRefreshedEvent is the SPA's normalized shape from ws.ts
// normalizeEvent(), produced from the daemon's `device.refreshed` broadcast
// (wire: DeviceRefreshedPayload). `refreshed_at` is the RFC 3339 UTC
// observation time and is written straight into the device summary's
// `availability.LastRefreshed`, which uses the same wire form. The wire
// payload also carries interface_id, which no SPA surface keys on.
export type DeviceRefreshedEvent = {
  central: string;
  address: string;
  refreshed_at: string;
};

// SysvarChangedEvent is the SPA's normalized shape. The wire payload
// (SysvarChangedPayload) carries additional fields not needed in the SPA.
export type SysvarChangedEvent = {
  central: string;
  name: string;
  value: unknown;
  last_changed_at?: string;
};

// --- UI schema -----------------------------------------------------

export type UISchema = {
  channel: {
    address: string;
    number: number;
    type: string;
    label?: string;
    device_address: string;
  };
  groups?: UISchemaGroup[];
  parameter_order?: string[];
  parameters: UISchemaParameter[];
  visibility?: UISchemaVisibility[];
  cross_validations?: UISchemaCrossValidation[];
  profile?: UISchemaProfile;
  subset_groups?: UISchemaSubsetGroup[];
};

export type UISchemaGroup = {
  id: string;
  label: string;
  parameters: string[];
};

export type UISchemaParameter = {
  name: string;
  label?: string;
  help?: string;
  type: "BOOL" | "INTEGER" | "FLOAT" | "STRING" | "ENUM" | "ACTION" | string;
  unit?: string;
  min?: unknown;
  max?: unknown;
  default?: unknown;
  value_list?: UISchemaValueListEntry[];
  // `determine` (OPERATIONS bit 0x08) marks a parameter the device can
  // determine itself on demand; the MASTER editor renders a
  // "Determine" button for it. Omitted (falsey) when the bit is unset.
  operations: {
    read: boolean;
    write: boolean;
    event: boolean;
    determine?: boolean;
  };
  flags: { visible: boolean; internal: boolean; service: boolean };
  control?: string;
  value?: unknown;
  observed: boolean;
  modified_at?: string;
  group_id?: string;
  preset?: string;
  // LINK-paramset classification (only present for paramset=LINK).
  // The fields of aiohomematic-config's link_param_metadata: category,
  // SHORT/LONG/COMMON keypress group, level-as-percent hint, paired
  // TIME_BASE/TIME_FACTOR linking, and hidden-by-default flags for
  // advanced JT_/CT_/ACTION_TYPE parameters.
  category?:
    | "time"
    | "level"
    | "jump_target"
    | "condition"
    | "action"
    | "other"
    | string;
  keypress_group?: "short" | "long" | "common" | string;
  display_as_percent?: boolean;
  has_last_value?: boolean;
  hidden_by_default?: boolean;
  time_pair_id?: string;
  time_selector_type?: "timeOnOff" | "delay" | "rampOnOff" | string;
  time_presets?: UISchemaTimePreset[];
  presets?: UISchemaPreset[];
  // `value` expressed in the unit `unit` names, i.e. `value * multiplier`.
  // Present only when that projection is non-trivial; absent means `value`
  // already is the displayable number. Mirrors DataPointSummary.display_value
  // (see types.generated.ts) but is hand-written here because this endpoint
  // has no openapi.yaml schema. Never present for LINK paramset parameters —
  // those route through `display_as_percent` / ParameterLevelField instead.
  display_value?: number;
  // `value` -> display-unit conversion factor (`value * multiplier`).
  // Absent means 1 (no projection). See display_value above.
  multiplier?: number;
};

export type UISchemaPreset = {
  label: string;
  value: unknown;
};

export type UISchemaTimePreset = {
  base: number;
  factor: number;
  label: string;
};

export type UISchemaValueListEntry = {
  value: number;
  key: string;
  label?: string;
};

export type UISchemaVisibility = {
  show: string[];
  trigger: string;
  trigger_value: unknown;
};

export type UISchemaCrossValidation = {
  id: string;
  rule: string;
  param_a: string;
  param_b: string;
  applies_to_params: string[];
  error?: string;
};

export type UISchemaSubsetOption = {
  id: number;
  label: string;
  values: Record<string, unknown>;
};

export type UISchemaSubsetGroup = {
  id: string;
  label: string;
  member_params: string[];
  current_option_id?: number;
  options: UISchemaSubsetOption[];
};

export type UISchemaProfile = {
  receiver_type: string;
  // Sender channel type of the link — set only for LINK paramsets.
  // The profile selector uses it to trim its variant list to the
  // ones the CCU actually ships for this specific sender/receiver
  // pair.
  sender_type?: string;
  // ID of the profile whose constraints match the current values;
  // 0 or omitted means no preset matches (Expert mode). The SPA
  // pre-selects this entry on load.
  active_profile_id?: number;
  raw?: Record<string, unknown>;
};

// --- direct links (Direktverknüpfungen) --------------------------

// Link re-exported from generated schema — shapes match exactly.
export type Link = components["schemas"]["Link"];

// --- Schedules ----------------------------------------------------

// Schedule types re-exported from generated schema — shapes match.
export type ClimatePeriod = components["schemas"]["ClimatePeriod"];
export type ClimateWeekday = components["schemas"]["ClimateWeekday"];
export type ClimateProfile = components["schemas"]["ClimateProfile"];
export type SimpleScheduleEntry = components["schemas"]["SimpleScheduleEntry"];

// ClimateSchedule uses the generated Schedule shape — additive fields
// (active_profile_index) are safe to ignore in existing SPA callers.
export type ClimateSchedule = components["schemas"]["Schedule"];

// One row of the fleet-wide schedule overview (GET /schedules).
export type ScheduleDeviceSummary = components["schemas"]["ScheduleDeviceSummary"];

// BackupEntry re-exported from generated schema.
export type BackupEntry = components["schemas"]["BackupEntry"];
export type BackupRun = components["schemas"]["BackupRun"];
export type BackupStorageInfo = components["schemas"]["BackupStorageInfo"];

// SysvarEntry re-exported from the generated SysvarSummary. central is
// optional (Go json:"central,omitempty"); SysvarList.svelte builds its
// composite key as (sv.central ?? "") + "/" + sv.name.
export type SysvarEntry = components["schemas"]["SysvarSummary"];
export type SysvarUsage = components["schemas"]["SysvarUsage"];
// ProgramEntry re-exported from the generated ProgramSummary. central is
// optional (Go json:"central,omitempty"); ProgramList.svelte builds its
// composite key as (p.central ?? "") + "/" + p.id. Generated adds extra
// fields (unique_id, last_executed, ...) that SPA callers ignore.
export type ProgramEntry = components["schemas"]["ProgramSummary"];

export type AuditChange = {
  parameter: string;
  before?: unknown;
  after?: unknown;
};

// AuditEntry re-exported from generated schema — openapi.yaml now carries
// the central field (optional, derived best-effort from the device address).
// action is a plain string; AuditLog.svelte's actionLabel() resolves known
// tags via a lookup set, so no string union is needed.
export type AuditEntry = components["schemas"]["AuditEntry"];

// AlarmMessage re-exported from generated schema — openapi.yaml now carries
// the central field (optional, Go json:"central,omitempty"). MessageList.svelte
// builds its composite key as (a.central ?? "") + "/" + a.id.
export type AlarmMessage = components["schemas"]["AlarmMessage"];

// ServiceMessage re-exported from generated schema — openapi.yaml now carries
// the central field (optional, Go json:"central,omitempty") and marks quittable
// required (the Go DTO always emits it). MessageList.svelte builds its composite
// key as (s.central ?? "") + "/" + s.id.
export type ServiceMessage = components["schemas"]["ServiceMessage"];
export type HubDataPoints = components["schemas"]["HubDataPoints"];

// SuppressedServiceMessage re-exported from generated schema — one
// permanently-suppressed channel parameter (`GET /service-messages/suppressed`).
export type SuppressedServiceMessage =
  components["schemas"]["SuppressedServiceMessage"];

// InterfaceInfo re-exported from generated InterfaceState — same shape.
export type InterfaceInfo = components["schemas"]["InterfaceState"];

// Health snapshot + component derived from the generated Health schema.
// `note_key` is the i18n catalogue key for a static note (see
// HealthComponent.NoteKey in internal/north/rest/handlers/health.go);
// absent for interpolated notes, where `note` is rendered verbatim.
export type HealthSnapshot = components["schemas"]["Health"];
export type HealthComponent = HealthSnapshot["components"][number];

// Incident re-exported from generated schema.
export type Incident = components["schemas"]["Incident"];

// Warning re-exported from generated schema (`GET /warnings`).
export type Warning = components["schemas"]["Warning"];

// PairingView re-exported from generated schema (`GET /pairing-requests`) —
// one pending client-token pairing request, with the code the admin
// compares against what the asking client displays.
export type PairingView = components["schemas"]["PairingView"];

// --- Diagnostics --------------------------------------------------

export type LogLevelEntry = {
  path: string;
  level: "debug" | "info" | "warn" | "error" | string;
  permanent: boolean;
  expires_at?: string;
  remaining_ms?: number;
};

export type LogLevelsResponse = {
  default: "debug" | "info" | "warn" | "error" | string;
  overrides: LogLevelEntry[];
};

export type CaptureSummary = {
  id: string;
  status: "running" | "stopped" | "expired" | "aborted" | string;
  started_at: string;
  ends_at: string;
  stopped_at?: string;
  anonymised: boolean;
  events: number;
  buffer_bytes: number;
  archive_size?: number;
  triggered_by?: string;
};

export type DiagnosticsClient = {
  name: string;
  score: number;
  status: string;
  last_successful_request?: string;
  last_failed_request?: string;
  last_event_received?: string;
  consecutive_failures: number;
  reconnect_attempts: number;
  in_recovery: boolean;
};

export type DiagnosticsHealth = {
  status: string;
  score: number;
  available: boolean;
  degraded: boolean;
  failed: boolean;
  components: HealthComponent[];
  clients?: DiagnosticsClient[];
  central_scores?: Record<string, number>;
  gauges?: Record<string, number>;
  primary_client_healthy: boolean;
};

export type DiagnosticsEnvelope = {
  schema_version: string;
  generated_at: string;
  anonymized: boolean;
  build: {
    version?: string;
    commit?: string;
    go_version: string;
    build_time?: string;
  };
  health: DiagnosticsHealth;
  interfaces?: InterfaceInfo[];
  incidents?: Incident[];
  system_status?: unknown[];
  log_levels?: LogLevelsResponse;
  // Per-central counter snapshot, keyed by central name (rpc, cache,
  // recovery, model, ... sections). Travels with the support download;
  // no view renders it, so it stays unmodelled here rather than
  // carrying a hand-written copy of the daemon shape that nothing
  // checks.
  metrics?: Record<string, unknown>;
};

export type CentralLinksChannelStatus = {
  address: string;
  number: number;
  eligible: boolean;
  // True when the CCU report-value-usage counter for the channel is raised
  // (a central link exists). Only meaningful when the enclosing status has
  // active_state_known set.
  active?: boolean;
};

export type CentralLinksStatus = {
  supported: boolean;
  reason?: string;
  eligible_channels?: number;
  channels?: CentralLinksChannelStatus[];
  // True when the daemon could read the CCU-side report-value-usage metadata,
  // so each channel's `active` flag reflects the live CCU state.
  active_state_known?: boolean;
  // Count of eligible channels whose central link is currently active.
  active_channels?: number;
};

export type CentralLinksReport = {
  touched: number;
  skipped: number;
  failed: number;
};

// RoomEntry/FunctionEntry re-exported from generated schema.
export type RoomEntry = components["schemas"]["RoomEntry"];
export type FunctionEntry = components["schemas"]["FunctionEntry"];

// Area/AreaRoomRef re-exported from generated schema. An Area is an
// operator-defined room grouping ABOVE CCU rooms (a floor, a shed, a
// terrace roof) — distinct from alarm zones. One area per room; rooms
// are (central, room) pairs (AreaRoomRef).
export type Area = components["schemas"]["Area"];
export type AreaRoomRef = components["schemas"]["AreaRoomRef"];

// UserListEntry re-exported from generated schema — shapes match.
export type UserListEntry = components["schemas"]["UserListEntry"];

// TokenListEntry re-exported from generated schema — shapes match.
// Generated adds an `id` field; SPA callers use only fingerprint/subject/role.
// Additive extra field is safe to ignore.
export type TokenListEntry = components["schemas"]["TokenListEntry"];

// EditSessionResponse re-exported from generated schema.
export type EditSessionResponse = components["schemas"]["EditSessionResponse"];

// InboxDevice re-exported from generated schema. central is optional (Go json:"central,omitempty").
export type InboxDevice = components["schemas"]["InboxDevice"];
export type ReplaceCandidate = components["schemas"]["ReplaceCandidate"];

// ConfigSnapshot re-exported from generated schema.
// Generated adds: extras, policies fields — additive, safe.
export type ConfigSnapshot = components["schemas"]["ConfigSnapshot"];

// LinkableChannel re-exported from generated schema.
export type LinkableChannel = components["schemas"]["LinkableChannel"];

// SystemCCUEntry re-exported from generated schema — per-central fleet
// metadata (name/host/availability/model/version/config-URL/configured
// interfaces) served by GET /api/v1/system/ccu. Backs the read-only
// cross-CCU overview (Fleet.svelte).
export type SystemCCUEntry = components["schemas"]["SystemCCUEntry"];

// CentralFeatureState is one feature's availability on a central, as
// `SystemCCUEntry.features` and the `central.features_changed` push carry it.
export type CentralFeatureState = components["schemas"]["CentralFeatureState"];

// The feature catalog (`GET /system/feature-catalog`): every feature key
// with its delivery, names and, per system variant and access path, the
// support cell. FeatureRequirement is one condition of a conditional cell,
// also carried as `CentralFeatureState.unlock`.
export type FeatureCatalog = components["schemas"]["FeatureCatalog"];
export type FeatureCatalogEntry = components["schemas"]["FeatureCatalogEntry"];
export type FeatureCatalogCell = components["schemas"]["FeatureCatalogCell"];
export type FeatureRequirement = components["schemas"]["FeatureRequirement"];

// Heating-group types re-exported from generated schema — one central's
// roster (`GET /api/v1/groups`), read-only. Create/edit/delete
// runs through the CCU jpages proxy and is exposed separately (ADR 0055).
export type GroupCentralEntry = components["schemas"]["GroupCentralEntry"];
export type GroupEntry = components["schemas"]["GroupEntry"];
export type GroupMemberEntry = components["schemas"]["GroupMemberEntry"];
export type GroupTypeEntry = components["schemas"]["GroupTypeEntry"];
export type SuitableMemberEntry = components["schemas"]["SuitableMemberEntry"];
export type SuitableMembersResponse =
  components["schemas"]["SuitableMembersResponse"];
export type CreateGroupRequest = components["schemas"]["CreateGroupRequest"];
export type UpdateGroupRequest = components["schemas"]["UpdateGroupRequest"];

// Per-device RF reception strength from `GET /diagnostics/rssi`, read from
// the maintenance-channel RSSI_DEVICE / RSSI_PEER data points (works for HmIP
// and BidCos). rssi_device / rssi_peer are null when the device does not
// report that reading. Not in the generated schema.
export type RSSIDevice = {
  address: string;
  name: string;
  interface_id: string;
  central: string;
  rssi_device: number | null;
  rssi_peer: number | null;
  battery_level: number | null;
  low_battery: boolean | null;
  reachable: boolean;
};

export type RSSIMatrix = {
  devices: RSSIDevice[];
};

// RpcRecordingStatus re-exported from generated RPCRecordingStatus schema.
export type RpcRecordingStatus = components["schemas"]["RPCRecordingStatus"];

// InstallModeInterfaceEntry re-exported from generated schema.
export type InstallModeInterfaceEntry =
  components["schemas"]["InstallModeInterfaceEntry"];

// LogRecord re-exported from generated schema.
export type LogRecord = components["schemas"]["LogRecord"];

// --- Alarm panel --------------------------------------------------
// The native intrusion-alarm engine (notes/concepts/alarm-concept.md). Distinct
// from the CCU alarm-messages surface above (AlarmMessage) — these are
// the alarm-panel schemas served under /api/v1/alarm/*. All re-exported
// from the generated contract so the SPA tracks the spec automatically.

// One armable zone (partition) — config-level identity + ordering.
export type AlarmZone = components["schemas"]["AlarmZone"];
// Free-form engine-owned per-zone configuration document.
export type AlarmZoneConfig = components["schemas"]["AlarmZoneConfig"];
// One zone's live status (state machine + incident + countdown +
// per-mode readiness), returned by GET /alarm/state.
export type AlarmZoneStatus = components["schemas"]["AlarmZoneStatus"];
// One enrolled sensor input (door/window/motion/tamper/hazard/panic).
export type AlarmSensor = components["schemas"]["AlarmSensor"];
// One enrolled output consequence (siren/light/chirp/notification/…).
export type AlarmOutput = components["schemas"]["AlarmOutput"];
// One channel that can back a device-backed output class, with the
// device's ENUM extras (tones/lights/soundfiles) for real-value pickers.
export type AlarmOutputCandidate =
  components["schemas"]["AlarmOutputCandidate"];
// One remote/wall-button key channel usable for a remote-key code
// binding (PRESS_SHORT / PRESS_LONG dispatch, e.g. HmIP-KRCA).
export type AlarmRemoteKeyCandidate =
  components["schemas"]["AlarmRemoteKeyCandidate"];
// Whether a zone is ready to arm into one specific mode + blocker list.
export type AlarmModeReadiness = components["schemas"]["AlarmModeReadiness"];
export type AlarmTriggeredMotionSensor =
  components["schemas"]["AlarmTriggeredMotionSensor"];
export type AlarmMotionResetResult =
  components["schemas"]["AlarmMotionResetResult"];
// Arm request body (POST /alarm/zones/{id}/arm) and its accepted reply.
// AlarmArmRequest carries an optional `code` (notes/concepts/alarm-concept.md §11).
export type AlarmArmRequest = components["schemas"]["AlarmArmRequest"];
export type AlarmArmAccepted = components["schemas"]["AlarmArmAccepted"];
// Optional { code? } body of the code-carrying verbs (disarm / silence /
// acknowledge). An absent body acts without a code.
export type AlarmVerbRequest = components["schemas"]["AlarmVerbRequest"];
// One alarm code (GET /alarm/codes). Hash-free and PIN-free by contract
// — the cleartext is never serialized onto this surface (§11/§16).
export type AlarmCode = components["schemas"]["AlarmCode"];
// Create/update body for a code (POST/PUT /alarm/codes). `pin` is
// write-only; an empty pin on update keeps the stored hash.
export type AlarmCodeRequest = components["schemas"]["AlarmCodeRequest"];
// Per-code verb permissions (arm / disarm / silence).
export type AlarmCodePerms = components["schemas"]["AlarmCodePerms"];
// Code class union: pin | keypad_slot | remote_key.
export type AlarmCodeKind = AlarmCode["kind"];
// One append-only journal entry (GET /alarm/journal).
export type AlarmJournalEntry = components["schemas"]["AlarmJournalEntry"];
// Live walk-test session status (GET /alarm/zones/{id}/walktest).
export type AlarmWalkTestStatus = components["schemas"]["AlarmWalkTestStatus"];
// Output test-fire request body (POST /alarm/outputs/{id}/test).
export type AlarmOutputTestRequest =
  components["schemas"]["AlarmOutputTestRequest"];

// Convenience string unions extracted from the status schema — views
// switch on these to pick badges / colours / mode buttons.
export type AlarmState = AlarmZoneStatus["state"];
export type AlarmMode = NonNullable<AlarmZoneStatus["mode"]>;
export type AlarmSensorType = AlarmSensor["type"];
export type AlarmOutputClass = AlarmOutput["class"];
export type AlarmJournalClass = AlarmJournalEntry["class"];

// Seven of the `alarm.*` WS broadcast payloads (topic `alarm.panel`; the
// full set is in wsapi.json). The
// events pump passes these through untouched as { type, payload }; the
// alarm store narrows `payload` to the matching alias in applyEvent.
export type AlarmStateChangedPayload =
  components["schemas"]["AlarmStateChangedPayload"];
export type AlarmCountdownPayload =
  components["schemas"]["AlarmCountdownPayload"];
export type AlarmReadinessChangedPayload =
  components["schemas"]["AlarmReadinessChangedPayload"];
export type AlarmTriggeredPayload =
  components["schemas"]["AlarmTriggeredPayload"];
export type AlarmJournalAppendedPayload =
  components["schemas"]["AlarmJournalAppendedPayload"];
export type AlarmWalkTestProgressPayload =
  components["schemas"]["AlarmWalkTestProgressPayload"];
export type AlarmHealthChangedPayload =
  components["schemas"]["AlarmHealthChangedPayload"];

// --- Security & Safety domain ---------------------------------------
// The classifier-driven hazard/fault domain served under /api/v1/security/*.
// Runs independently of the alarm engine above: an installation with smoke
// and water detectors but no burglar alarm still gets classes + faults,
// only `zones` stays empty. Re-exported from the generated contract.

// One data point that contributed to an incident, a class or a fault.
// Shared with the alarm panel's journal/incident surfaces.
export type AlarmSource = components["schemas"]["AlarmSource"];
// The whole domain at one instant (GET /security).
export type SecuritySnapshot = components["schemas"]["SecuritySnapshot"];
// One hazard/fault class aggregate, in escalation order on the snapshot.
export type SecurityClassState = components["schemas"]["SecurityClassState"];
// The security view of one alarm zone (empty list when the engine is off).
export type SecurityZoneState = components["schemas"]["SecurityZoneState"];
// One classified data point as the operator sees it in the inventory
// (GET /security/sources).
export type SecuritySourceView = components["schemas"]["SecuritySourceView"];
// Operator override body (PUT /security/sources/{ref}). Empty class +
// included:true + no note removes the override (the classifier's verdict
// wins again).
export type SecuritySourceOverride =
  components["schemas"]["SecuritySourceOverride"];
// One standing fault (GET /security/faults) — persistent because `since`
// is the point: acknowledging never clears it.
export type SecurityFault = components["schemas"]["SecurityFault"];
// One rendered report (`last_alarm` / `last_fault` on the snapshot).
export type SecurityNotification =
  components["schemas"]["SecurityNotification"];

// Convenience string unions extracted from the schemas above.
export type SecurityClass = SecurityClassState["class"];
export type SecuritySeverity = SecuritySnapshot["severity"];
export type SecurityFaultReason = SecurityFault["reason"];

// Self-update status of the daemon's CCU add-on package (ADR 0057),
// served by GET /system/addon-update and pushed verbatim as the payload
// of the `addon_update.state_changed` WS broadcast. `supported` is false
// on platforms without the firmware-side installer (stock CCU3); the SPA
// gates the whole card on the `addon_self_update` info capability rather
// than on this field, so the two must never disagree in practice.
export type AddonUpdateStatus = components["schemas"]["AddonUpdateStatus"];

// Post-write read-back report of a configuration paramset write
// (PUT .../paramsets/MASTER, PUT .../link-ps/{peer}): the parameters sent
// and every one the device stored differently. `readback_error` set means
// the divergences are unknown, not empty.
export type ParamsetWriteResult = components["schemas"]["ParamsetWriteResult"];
export type ReadbackDivergence =
  ParamsetWriteResult["readback_divergences"][number];

// MASTER multi-apply: channels with an identical MASTER description, and
// the per-target outcome of a (dry-run) apply.
export type ParamsetApplyTarget = components["schemas"]["ParamsetApplyTarget"];
export type ParamsetApplyOutcome =
  components["schemas"]["ParamsetApplyOutcome"];

// Configuration repair: per-channel outcome with its corrections.
export type ConfigRepairOutcome = components["schemas"]["ConfigRepairOutcome"];
export type ConfigRepairCorrection =
  components["schemas"]["ConfigRepairCorrection"];

// BidCos-RF pairwise reception matrix (GET /diagnostics/rssi/matrix) and
// the best-receiver proposal computed from it.
export type RSSIMatrixCentral = components["schemas"]["RSSIMatrixCentral"];
export type RSSIMatrixDevice = components["schemas"]["RSSIMatrixDevice"];
export type RSSIMatrixPartner = components["schemas"]["RSSIMatrixPartner"];
export type RSSIMatrixInterface = components["schemas"]["RSSIMatrixInterface"];
export type ReceiverProposal = components["schemas"]["ReceiverProposal"];
export type ReceiverVerdict = ReceiverProposal["verdict"];
