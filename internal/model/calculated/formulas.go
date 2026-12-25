// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from thermal_comfort, Copyright 2019 dolezsa, 2019-2020 Federico Tartarini, MIT.

package calculated

import "math"

// DefaultPressureHPa is the fallback air pressure used by [Enthalpy]
// when the caller has no barometric measurement.
const DefaultPressureHPa = 1013.25

// DewPoint returns the dew-point temperature in °C. The steps are those of
// thermal_comfort (custom_components/thermal_comfort/sensor.py, dew_point), which
// names http://wahiduddin.net/calc/density_algorithms.htm as the origin of the
// formula: the saturation vapour pressure at the air temperature, times the
// relative humidity, turned back into the temperature it saturates at.
func DewPoint(temperature, humidity float64) (float64, bool) {
	if humidity <= 0 {
		// log(0 / 0.61078) is undefined; formula has no meaningful
		// output for zero humidity.
		if temperature == 0 {
			return 0, true
		}
		return 0, false
	}
	a0 := 373.15 / (273.15 + temperature)
	s := -7.90298 * (a0 - 1)
	s += 5.02808 * math.Log10(a0)
	s += -1.3816e-7 * (math.Pow(10, 11.344*(1-1/a0)) - 1)
	s += 8.1328e-3 * (math.Pow(10, -3.49149*(a0-1)) - 1)
	s += math.Log10(1013.246)
	vp := math.Pow(10, s-3) * humidity
	if vp <= 0 || 0.61078 <= 0 {
		return 0, false
	}
	td := math.Log(vp / 0.61078)
	divisor := 17.558 - td
	if divisor == 0 {
		return 0, false
	}
	res := (241.88 * td) / divisor
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return 0, false
	}
	return round1(res), true
}

// DewPointSpread returns the difference between the air temperature
// and the dew point (i.e. the safety margin against condensation).
func DewPointSpread(temperature, humidity float64) (float64, bool) {
	dew, ok := DewPoint(temperature, humidity)
	if !ok {
		return 0, false
	}
	return round2(temperature - dew), true
}

// Enthalpy returns the specific enthalpy of humid air in kJ/kg
// (relative to dry air) at the given pressure. Pass
// [DefaultPressureHPa] when no measurement is available.
func Enthalpy(temperature, humidity, pressureHPa float64) (float64, bool) {
	if pressureHPa <= 0 {
		return 0, false
	}
	eS := 6.112 * math.Exp((17.62*temperature)/(243.12+temperature))
	e := humidity / 100 * eS
	if pressureHPa-e <= 0 {
		return 0, false
	}
	r := 622 * e / (pressureHPa - e)
	h := 1.006*temperature + r*(2501+1.86*temperature)/1000
	if math.IsNaN(h) || math.IsInf(h, 0) {
		return 0, false
	}
	return round2(h), true
}

// FrostPoint returns the frost-point temperature in °C, by the formula
// thermal_comfort has (custom_components/thermal_comfort/sensor.py, frost_point).
func FrostPoint(temperature, humidity float64) (float64, bool) {
	dew, ok := DewPoint(temperature, humidity)
	if !ok {
		return 0, false
	}
	t := temperature + 273.15
	td := dew + 273.15
	if t <= 0 || 2954.61/t+2.193665*math.Log(t)-13.3448 == 0 {
		return 0, false
	}
	denom := 2954.61/t + 2.193665*math.Log(t) - 13.3448
	if denom == 0 {
		return 0, false
	}
	res := (td + 2671.02/denom - t) - 273.15
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return 0, false
	}
	return round1(res), true
}

// VaporConcentration returns the absolute water-vapor concentration in
// g/m³. The formula is thermal_comfort's absolute_humidity
// (custom_components/thermal_comfort/sensor.py), published at
// https://carnotcycle.wordpress.com/2012/08/04/how-to-convert-relative-humidity-to-absolute-humidity/.
func VaporConcentration(temperature, humidity float64) (float64, bool) {
	absT := temperature + 273.15
	if absT == 0 {
		return 0, false
	}
	v := 6.112 *
		math.Exp((17.67*temperature)/(243.5+temperature)) *
		humidity * 2.1674 / absT
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return round2(v), true
}

// OperatingVoltageLevel returns the battery-level percentage (0-100)
// derived from the current operating voltage and the two reference
// points lowBatLimit and voltageMax.
//
// The result is rounded to one decimal and clamped to 0..100. A reference
// pair whose maximum does not exceed the limit yields (0, false).
func OperatingVoltageLevel(operatingVoltage, lowBatLimit, voltageMax float64) (float64, bool) {
	if voltageMax <= lowBatLimit {
		return 0, false
	}
	pct := (operatingVoltage - lowBatLimit) / (voltageMax - lowBatLimit) * 100
	pct = round1(pct)
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return pct, true
}

// ---- private helpers ----

// round1 rounds v to one decimal place; see [roundHalfEven].
func round1(v float64) float64 { return roundHalfEven(v, 10) }

// round2 rounds v to two decimal places; see [roundHalfEven].
func round2(v float64) float64 { return roundHalfEven(v, 100) }

// roundHalfEven rounds v to 1/scale resolution using the round-half-to-even
// (banker's) rule. scale must be a positive power of ten (10 for 1 dp, 100
// for 2 dp, …). Half-way cases (e.g. 0.5 * scale) are rounded to the nearest
// even integer multiple of 1/scale. All other cases round to the nearest
// representable value, identical to math.Round.
//
// The half-way test runs on the scaled value, so the multiplication can turn a
// number just beside a tie into one: 2.675 becomes 267.5 and rounds to 2.68,
// where Python's round(2.675, 2) decides on the unscaled binary value and
// returns 2.67.
func roundHalfEven(v, scale float64) float64 {
	scaled := v * scale
	floor := math.Floor(scaled)
	diff := scaled - floor
	const half = 0.5
	switch {
	case diff < half:
		return floor / scale
	case diff > half:
		return (floor + 1) / scale
	default:
		// Exactly half: round to even.
		if math.Mod(floor, 2) == 0 {
			return floor / scale
		}
		return (floor + 1) / scale
	}
}
