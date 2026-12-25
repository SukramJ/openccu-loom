// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package calculated

import "math"

// Published validity limits of the two formulas, in their published units.
const (
	windChillMaxFahrenheit = 50.0 // at or below
	windChillMinMph        = 3.0  // above
	heatIndexMinFahrenheit = 80.0 // lowest class of the heat index table

	kilometresPerMile = 1.609344
)

// ApparentTemperature returns the temperature the air feels like in °C,
// rounded to one decimal, from the air temperature in °C, the relative
// humidity in percent and the wind speed in km/h.
//
// It is the wind chill where that is defined, the heat index from 80 °F
// upward, and the air temperature itself in between. For dry air the heat
// index is lower than the air temperature; that is a property of the index,
// not an error. The second result is false when no finite value results.
func ApparentTemperature(temperature, humidity, windSpeed float64) (float64, bool) {
	fahrenheit := temperature*9/5 + 32
	mph := windSpeed / kilometresPerMile

	apparent := temperature
	switch {
	case fahrenheit <= windChillMaxFahrenheit && mph > windChillMinMph:
		apparent = (windChillFahrenheit(fahrenheit, mph) - 32) * 5 / 9
	case fahrenheit >= heatIndexMinFahrenheit:
		apparent = (heatIndexFahrenheit(fahrenheit, humidity) - 32) * 5 / 9
	}

	apparent = round1(apparent)
	if math.IsNaN(apparent) || math.IsInf(apparent, 0) {
		return 0, false
	}
	return apparent, true
}

// windChillFahrenheit is the wind chill formula of the US National Weather
// Service for t in °F and v in mph, defined for t <= 50 and v > 3.
//
// Source: https://www.weather.gov/safety/cold-wind-chill-chart
func windChillFahrenheit(t, v float64) float64 {
	p := math.Pow(v, 0.16)
	return 35.74 + 0.6215*t - 35.75*p + 0.4275*t*p
}

// heatIndexFahrenheit is the heat index regression of the US National Weather
// Service for t in °F and rh in percent. Its stated error is ±1.3 °F.
//
// Source: https://www.weather.gov/ama/heatindex, derived in
// https://www.weather.gov/media/ffc/ta_htindx.PDF
func heatIndexFahrenheit(t, rh float64) float64 {
	return -42.379 +
		2.04901523*t +
		10.14333127*rh -
		0.22475541*t*rh -
		0.00683783*t*t -
		0.05481717*rh*rh +
		0.00122874*t*t*rh +
		0.00085282*t*rh*rh -
		0.00000199*t*t*rh*rh
}
