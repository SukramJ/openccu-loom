// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from Home Assistant, Copyright The Home Assistant Authors, Apache-2.0.

package mqtt

import (
	"github.com/SukramJ/openccu-loom/internal/parameter"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// HA `device_class` mappings keyed on [hmenum.Quantity]. The discovery
// builder consults these before its table of parameter names
// ([deviceClassFor]), so one quantity classification feeds every plane.

var quantityToSensorDeviceClass = map[hmenum.Quantity]string{
	hmenum.QuantityCO2:            "carbon_dioxide",
	hmenum.QuantityCurrent:        "current",
	hmenum.QuantityEnergy:         "energy",
	hmenum.QuantityEnum:           "enum",
	hmenum.QuantityFrequency:      "frequency",
	hmenum.QuantityGas:            "gas",
	hmenum.QuantityHumidity:       "humidity",
	hmenum.QuantityIlluminance:    "illuminance",
	hmenum.QuantityPM1:            "pm1",
	hmenum.QuantityPM10:           "pm10",
	hmenum.QuantityPM25:           "pm25",
	hmenum.QuantityPower:          "power",
	hmenum.QuantityPressure:       "atmospheric_pressure",
	hmenum.QuantitySignalStrength: "signal_strength",
	hmenum.QuantityTemperature:    "temperature",
	hmenum.QuantityVoltage:        "voltage",
	hmenum.QuantityVolumeFlowRate: "volume_flow_rate",
	hmenum.QuantityWindSpeed:      "wind_speed",
}

var quantityToBinarySensorDeviceClass = map[hmenum.Quantity]string{
	hmenum.QuantityBattery:   "battery",
	hmenum.QuantityDoor:      "door",
	hmenum.QuantityHeat:      "heat",
	hmenum.QuantityMoisture:  "moisture",
	hmenum.QuantityMotion:    "motion",
	hmenum.QuantityOccupancy: "occupancy",
	hmenum.QuantityOpening:   "opening",
	hmenum.QuantityPresence:  "presence",
	hmenum.QuantityProblem:   "problem",
	hmenum.QuantityRunning:   "running",
	hmenum.QuantitySafety:    "safety",
	hmenum.QuantitySmoke:     "smoke",
	hmenum.QuantityTamper:    "tamper",
	hmenum.QuantityWindow:    "window",
}

var quantityToSwitchDeviceClass = map[hmenum.Quantity]string{
	hmenum.QuantityOutlet: "outlet",
	hmenum.QuantitySwitch: "switch",
}

// valueBehaviorToStateClass renames the domain's value behaviour into Home
// Assistant's state_class vocabulary:
//
//   - "measurement"      — instantaneous reading (temperature, humidity,
//     voltage, RSSI, …)
//   - "total_increasing" — monotonically growing counter that may reset to
//     zero (energy meters)
//   - "total"            — cumulative value that can also decrease; the
//     domain's parameter table classifies no parameter this way.
//
// suggested_display_precision is deliberately not derived here — it comes
// from the HA entity registry (HARegistryDescription).
var valueBehaviorToStateClass = map[hmenum.ValueBehavior]string{
	hmenum.ValueBehaviorInstantaneous: "measurement",
	hmenum.ValueBehaviorCumulative:    "total",
	hmenum.ValueBehaviorMonotonic:     "total_increasing",
}

// resolveSensorDeviceClass returns the HA `device_class` for a given
// (deviceModel, parameter, unit) tuple: the class of the quantity the
// domain assigns ([parameter.MetadataFor]), empty when it assigns none.
func resolveSensorDeviceClass(deviceModel, param, unit string) string {
	md := parameter.MetadataFor(deviceModel, param, unit)
	if md.Quantity == hmenum.QuantityNone {
		return ""
	}
	return quantityToSensorDeviceClass[md.Quantity]
}

// resolveSensorStateClass mirrors [resolveSensorDeviceClass] for the
// HA `state_class` field. Returns empty when no value-behaviour
// classification applies.
func resolveSensorStateClass(deviceModel, param, unit string) string {
	md := parameter.MetadataFor(deviceModel, param, unit)
	if md.ValueBehavior == hmenum.ValueBehaviorNone {
		return ""
	}
	return valueBehaviorToStateClass[md.ValueBehavior]
}

// resolveBinarySensorDeviceClass returns the HA binary-sensor
// `device_class`. Device-and-parameter overrides take precedence
// over the bare parameter table.
func resolveBinarySensorDeviceClass(deviceModel, param string) string {
	q := parameter.BinarySensorQuantityFor(deviceModel, param)
	if q == hmenum.QuantityNone {
		return ""
	}
	return quantityToBinarySensorDeviceClass[q]
}

// resolveSwitchDeviceClass returns the HA switch `device_class` of the
// outlet and switch quantities. The domain's parameter tables assign neither
// quantity, so the result is empty today and the class of a switch comes
// from [HARegistryDescriptionLookup].
func resolveSwitchDeviceClass(deviceModel, param string) string {
	md := parameter.MetadataFor(deviceModel, param, "")
	if md.Quantity == hmenum.QuantityNone {
		return ""
	}
	return quantityToSwitchDeviceClass[md.Quantity]
}

// componentDeviceClass routes to the right Quantity-based resolver
// for the chosen HA component. Keeps the discovery builder one-liner
// and the per-component map definitions co-located.
func componentDeviceClass(comp HAComponent, deviceModel, param, unit string) string {
	switch comp {
	case HAComponentSensor:
		return resolveSensorDeviceClass(deviceModel, param, unit)
	case HAComponentBinarySensor:
		return resolveBinarySensorDeviceClass(deviceModel, param)
	case HAComponentSwitch:
		return resolveSwitchDeviceClass(deviceModel, param)
	default:
		// Light, Number, Cover, Lock, Climate, Valve, Siren, Select, Button,
		// Event, Update, Text do not use a Quantity-based device_class lookup.
		return ""
	}
}
