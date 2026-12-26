// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package calculated

import (
	"math"
	"testing"
)

// chartTolerance covers the rounding of the charts to whole °F and of the
// result to 0.1 °C.
const chartTolerance = 0.5*5.0/9 + 0.05 + 1e-9

// regressionTolerance is the error the source states for the heat index
// regression, ±1.3 °F.
const regressionTolerance = 1.3 * 5.0 / 9

func celsiusOf(fahrenheit float64) float64 { return (fahrenheit - 32) * 5 / 9 }

func assertChartCell(t *testing.T, tempF, humidity, mph, wantF float64) {
	t.Helper()
	tolerance := chartTolerance
	if tempF == 90 && humidity == 70 {
		// The one cell the published regression does not round to: it gives
		// 105.9 °F, the chart prints 105.
		tolerance = regressionTolerance
	}
	got, ok := ApparentTemperature(celsiusOf(tempF), humidity, mph*1.609344)
	if want := celsiusOf(wantF); !ok || math.Abs(got-want) > tolerance {
		t.Errorf("%v °F, %v %%, %v mph = (%v °C, %v), chart says %v °F = %.2f °C",
			tempF, humidity, mph, got, ok, wantF, want)
	}
}

// Every cell of the chart on https://www.weather.gov/safety/cold-wind-chill-chart.
func TestApparentTemperatureMatchesWindChillChart(t *testing.T) {
	t.Parallel()
	temps := []float64{40, 35, 30, 25, 20, 15, 10, 5, 0, -5, -10, -15, -20, -25, -30, -35, -40, -45}
	rows := []struct {
		mph  float64
		want []float64
	}{
		{5, []float64{36, 31, 25, 19, 13, 7, 1, -5, -11, -16, -22, -28, -34, -40, -46, -52, -57, -63}},
		{10, []float64{34, 27, 21, 15, 9, 3, -4, -10, -16, -22, -28, -35, -41, -47, -53, -59, -66, -72}},
		{15, []float64{32, 25, 19, 13, 6, 0, -7, -13, -19, -26, -32, -39, -45, -51, -58, -64, -71, -77}},
		{20, []float64{30, 24, 17, 11, 4, -2, -9, -15, -22, -29, -35, -42, -48, -55, -61, -68, -74, -81}},
		{25, []float64{29, 23, 16, 9, 3, -4, -11, -17, -24, -31, -37, -44, -51, -58, -64, -71, -78, -84}},
		{30, []float64{28, 22, 15, 8, 1, -5, -12, -19, -26, -33, -39, -46, -53, -60, -67, -73, -80, -87}},
		{35, []float64{28, 21, 14, 7, 0, -7, -14, -21, -27, -34, -41, -48, -55, -62, -69, -76, -82, -89}},
		{40, []float64{27, 20, 13, 6, -1, -8, -15, -22, -29, -36, -43, -50, -57, -64, -71, -78, -84, -91}},
		{45, []float64{26, 19, 12, 5, -2, -9, -16, -23, -30, -37, -44, -51, -58, -65, -72, -79, -86, -93}},
		{50, []float64{26, 19, 12, 4, -3, -10, -17, -24, -31, -38, -45, -52, -60, -67, -74, -81, -88, -95}},
		{55, []float64{25, 18, 11, 4, -3, -11, -18, -25, -32, -39, -46, -54, -61, -68, -75, -82, -89, -97}},
		{60, []float64{25, 17, 10, 3, -4, -11, -19, -26, -33, -40, -48, -55, -62, -69, -76, -84, -91, -98}},
	}
	for _, row := range rows {
		if len(row.want) != len(temps) {
			t.Fatalf("%v mph: %d cells, want %d", row.mph, len(row.want), len(temps))
		}
		for i, want := range row.want {
			assertChartCell(t, temps[i], 50, row.mph, want)
		}
	}
}

// Every cell of the chart on https://www.weather.gov/ama/heatindex; the
// chart leaves the hottest, most humid corner empty.
func TestApparentTemperatureMatchesHeatIndexChart(t *testing.T) {
	t.Parallel()
	const firstTemp, tempStep = 80, 2
	rows := []struct {
		humidity float64
		want     []float64
	}{
		{40, []float64{80, 81, 83, 85, 88, 91, 94, 97, 101, 105, 109, 114, 119, 124, 130, 136}},
		{45, []float64{80, 82, 84, 87, 89, 93, 96, 100, 104, 109, 114, 119, 124, 130, 137}},
		{50, []float64{81, 83, 85, 88, 91, 95, 99, 103, 108, 113, 118, 124, 131, 137}},
		{55, []float64{81, 84, 86, 89, 93, 97, 101, 106, 112, 117, 124, 130, 137}},
		{60, []float64{82, 84, 88, 91, 95, 100, 105, 110, 116, 123, 129, 137}},
		{65, []float64{82, 85, 89, 93, 98, 103, 108, 114, 121, 128, 136}},
		{70, []float64{83, 86, 90, 95, 100, 105, 112, 119, 126, 134}},
		{75, []float64{84, 88, 92, 97, 103, 109, 116, 124, 132}},
		{80, []float64{84, 89, 94, 100, 106, 113, 121, 129}},
		{85, []float64{85, 90, 96, 102, 110, 117, 126, 135}},
		{90, []float64{86, 91, 98, 105, 113, 122, 131}},
		{95, []float64{86, 93, 100, 108, 117, 127}},
		{100, []float64{87, 95, 103, 112, 121, 132}},
	}
	for _, row := range rows {
		for i, want := range row.want {
			assertChartCell(t, float64(firstTemp+tempStep*i), row.humidity, 0, want)
		}
	}
	// The page's own example for dry air: the index is below the air temperature.
	assertChartCell(t, 100, 15, 0, 96)
}

func TestApparentTemperatureRangeBoundaries(t *testing.T) {
	t.Parallel()
	threeMph := 3 * 1.609344
	for _, tc := range []struct {
		name                        string
		temperature, humidity, wind float64
		passThrough                 bool
	}{
		{"50 °F is still wind chill", 10, 50, 20, false},
		{"just above 50 °F", 10.1, 50, 20, true},
		{"3 mph is not yet wind chill", 0, 50, threeMph, true},
		{"above 3 mph", 0, 50, 5, false},
		{"calm and cold", -20, 50, 0, true},
		{"between the ranges, strong wind", 18, 50, 60, true},
		{"between the ranges, humid", 26.6, 100, 0, true},
		{"80 °F is already heat index", celsiusOf(80), 100, 0, false},
		{"wind does not switch the heat index off", 30, 80, 40, false},
	} {
		got, ok := ApparentTemperature(tc.temperature, tc.humidity, tc.wind)
		if !ok || (got == round1(tc.temperature)) != tc.passThrough {
			t.Errorf("%s: got (%v, %v), pass-through want %v", tc.name, got, ok, tc.passThrough)
		}
	}
}

func TestApparentTemperatureRoundsToOneDecimal(t *testing.T) {
	t.Parallel()
	if got, ok := ApparentTemperature(18.26, 50, 0); !ok || got != 18.3 {
		t.Errorf("got (%v, %v), want (18.3, true)", got, ok)
	}
}

func TestApparentTemperatureRejectsNonFiniteResults(t *testing.T) {
	t.Parallel()
	nan, inf := math.NaN(), math.Inf(1)
	for _, in := range [][3]float64{
		{nan, 50, 10},
		{inf, 50, 10},
		{-inf, 50, 10},
		{-inf, 50, 0},
		{30, nan, 0},
		{30, inf, 0},
		{0, 50, inf},
		{math.MaxFloat64, 50, 0},
	} {
		if got, ok := ApparentTemperature(in[0], in[1], in[2]); ok || got != 0 {
			t.Errorf("%v: got (%v, %v), want (0, false)", in, got, ok)
		}
	}
}
