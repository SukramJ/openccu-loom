// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package payload

// This file holds the typed [StatePayload] structs every Source
// implementation returns from [Source.State]. Their JSON tags are the wire
// shape consumers read.
//
// A value the CCU has not reported yet is never given out as a real one.
// The main value of an entity (is it locked, on, open, and how far) is a
// pointer without `omitempty`: the key is always there and null until the
// value is known, because Home Assistant's light schema fails on a missing
// `state` and a template on a missing key logs a warning. Secondary values
// are pointers with `omitempty` and are left out instead.
//
// The exception is [ClimateState], whose modes have defaults; see there.

// --- Color helper (shared by light subtypes) ------------------------

// ColorHS is the HA-canonical hue/saturation tuple. Sent as
// `{"h": 220, "s": 80}`.
type ColorHS struct {
	H float64 `json:"h"`
	S float64 `json:"s"`
}

// --- Climate ---------------------------------------------------------

// ClimateState is the live climate state. Several fields default to
// HA-friendly sentinels ("off"/"none"/"idle") so HA's value_template
// filters never resolve to undefined.
//
// Action is omitted entirely for thermostats without an activity
// source (display-only devices like HmIP-STHD) — the discovery payload
// skips the action_topic for those, so no template ever reads the key.
//
// Layer split: identity fields (Address, UniqueID) live in
// [ClimateInfo]. The HA-Discovery json_attributes_template derives
// the `value_state` UI label from `state_uncertain` directly.
type ClimateState struct {
	StateUncertain bool   `json:"state_uncertain"`
	HVACMode       string `json:"hvac_mode"`
	PresetMode     string `json:"preset_mode"`
	Action         string `json:"action,omitempty"`
	// CurrentTemperature / SetTemperature / CurrentHumidity mirror the
	// channel's measurement field DPs so REST/WS consumers (external
	// clients, SPA tiles) can populate a climate card from the CDP
	// state alone. The MQTT plane keeps using the per-DP slot topics
	// (ADR 0011); these fields are additive for the aggregate state.
	CurrentTemperature       *float64       `json:"current_temperature,omitempty"`
	SetTemperature           *float64       `json:"set_temperature,omitempty"`
	CurrentHumidity          *float64       `json:"current_humidity,omitempty"`
	TemperatureOffset        *string        `json:"temperature_offset,omitempty"`
	OptimumStartStop         any            `json:"optimum_start_stop,omitempty"`
	AvailableProfiles        []any          `json:"available_profiles,omitempty"`
	CurrentScheduleProfile   string         `json:"current_schedule_profile,omitempty"`
	DeviceActiveProfileIndex *int           `json:"device_active_profile_index,omitempty"`
	ScheduleAPIVersion       string         `json:"schedule_api_version,omitempty"`
	ScheduleData             map[string]any `json:"schedule_data,omitempty"`
}

// --- Cover / Blind / Garage -----------------------------------------

// CoverState is the live cover state. State and CurrentPosition are null
// until the position is known; State names a movement even then.
type CoverState struct {
	State           *string  `json:"state"`
	CurrentPosition *int     `json:"current_position"`
	Level           *float64 `json:"level,omitempty"`
	Direction       string   `json:"direction,omitempty"`
}

// BlindState extends [CoverState] with the tilt axis, which is null until the
// slats' angle is known.
type BlindState struct {
	State               *string  `json:"state"`
	CurrentPosition     *int     `json:"current_position"`
	Level               *float64 `json:"level,omitempty"`
	CurrentTiltPosition *int     `json:"current_tilt_position"`
	TiltLevel           *float64 `json:"tilt_level"`
	Direction           string   `json:"direction,omitempty"`
	// OperationMode is the CHANNEL_OPERATION_MODE of a HmIP blind actuator.
	// In "SHUTTER" the actuator drives a roller shutter and has no slats to
	// tilt. Absent for blinds without the setting.
	OperationMode string `json:"operation_mode,omitempty"`
}

// GarageState is the live garage-door state. State and CurrentPosition are
// null until the door's position is known, also when the door itself reports
// it as unknown; State names a movement even then.
type GarageState struct {
	State           *string `json:"state"`
	CurrentPosition *int    `json:"current_position"`
	DoorState       string  `json:"door_state,omitempty"`
}

// --- Light + subtypes -----------------------------------------------

// LightState is the base live state for any light type. State is null until
// the CCU has reported it.
type LightState struct {
	State      *string `json:"state"`
	Brightness *int    `json:"brightness,omitempty"`
}

// ColorLightState adds HS-colour fields.
type ColorLightState struct {
	LightState
	ColorMode string   `json:"color_mode,omitempty"`
	Color     *ColorHS `json:"color,omitempty"`
}

// ColorTempLightState adds the colour-temperature kelvin field.
type ColorTempLightState struct {
	LightState
	ColorMode       string `json:"color_mode,omitempty"`
	ColorTempKelvin *int   `json:"color_temp_kelvin,omitempty"`
}

// FixedColorLightState carries the fixed colour plus its label.
type FixedColorLightState struct {
	LightState
	ColorMode  string   `json:"color_mode,omitempty"`
	Color      *ColorHS `json:"color,omitempty"`
	FixedColor string   `json:"fixed_color,omitempty"`
	// Effect is the current COLOR_BEHAVIOUR label when it is one of the
	// light's effects.
	Effect string `json:"effect,omitempty"`
}

// EffectLightState adds the current effect label.
type EffectLightState struct {
	ColorLightState
	Effect string `json:"effect,omitempty"`
}

// RGBWLightState carries colour + optional kelvin, depending on the
// active operating mode at emission time. Setters choose which fields
// to populate; omitempty handles the absence of the unused fields.
type RGBWLightState struct {
	LightState
	ColorMode       string   `json:"color_mode,omitempty"`
	Color           *ColorHS `json:"color,omitempty"`
	ColorTempKelvin *int     `json:"color_temp_kelvin,omitempty"`
}

// --- Lock ------------------------------------------------------------

// LockState is the live lock state. All HA-relevant fields are
// always present so HA value templates never see `undefined`.
//
// LockState and IsLocked are null until the lock's state is known, also when
// the lock itself reports it as unknown. StateUncertain does not say so: it
// is true only while a command waits for the CCU to confirm it.
type LockState struct {
	StateUncertain bool    `json:"state_uncertain"`
	LockState      *string `json:"lock_state"`
	IsLocked       *bool   `json:"is_locked"`
	Direction      string  `json:"direction"`
	IsLocking      bool    `json:"is_locking"`
	IsUnlocking    bool    `json:"is_unlocking"`
	// IsOpening is true while an HmIP lock pulls its latch, including the
	// DOWN movement back to the unlocked position that is not locking.
	IsOpening bool `json:"is_opening"`
	IsJammed  bool `json:"is_jammed"`
}

// --- Siren / SmokeSiren / SoundPlayer -------------------------------

// SirenState is the live siren state ("on"/"off"), null until the CCU has
// reported it.
type SirenState struct {
	State *string `json:"state"`
}

// SmokeSirenState mirrors [SirenState].
type SmokeSirenState struct {
	State *string `json:"state"`
}

// SoundPlayerState mirrors [SirenState].
type SoundPlayerState struct {
	State *string `json:"state"`
}

// --- Switch ----------------------------------------------------------

// SwitchState is the live switch state — `is_on` only emitted once
// the channel has produced an observed value.
type SwitchState struct {
	IsOn *bool `json:"is_on,omitempty"`
}

// --- TextDisplay -----------------------------------------------------

// TextDisplayState carries the available option lists (icons, sounds,
// background / text colours, alignments, repetitions, intervals) when the
// model exposes them. Consumers build per-option pickers from these lists;
// each is omitted when the underlying VALUE_LIST was not captured.
type TextDisplayState struct {
	AvailableIcons            []any `json:"available_icons,omitempty"`
	AvailableSounds           []any `json:"available_sounds,omitempty"`
	AvailableBackgroundColors []any `json:"available_background_colors,omitempty"`
	AvailableTextColors       []any `json:"available_text_colors,omitempty"`
	AvailableAlignments       []any `json:"available_alignments,omitempty"`
	AvailableRepetitions      []any `json:"available_repetitions,omitempty"`
	AvailableIntervals        []any `json:"available_intervals,omitempty"`
}

// --- Valve (Irrigation / Modulating) --------------------------------

// IrrigationValveState is the live irrigation-valve state, null until the CCU
// has reported it.
type IrrigationValveState struct {
	IsOpen *bool `json:"is_open"`
}

// ModulatingValveState carries the current opening level. CurrentLevelPct is
// null until the CCU has reported it.
type ModulatingValveState struct {
	CurrentLevel    *float64 `json:"current_level,omitempty"`
	CurrentLevelPct *float64 `json:"current_level_pct"`
}

// --- Hub-side ---------------------------------------------------------

// ProgramState is the live program state.
type ProgramState struct {
	StateUncertain bool  `json:"state_uncertain"`
	IsActive       *bool `json:"is_active,omitempty"`
	// ExecuteAvailable reports whether running the program would do
	// anything. It is false for a deactivated program, which the model
	// treats as not runnable (hub.ProgramExecuteAvailable); how the CCU
	// answers a manual run of one is unverified here.
	//
	// The daemon answers this rather than leaving each consumer to derive
	// it, because it is CCU semantics, not a presentation choice — and the
	// consumers that surface a program as two controls (an active toggle
	// and an execute action) otherwise each have to rediscover that the
	// second one depends on the first.
	//
	// Toggling activity stays available regardless: it is what brings a
	// deactivated program back, so gating it would leave no way back.
	ExecuteAvailable  bool   `json:"execute_available"`
	LastExecuted      string `json:"last_executed,omitempty"`
	LastResultSuccess *bool  `json:"last_result_success,omitempty"`
}

// SysvarState is the live sysvar state. Value and PreviousValue are
// emitted only after the first observed read.
type SysvarState struct {
	StateUncertain bool   `json:"state_uncertain"`
	ValueType      string `json:"value_type"`
	Value          any    `json:"value,omitempty"`
	PreviousValue  any    `json:"previous_value,omitempty"`
}

// UpdateState carries the latest firmware-update tracker snapshot.
type UpdateState struct {
	Available            bool   `json:"available"`
	CurrentFirmware      string `json:"current_firmware,omitempty"`
	LatestFirmware       string `json:"latest_firmware,omitempty"`
	UpdateAvailable      bool   `json:"update_available,omitempty"`
	CheckScriptAvailable bool   `json:"check_script_available,omitempty"`
}

// AlarmMessageRow is one entry inside the alarm-messages aggregate.
//
// An alarm entry has no device, channel or room — see [hub.AlarmMessage] —
// so this row carries only the identity and timing fields the CCU
// actually reports.
type AlarmMessageRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Timestamp   string `json:"timestamp"`
	// LastTimestamp is when the backing alarm variable last changed.
	// Empty when the CCU reports no such occurrence.
	LastTimestamp string `json:"last_timestamp,omitempty"`
	Counter       int    `json:"counter"`
}

// AlarmMessagesState is the live alarm-messages aggregate state.
type AlarmMessagesState struct {
	Count    int               `json:"count"`
	Items    []AlarmMessageRow `json:"items"`
	Observed bool              `json:"observed"`
}

// ServiceMessageRow is one entry inside the service-messages aggregate.
type ServiceMessageRow struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	DeviceName string `json:"device_name"`
	Type       string `json:"type"`
	Timestamp  string `json:"timestamp"`
	// LastTimestamp is when the message last recurred. Empty when the
	// CCU reports no such occurrence.
	LastTimestamp string   `json:"last_timestamp,omitempty"`
	Counter       int      `json:"counter"`
	Rooms         []string `json:"rooms"`
	Functions     []string `json:"functions"`
	Quittable     bool     `json:"quittable"`
	// DisplayName is the localized rendering of the message code, Value
	// the alarm's value as the CCU prints it and ValueText the value-list
	// entry it resolves to for an enum trigger datapoint. Each omitted
	// when empty; see the REST ServiceMessage schema.
	DisplayName string `json:"display_name,omitempty"`
	Value       string `json:"value,omitempty"`
	ValueText   string `json:"value_text,omitempty"`
}

// ServiceMessagesState is the live service-messages aggregate state.
type ServiceMessagesState struct {
	Count          int                 `json:"count"`
	QuittableCount int                 `json:"quittable_count"`
	Items          []ServiceMessageRow `json:"items"`
	Observed       bool                `json:"observed"`
}

// InstallModeState is the live install-mode countdown snapshot.
type InstallModeState struct {
	Active           bool `json:"active"`
	SecondsRemaining int  `json:"seconds_remaining"`
	Observed         bool `json:"observed"`
}

// ConnectivityInterfaceRow is one per-interface reachability entry.
type ConnectivityInterfaceRow struct {
	InterfaceID string `json:"interface_id"`
	Reachable   bool   `json:"reachable"`
}

// ConnectivityState is the live connectivity-aggregate snapshot.
type ConnectivityState struct {
	AllReachable bool                       `json:"all_reachable"`
	Interfaces   []ConnectivityInterfaceRow `json:"interfaces"`
	Observed     bool                       `json:"observed"`
}

// InboxDeviceRow is one device entry inside the inbox aggregate.
// FirstSeen is the Unix-epoch second the device first appeared in
// the inbox, emitted as a JSON number.
type InboxDeviceRow struct {
	Address      string `json:"address"`
	Model        string `json:"model"`
	Serial       string `json:"serial"`
	FirstSeen    int64  `json:"first_seen"`
	Manufacturer string `json:"manufacturer"`
	// PendingCreation marks a device the daemon parked because
	// `delay_new_device_creation` is enabled: it exists on the CCU but
	// carries no data points here until an operator accepts it.
	PendingCreation bool `json:"pending_creation"`
}

// InboxState is the live device-inbox aggregate snapshot.
type InboxState struct {
	Count    int              `json:"count"`
	Devices  []InboxDeviceRow `json:"devices"`
	Observed bool             `json:"observed"`
}

// MetricsSample is one captured metric value.
type MetricsSample struct {
	Value any    `json:"value"`
	When  string `json:"when"`
}

// MetricsState is the live hub-metrics snapshot. Keyed by metric kind
// (`system_health`, `connection_latency_ms`, `last_event_age_seconds`); each
// entry carries the most recent sample.
type MetricsState map[string]MetricsSample

// HubState is the live hub-root snapshot.
type HubState struct {
	ProgramCount int `json:"program_count"`
	SysvarCount  int `json:"sysvar_count"`
}

// --- Unit + InterfaceClient (top-level services) -------------

// CentralState is the live runtime status of the central: the
// state-machine bucket and the registered-device count. The central
// returns it to satisfy the Source contract; no adapter reads it — the
// health page, the connectivity badges and REST /info build their own
// projection from the registry and the health tracker.
type CentralState struct {
	State       string `json:"state,omitempty"`
	DeviceCount int    `json:"device_count,omitempty"`
}

// InterfaceClientState is the live state of one interface client.
// Its reader is the reliability snapshot of the diagnostics surface
// (adapter.IntrospectAdapter); it is not published over MQTT.
type InterfaceClientState struct {
	State            string `json:"state"`
	Closed           bool   `json:"closed"`
	TotalRequests    int64  `json:"total_requests"`
	ExecutedRequests int64  `json:"executed_requests"`
	PendingRequests  int64  `json:"pending_requests"`
	LastFailureAt    string `json:"last_failure_at,omitempty"`
	LastCallbackAt   string `json:"last_callback_at,omitempty"`
}

// --- Device / Channel / Generic --------------------------------------

// GenericDataPointState carries the live wire-DP state. Value is
// emitted only after the first observed read.
type GenericDataPointState struct {
	Available   bool   `json:"available"`
	Value       any    `json:"value,omitempty"`
	ModifiedAt  string `json:"modified_at,omitempty"`
	RefreshedAt string `json:"refreshed_at,omitempty"`
	Status      string `json:"status,omitempty"`
}
