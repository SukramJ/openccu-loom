// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"strings"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/payload"
)

// EntityCategory values are Home Assistant's literal constants. They
// are the payload-layer declarations, not a second spelling of them:
// the two planes publish into the same discovery bodies, so a copy that
// drifts places an entity in a category the other plane does not use.
const (
	EntityCategoryConfig     = payload.CombinedEntityCategoryConfig
	EntityCategoryDiagnostic = payload.CombinedEntityCategoryDiagnostic
)

// Unit spellings of the description rules. Unicode encodes the micro prefix
// twice; the two units that carry it use U+00B5 MICRO SIGN, never U+03BC
// GREEK SMALL LETTER MU. The domain model normalises CCU units to the same
// spelling, so the discovery override and the raw plane agree.
//
// Home Assistant accepts µg/m³ in either spelling: its own constant has the
// Greek letter, and the MQTT sensor platform replaces the micro sign by it
// when it validates a config (homeassistant/components/mqtt/sensor.py:144,
// AMBIGUOUS_UNITS in sensor/const.py:908, at core 2026.12.3). The choice
// here is consistency with the raw plane, not a Home Assistant requirement.
const (
	unitConcentrationCm3     = "1/cm³"
	unitConcentrationGramsM3 = "g/m³"
	unitMicrogramsPerM3      = "µg/m³"
	unitMicrometers          = "µm"
)

// devParam is the composite key for device-and-parameter lookups
// shared across every per-domain rule table in
// `entity_description_rules_*.go`.
type devParam struct {
	devicePrefix string
	parameter    string
}

// hasModelPrefix reports whether `deviceModel` either equals the
// `prefix` exactly, or starts with `prefix-` (so a rule keyed on
// "HmIP-eTRV" still matches "HmIP-eTRV-2").
func hasModelPrefix(deviceModel, prefix string) bool {
	if deviceModel == prefix {
		return true
	}
	if len(deviceModel) > len(prefix)+1 && deviceModel[:len(prefix)] == prefix && deviceModel[len(prefix)] == '-' {
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Press-type event descriptions
// ---------------------------------------------------------------------------

// eventDescriptionsByParameter holds HA Discovery enrichments for
// the button-press event parameters: `device_class: button`, and no
// enabled-by-default value, which leaves Home Assistant's default (enabled).
var eventDescriptionsByParameter = map[string]HARegistryDescription{
	"PRESS_SHORT":        {Key: "PRESS_SHORT", DeviceClass: "button"},
	"PRESS_LONG":         {Key: "PRESS_LONG", DeviceClass: "button"},
	"PRESS_LONG_RELEASE": {Key: "PRESS_LONG_RELEASE", DeviceClass: "button"},
	"PRESS_LONG_START":   {Key: "PRESS_LONG_START", DeviceClass: "button"},
}

// LookupEvent returns the event-entity description for a press-type
// parameter. Returns ok=false when no override applies.
func LookupEvent(parameter string) (HARegistryDescription, bool) {
	desc, ok := eventDescriptionsByParameter[parameter]
	return desc, ok
}

// EventDeviceClassForModel returns the HA `device_class` for a channel-level
// press/ring event entity: "doorbell" for the curated doorbell models
// (the device classification [ccudata.DoorbellModels] serves from the
// shared data archive), else the generic "button". The HA mqtt.event component accepts both.
func EventDeviceClassForModel(model string) string {
	if _, ok := ccudata.DoorbellModels()[model]; ok {
		return "doorbell"
	}
	return "button"
}

// doorbellRingSource is the press type that represents the ring on
// doorbell devices. HA requires doorbell event entities to support the
// standard "ring" event type: it warns when the type is missing and names
// 2027.4 as the release that stops accepting it
// (homeassistant/components/event/entity.py:192-204 at core 2026.12.3). So
// this press type is announced and fired as "ring".
const doorbellRingSource = "press_short"

// DoorbellRingType is HA's standard doorbell event type.
const DoorbellRingType = "ring"

// MapDoorbellEventTypes rewrites the announced `event_types` of a
// doorbell-class entity: press_short becomes the standard "ring",
// every other type stays. Non-doorbell models pass through untouched.
func MapDoorbellEventTypes(model string, types []string) []string {
	if EventDeviceClassForModel(model) != "doorbell" {
		return types
	}
	out := make([]string, len(types))
	for i, t := range types {
		if t == doorbellRingSource {
			out[i] = DoorbellRingType
		} else {
			out[i] = t
		}
	}
	return out
}

// DoorbellEventType maps one runtime press type onto the announced
// vocabulary: "ring" for the doorbell models' press_short, the
// lower-cased press type otherwise.
func DoorbellEventType(model, pressType string) string {
	t := strings.ToLower(pressType)
	if t == doorbellRingSource && EventDeviceClassForModel(model) == "doorbell" {
		return DoorbellRingType
	}
	return t
}

// ---------------------------------------------------------------------------
// TextDisplay entity descriptions
// ---------------------------------------------------------------------------

// textDescriptionsByDevice carries HA Discovery enrichments for HmIP
// text display devices (HmIP-WRCD and future variants). The entity is
// write-only by nature. The description sets no enabled-by-default value,
// so Home Assistant's default (enabled) holds.
var textDescriptionsByDevice = map[string]HARegistryDescription{
	"HmIP-WRCD": {Key: "TEXT_DISPLAY"},
}

// LookupTextDisplayByDevice returns the text-display description for
// a device model. An exact hit takes precedence over a prefix match so
// future HmIP-WRCD variants (e.g. "HmIP-WRCD-2") still resolve.
func LookupTextDisplayByDevice(deviceModel string) (HARegistryDescription, bool) {
	if d, ok := textDescriptionsByDevice[deviceModel]; ok {
		return d, true
	}
	for k := range textDescriptionsByDevice {
		if hasModelPrefix(deviceModel, k) {
			return textDescriptionsByDevice[k], true
		}
	}
	return HARegistryDescription{}, false
}

// ---------------------------------------------------------------------------
// Unified public API — HARegistryDescription + EntityDescriptionFor
// ---------------------------------------------------------------------------

// EntityDescriptionFor returns the override applicable to
// (component, deviceModel, parameter). Per-domain rule tables in
// `entity_description_rules_*.go` carry per-device + per-parameter
// overrides keyed by `(devicePrefix, parameter)`.
//
// `Event` and `Text` keep dedicated lookup tables here because they
// have no per-domain rule file.
func EntityDescriptionFor(comp HAComponent, deviceModel, parameter string) HARegistryDescription {
	if d, ok := LookupRulesForComponent(comp, deviceModel, parameter); ok {
		return d
	}
	switch comp { //nolint:exhaustive // only event / text need bespoke fallback lookups; other components fall through to the descriptor defaults

	case HAComponentEvent:
		// Press-type sub-event entities: look up by parameter name.
		if d, ok := LookupEvent(parameter); ok {
			return d
		}
	case HAComponentText:
		// TextDisplay entities: look up by device model (exact + prefix).
		if d, ok := LookupTextDisplayByDevice(deviceModel); ok {
			return d
		}
	}
	return HARegistryDescription{}
}
