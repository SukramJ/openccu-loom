// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package mqtt

// Entity-description tables of the number, switch, cover, lock, siren,
// valve, button and select domains, with the rules of the Home Assistant
// integration for those domains. A domain has up to two maps; an empty one
// is omitted:
//
//   - <domain>RulesByDeviceAndParam — keyed by (device-prefix,
//     parameter): the rules that name devices.
//   - <domain>RulesByParam — keyed by parameter name only: the rules
//     that name none.
//
// An entry of the first map that matches the device takes precedence over
// one of the second for the same parameter, as the higher priority of a
// device-specific rule has it in the integration. The lookups in
// entity_description_lookup.go consult these tables.

// ---------------------------------------------------------------------------
// Number
// ---------------------------------------------------------------------------

// numberRulesByDeviceAndParam holds the per-device Number overrides:
//
//   - HMW-IO-12-Sw14-DR / FREQUENCY → mHz unit (non-standard)
//   - HmIP-eTRV / LEVEL → disabled percentage (pipe-level semantics)
//   - HmIP-HEATING / LEVEL → same as eTRV
var numberRulesByDeviceAndParam = map[devParam]HARegistryDescription{
	{"HMW-IO-12-Sw14-DR", "FREQUENCY"}: {
		Key:               "FREQUENCY",
		UnitOfMeasurement: "mHz",
	},
	{"HmIP-eTRV", "LEVEL"}: {
		Key:               "LEVEL",
		UnitOfMeasurement: "%",
		EnabledByDefault:  new(false),
	},
	{"HmIP-HEATING", "LEVEL"}: {
		Key:               "LEVEL",
		UnitOfMeasurement: "%",
		EnabledByDefault:  new(false),
	},
}

// numberRulesByParam holds the Number overrides that name no device:
//
//   - FREQUENCY → Hz, frequency device-class
//   - LEVEL     → %
//   - LEVEL_2   → %, the second axis, e.g. the slat angle
//   - the time parameters (ON_TIME, RAMP_TIME, BOOST_TIME_PERIOD, …) →
//     CONFIG, disabled. These are this daemon's own; the integration has no
//     number rule for them.
var numberRulesByParam = map[string]HARegistryDescription{
	"FREQUENCY": {
		Key:               "FREQUENCY",
		DeviceClass:       "frequency",
		UnitOfMeasurement: "Hz",
	},
	"LEVEL": {
		Key:               "LEVEL",
		UnitOfMeasurement: "%",
	},
	"LEVEL_2": {
		Key:               "LEVEL_2",
		UnitOfMeasurement: "%",
	},
	"ON_TIME": {
		Key:              "ON_TIME",
		EntityCategory:   "config",
		EnabledByDefault: new(false),
	},
	"ON_TIME_VALUE": {
		Key:              "ON_TIME_VALUE",
		EntityCategory:   "config",
		EnabledByDefault: new(false),
	},
	"RAMP_TIME": {
		Key:              "RAMP_TIME",
		EntityCategory:   "config",
		EnabledByDefault: new(false),
	},
	"RAMP_TIME_VALUE": {
		Key:              "RAMP_TIME_VALUE",
		EntityCategory:   "config",
		EnabledByDefault: new(false),
	},
	"BOOST_TIME_PERIOD": {
		Key:              "BOOST_TIME_PERIOD",
		EntityCategory:   "config",
		EnabledByDefault: new(false),
	},
	"PARTY_TIME_PERIOD": {
		Key:              "PARTY_TIME_PERIOD",
		EntityCategory:   "config",
		EnabledByDefault: new(false),
	},
}

// ---------------------------------------------------------------------------
// Switch
// ---------------------------------------------------------------------------

// switchRulesByDeviceAndParam holds the per-device Switch override:
//
//   - HmIP-PS → outlet device-class (OUTLET key)
var switchRulesByDeviceAndParam = map[devParam]HARegistryDescription{
	// HmIP-PS: the switched socket is classified as an outlet.
	// The rule names no parameter, so its parameter slot is empty.
	// [LookupSwitchRule] compares the parameter exactly and therefore
	// finds this entry only when it is asked without one; for a data
	// point the class comes from [HARegistryDescriptionLookup].
	{"HmIP-PS", ""}: {
		Key:         "OUTLET",
		DeviceClass: "outlet",
	},
}

// switchRulesByParam holds the Switch overrides that name no device:
//
//   - SCHEDULE_SWITCH           → CONFIG, disabled
//   - INHIBIT                   → disabled
//   - MOTION_DETECTION_ACTIVE   → CONFIG, disabled
//   - PRESENCE_DETECTION_ACTIVE → CONFIG, disabled (aliases MOTION key)
//   - AUTO_RELOCK_STATE         → CONFIG, disabled
//   - PERMISSION_STATE          → CONFIG, disabled
var switchRulesByParam = map[string]HARegistryDescription{
	"SCHEDULE_SWITCH": {
		Key:              "SCHEDULE_SWITCH",
		DeviceClass:      "switch",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
	"INHIBIT": {
		Key:              "INHIBIT",
		DeviceClass:      "switch",
		EnabledByDefault: new(false),
	},
	"MOTION_DETECTION_ACTIVE": {
		Key:              "MOTION_DETECTION_ACTIVE",
		DeviceClass:      "switch",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
	"PRESENCE_DETECTION_ACTIVE": {
		Key:              "MOTION_DETECTION_ACTIVE",
		DeviceClass:      "switch",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
	"AUTO_RELOCK_STATE": {
		Key:              "AUTO_RELOCK_STATE",
		DeviceClass:      "switch",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
	"PERMISSION_STATE": {
		Key:              "PERMISSION_STATE",
		DeviceClass:      "switch",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
}

// ---------------------------------------------------------------------------
// Cover
// ---------------------------------------------------------------------------

// coverRulesByDeviceAndParam holds the per-device Cover overrides. Every
// cover rule names devices, so there is no param-only map.
//
//   - HmIP-BBL, HmIP-FBL, HmIP-DRBLI4, HmIPW-DRBL4 → blind
//   - HmIP-BROLL, HmIP-FROLL, HM-LC-Bl1PBU-FM        → shutter
//   - HmIP-HDM1                                        → shade
//   - HmIP-MOD-HO, HmIP-MOD-TM                        → garage
//   - HM-Sec-Win                                       → window
//
// The parameter dimension is empty ("") for all entries: cover entities
// are dispatched by device model only, no secondary parameter key.
var coverRulesByDeviceAndParam = map[devParam]HARegistryDescription{
	{"HmIP-BBL", ""}:        {Key: "BLIND", DeviceClass: "blind"},
	{"HmIP-FBL", ""}:        {Key: "BLIND", DeviceClass: "blind"},
	{"HmIP-DRBLI4", ""}:     {Key: "BLIND", DeviceClass: "blind"},
	{"HmIPW-DRBL4", ""}:     {Key: "BLIND", DeviceClass: "blind"},
	{"HmIP-BROLL", ""}:      {Key: "SHUTTER", DeviceClass: "shutter"},
	{"HmIP-FROLL", ""}:      {Key: "SHUTTER", DeviceClass: "shutter"},
	{"HM-LC-Bl1PBU-FM", ""}: {Key: "SHUTTER", DeviceClass: "shutter"},
	{"HmIP-HDM1", ""}:       {Key: "HmIP-HDM1", DeviceClass: "shade"},
	{"HmIP-MOD-HO", ""}:     {Key: "GARAGE-HO", DeviceClass: "garage"},
	{"HmIP-MOD-TM", ""}:     {Key: "GARAGE-HO", DeviceClass: "garage"},
	{"HM-Sec-Win", ""}:      {Key: "HM-Sec-Win", DeviceClass: "window"},
}

// ---------------------------------------------------------------------------
// Lock
// ---------------------------------------------------------------------------

// lockRulesByParam holds the Lock override:
//
//   - BUTTON_LOCK postfix → CONFIG, disabled
//
// The key is a data point's name postfix, not a parameter, so
// [LookupLockRule] finds it only when it is asked with the postfix. The
// lookup by postfix proper is [HARegistryDescriptionLookup].
var lockRulesByParam = map[string]HARegistryDescription{
	"BUTTON_LOCK": {
		Key:              "BUTTON_LOCK",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
}

// ---------------------------------------------------------------------------
// Siren
// ---------------------------------------------------------------------------

// sirenRulesByDeviceAndParam holds the per-device Siren override:
//
//   - HmIP-SWSD → disabled (the siren of the smoke detector)
var sirenRulesByDeviceAndParam = map[devParam]HARegistryDescription{
	{"HmIP-SWSD", ""}: {Key: "SWSD", EnabledByDefault: new(false)},
}

// ---------------------------------------------------------------------------
// Valve
// ---------------------------------------------------------------------------

// valveRulesByDeviceAndParam holds the per-device Valve overrides:
//
//   - ELV-SH-WSM, HmIP-WSM → water device-class (irrigation valve)
//
// The integration spells the first model with a trailing space. The key here
// has none, so it matches the model name itself.
var valveRulesByDeviceAndParam = map[devParam]HARegistryDescription{
	{"ELV-SH-WSM", ""}: {Key: "WSM", DeviceClass: "water"},
	{"HmIP-WSM", ""}:   {Key: "WSM", DeviceClass: "water"},
}

// ---------------------------------------------------------------------------
// Button
// ---------------------------------------------------------------------------

// buttonRulesByParam holds the Button overrides:
//
//   - RESET_MOTION    → CONFIG, disabled
//   - RESET_PRESENCE  → CONFIG, disabled
//   - PRESS_LONG      → disabled, no category
//   - PRESS_SHORT     → disabled, no category
var buttonRulesByParam = map[string]HARegistryDescription{
	"RESET_MOTION": {
		Key:              "RESET_MOTION",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
	"RESET_PRESENCE": {
		Key:              "RESET_PRESENCE",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
	"PRESS_LONG": {
		Key:              "PRESS_LONG",
		EnabledByDefault: new(false),
	},
	"PRESS_SHORT": {
		Key:              "PRESS_SHORT",
		EnabledByDefault: new(false),
	},
}

// ---------------------------------------------------------------------------
// Select
// ---------------------------------------------------------------------------

// selectRulesByParam holds the Select override:
//
//   - HEATING_COOLING → CONFIG, disabled
var selectRulesByParam = map[string]HARegistryDescription{
	"HEATING_COOLING": {
		Key:              "HEATING_COOLING",
		EntityCategory:   EntityCategoryConfig,
		EnabledByDefault: new(false),
	},
}
