// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	hacatalog "sukramj.dev/go-ha-catalog"
	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"
)

// clearAuthoritativeFields drops the two fields whose only source is
// [HARegistryDescriptionLookup]: the display precision and the parity marker
// `translation_key`. [applyEntityDescription] calls it when no rule matched,
// so a precision set by [EntityDescriptionFor] does not stay. The other
// fields (`device_class`, `state_class`, `unit_of_measurement`, …) keep what
// the quantity tables and [EntityDescriptionFor] gave them.
func clearAuthoritativeFields(comp *hadiscovery.Component) {
	comp.Precision = nil
	delete(comp.Extra, "translation_key")
}

// applyEntityDescription writes the description
// [HARegistryDescriptionLookup] returns for (component, parameter, model,
// unit, postfix) onto a rendered component.
//
// A matching rule is authoritative: device_class, state_class,
// entity_category, icon, translation_key, precision and enabled-by-default
// are set from it, and the ones it leaves empty are cleared. An empty field
// of a rule is an answer, not a gap to fill from another table:
// `HMW-IO-12-Sw14-DR` FREQUENCY has the unit `mHz` and no device class,
// although the generic FREQUENCY rule has `frequency`. Unit and options are
// only replaced when the rule names them. Without a match
// [clearAuthoritativeFields] runs.
//
// It returns the matched rule, nil on a miss, so a caller that needs a field
// not copied here does not repeat the lookup: the Multiplier goes into the
// templates and bounds, by [applyMultiplierSensor] and
// [applyMultiplierNumber].
func applyEntityDescription(comp *hadiscovery.Component, component, parameter, model, unit, postfix string) *HARegistryDescription {
	desc := HARegistryDescriptionLookup(component, parameter, model, unit, postfix)
	if desc == nil {
		clearAuthoritativeFields(comp)
		return nil
	}
	comp.DeviceClass = desc.DeviceClass
	comp.StateClass = hacatalog.StateClass(desc.StateClass)
	comp.EntityCategory = hacatalog.EntityCategory(desc.EntityCategory)
	comp.Icon = desc.Icon
	setTranslationKey(comp, desc.TranslationKey)
	if desc.UnitOfMeasurement != "" {
		// `unit_of_measurement` is special: an empty
		// unit in the rule means the data point's own unit holds, so the
		// value already on the component stays.
		comp.UnitOfMeasure = desc.UnitOfMeasurement
	}
	if desc.SuggestedDisplayPrecision != nil {
		comp.Precision = new(*desc.SuggestedDisplayPrecision)
	} else {
		comp.Precision = nil
	}
	if desc.EnabledByDefault != nil {
		comp.EnabledByDefault = new(*desc.EnabledByDefault)
	} else {
		// HA's default for enabled_by_default is true, which the
		// MQTT-Discovery convention is to omit. Mirror that.
		comp.EnabledByDefault = nil
	}
	if len(desc.Options) > 0 {
		comp.Options = append([]string(nil), desc.Options...)
	}
	return desc
}

// setTranslationKey writes or clears the cross-stack parity marker.
//
// It lives in Extra because Home Assistant declares `translation_key` on no
// platform and drops it on receipt; the daemon publishes it anyway so the
// parity tooling can compare against the Python integration. See
// discoveryKeysHomeAssistantIgnores.
func setTranslationKey(comp *hadiscovery.Component, key string) {
	if key == "" {
		delete(comp.Extra, "translation_key")
		return
	}
	if comp.Extra == nil {
		comp.Extra = map[string]any{}
	}
	comp.Extra["translation_key"] = key
}

// applyEntityDescriptionStrict overlays the HA integration's own entity
// description onto a [hamodel.Description], authoritatively.
//
// When a rule matches, every HA-attribute field is set from it and any field
// the rule leaves empty is cleared. When nothing matches, every one of those
// fields is cleared: the HA-native integration shows no description-derived
// attribute for a model it has no rule for, and matching that is the whole
// point of the strict variant — without it the legacy openccu-loom table keeps
// emitting `device_class=shutter` for cover models the HA integration never
// classified.
//
// It is the description-shaped twin of [applyEntityDescription], and the two
// do NOT collapse now that the per-parameter plane renders through the shared
// model as well: they differ in what a MISS means, not in shape. This variant
// clears every HA-attribute field, because the HA-native integration shows no
// description-derived attribute for a model it has no rule for. The other
// keeps the legacy openccu-loom table's values and clears only the two fields
// that would otherwise leak a default — which is why it still emits
// `device_class=shutter` for cover models the HA integration never
// classified, and why the aggregate plane needed a strict variant in the
// first place. Collapsing them would move published bytes on one plane or the
// other. What they genuinely share is the lookup, and that is not duplicated.
func applyEntityDescriptionStrict(desc *hamodel.Description, component, parameter, model, unit, postfix string) {
	if desc == nil {
		return
	}
	rule := HARegistryDescriptionLookup(component, parameter, model, unit, postfix)
	if rule == nil {
		desc.DeviceClass = ""
		desc.StateClass = ""
		desc.Category = ""
		desc.Icon = ""
		desc.Precision = nil
		desc.Enabled = nil
		setModelTranslationKey(desc, "")
		return
	}
	desc.DeviceClass = hamodel.DeviceClass(rule.DeviceClass)
	desc.StateClass = hacatalog.StateClass(rule.StateClass)
	desc.Category = hacatalog.EntityCategory(rule.EntityCategory)
	desc.Icon = rule.Icon
	setModelTranslationKey(desc, rule.TranslationKey)
	if rule.UnitOfMeasurement != "" {
		// `unit_of_measurement` is special: an empty unit in the rule means
		// the data point's own unit holds, so the builder's value survives.
		desc.Unit = hamodel.Unit(rule.UnitOfMeasurement)
	}
	if rule.SuggestedDisplayPrecision != nil {
		desc.Precision = new(*rule.SuggestedDisplayPrecision)
	} else {
		desc.Precision = nil
	}
	if rule.EnabledByDefault != nil {
		desc.Enabled = new(*rule.EnabledByDefault)
	} else {
		// HA's default for enabled_by_default is true, which the
		// MQTT-Discovery convention is to omit. Mirror that.
		desc.Enabled = nil
	}
	if len(rule.Options) > 0 {
		desc.Options = &hamodel.Enum{Codes: append([]string(nil), rule.Options...)}
	}
}

// setModelTranslationKey writes or clears the cross-stack parity marker on a
// description.
//
// It lives in Extra for the same reason its component-shaped twin does: Home
// Assistant declares `translation_key` on no platform and drops it on receipt;
// the daemon publishes it anyway so the parity tooling can compare against the
// Python integration. See discoveryKeysHomeAssistantIgnores.
func setModelTranslationKey(desc *hamodel.Description, key string) {
	if key == "" {
		delete(desc.Extra, "translation_key")
		return
	}
	if desc.Extra == nil {
		desc.Extra = map[string]any{}
	}
	desc.Extra["translation_key"] = key
}
