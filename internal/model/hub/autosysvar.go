// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub

import "strings"

// AutoSysvarKind classifies a CCU-auto-generated system variable by what it
// measures. A CCU creates these itself — the operator never names them — and
// their names carry fixed tokens that say what the value is.
type AutoSysvarKind string

// The auto-generated sysvar kinds a CCU produces.
const (
	// AutoSysvarEnergyCounter is cumulative consumed energy.
	AutoSysvarEnergyCounter AutoSysvarKind = "energy_counter_total"
	// AutoSysvarEnergyCounterToday is the energy consumed since midnight.
	AutoSysvarEnergyCounterToday AutoSysvarKind = "energy_counter_today"
	// AutoSysvarEnergyCounterYesterday is the previous day's consumed energy.
	AutoSysvarEnergyCounterYesterday AutoSysvarKind = "energy_counter_yesterday"
	// AutoSysvarEnergyCounterFeedIn is cumulative fed-in energy.
	AutoSysvarEnergyCounterFeedIn AutoSysvarKind = "energy_counter_feed_in_total"
	// AutoSysvarEnergyCounterFeedInToday is the energy fed in since midnight.
	AutoSysvarEnergyCounterFeedInToday AutoSysvarKind = "energy_counter_feed_in_today"
	// AutoSysvarEnergyCounterFeedInYesterday is the previous day's fed-in energy.
	AutoSysvarEnergyCounterFeedInYesterday AutoSysvarKind = "energy_counter_feed_in_yesterday"
	// AutoSysvarEnergyCounterGas is the cumulative gas volume of an
	// HM-ES-TX-WM; the CCU sums up GAS_ENERGY_COUNTER.
	AutoSysvarEnergyCounterGas AutoSysvarKind = "energy_counter_gas_total"
	// AutoSysvarEnergyCounterIEC is the cumulative energy an HM-ES-TX-WM reads
	// from an IEC meter; the CCU sums up IEC_ENERGY_COUNTER, which is in kWh.
	AutoSysvarEnergyCounterIEC AutoSysvarKind = "energy_counter_iec_total"
	// AutoSysvarRainCounter is cumulative rainfall since the counter began.
	AutoSysvarRainCounter AutoSysvarKind = "rain_counter_total"
	// AutoSysvarRainCounterToday is rainfall since midnight.
	AutoSysvarRainCounterToday AutoSysvarKind = "rain_counter_today"
	// AutoSysvarRainCounterYesterday is the previous day's rainfall.
	AutoSysvarRainCounterYesterday AutoSysvarKind = "rain_counter_yesterday"
	// AutoSysvarSunshineCounter is cumulative sunshine duration.
	AutoSysvarSunshineCounter AutoSysvarKind = "sunshine_counter_total"
	// AutoSysvarSunshineCounterToday is sunshine duration since midnight.
	AutoSysvarSunshineCounterToday AutoSysvarKind = "sunshine_counter_today"
	// AutoSysvarSunshineCounterYesterday is the previous day's sunshine.
	AutoSysvarSunshineCounterYesterday AutoSysvarKind = "sunshine_counter_yesterday"
)

// AutoSysvarClass is what the domain knows about an auto-generated sysvar:
// what it measures, in which unit, and whether it is counted as a total.
//
// Cumulative matters beyond presentation. A counter is read as
// a total over time; the same number read as an instantaneous sample produces
// a mean, which is wrong for every one of these and wrong silently — nothing
// errors, the statistic is simply not what it claims.
type AutoSysvarClass struct {
	// Kind names what the variable measures.
	Kind AutoSysvarKind
	// Unit is the CCU's unit for the value.
	Unit string
	// Cumulative reports whether the value is a total to be counted up
	// rather than sampled. Today and yesterday values belong here too:
	// they grow or are replaced at midnight.
	Cumulative bool
}

// autoSysvarTokens maps the CCU's fixed name tokens onto their class.
//
// Matching is by LONGEST matching token, because the base tokens are
// substrings of the specific ones (svEnergyCounter ⊂ svEnergyCounterFeedIn,
// svHmIPRainCounter ⊂ svHmIPRainCounterToday). A first-match scan would
// classify every specific variant as its base — today's rainfall reported as
// the all-time total, which is a plausible number and therefore not noticed.
//
// The energy day values are not the CCU's own: its scripts keep them as channel
// metadata. The Logic add-on of openccu-lite makes variables of them when it
// imports a CCU's counters, and names them in the CCU's manner.
var autoSysvarTokens = map[string]AutoSysvarClass{
	"svEnergyCounterFeedIn":          {AutoSysvarEnergyCounterFeedIn, "Wh", true},
	"svEnergyCounterGas":             {AutoSysvarEnergyCounterGas, "m³", true},
	"svEnergyCounterIEC":             {AutoSysvarEnergyCounterIEC, "kWh", true},
	"svEnergyCounter":                {AutoSysvarEnergyCounter, "Wh", true},
	"svEnergyCounterToday":           {AutoSysvarEnergyCounterToday, "Wh", true},
	"svEnergyCounterYesterday":       {AutoSysvarEnergyCounterYesterday, "Wh", true},
	"svEnergyCounterTodayFeedIn":     {AutoSysvarEnergyCounterFeedInToday, "Wh", true},
	"svEnergyCounterYesterdayFeedIn": {AutoSysvarEnergyCounterFeedInYesterday, "Wh", true},
	"svHmIPRainCounterToday":         {AutoSysvarRainCounterToday, "mm", true},
	"svHmIPRainCounterYesterday":     {AutoSysvarRainCounterYesterday, "mm", true},
	"svHmIPRainCounter":              {AutoSysvarRainCounter, "mm", true},
	"svHmIPSunshineCounterToday":     {AutoSysvarSunshineCounterToday, "min", true},
	"svHmIPSunshineCounterYesterday": {AutoSysvarSunshineCounterYesterday, "min", true},
	"svHmIPSunshineCounter":          {AutoSysvarSunshineCounter, "min", true},
}

// ClassifyAutoSysvar reports what an auto-generated sysvar name measures, or
// ok=false for an operator-named variable, which keeps its own name and
// carries no derivable semantics.
//
// Matching is case-sensitive: the CCU's tokens are fixed.
func ClassifyAutoSysvar(name string) (AutoSysvarClass, bool) {
	var (
		best   AutoSysvarClass
		bestLn int
	)
	for token, class := range autoSysvarTokens {
		if len(token) > bestLn && strings.Contains(name, token) {
			best, bestLn = class, len(token)
		}
	}
	return best, bestLn > 0
}
