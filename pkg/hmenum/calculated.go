// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// CalculatedParameter identifies virtual parameters computed inside
// openccu-loom from raw CCU values — they are never transmitted to or
// from the CCU itself.
type CalculatedParameter string

// CalculatedParameter values.
const (
	// CalculatedParameterApparentTemperature is the "feels-like"
	// temperature derived from air temperature, humidity, and wind.
	CalculatedParameterApparentTemperature CalculatedParameter = "APPARENT_TEMPERATURE"
	// CalculatedParameterDewPoint is the temperature at which
	// moisture begins to condense.
	CalculatedParameterDewPoint CalculatedParameter = "DEW_POINT"
	// CalculatedParameterDewPointSpread is the difference between
	// the current temperature and the dew-point temperature.
	CalculatedParameterDewPointSpread CalculatedParameter = "DEW_POINT_SPREAD"
	// CalculatedParameterEnthalpy is the thermodynamic enthalpy of
	// moist air.
	CalculatedParameterEnthalpy CalculatedParameter = "ENTHALPY"
	// CalculatedParameterFrostPoint is the temperature at which frost
	// forms, the counterpart of the dew point below freezing.
	CalculatedParameterFrostPoint CalculatedParameter = "FROST_POINT"
	// CalculatedParameterIntrusionAlarm is true while a smoke detector
	// sounds because of an intrusion: it is mapped from the intrusion value
	// of SMOKE_DETECTOR_ALARM_STATUS, not from contacts or motion
	// detectors (internal/model/calculated/derived_binary.go).
	CalculatedParameterIntrusionAlarm CalculatedParameter = "INTRUSION_ALARM"
	// CalculatedParameterOperatingVoltageLevel is the battery-voltage
	// level in percent (0–100), between the low-battery limit and the
	// maximum voltage.
	CalculatedParameterOperatingVoltageLevel CalculatedParameter = "OPERATING_VOLTAGE_LEVEL"
	// CalculatedParameterSmokeAlarm is true while the
	// SMOKE_DETECTOR_ALARM_STATUS of a smoke detector names a smoke alarm.
	CalculatedParameterSmokeAlarm CalculatedParameter = "SMOKE_ALARM"
	// CalculatedParameterVaporConcentration is the absolute humidity
	// in g/m³.
	CalculatedParameterVaporConcentration CalculatedParameter = "VAPOR_CONCENTRATION"
	// CalculatedParameterWindowOpen is the open/closed state derived
	// from the multi-valued STATE of a rotary handle sensor.
	CalculatedParameterWindowOpen CalculatedParameter = "WINDOW_OPEN"
)

// String returns the wire representation.
func (c CalculatedParameter) String() string { return string(c) }
