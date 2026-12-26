// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package custom

// StateChangeArg names an argument a state-change check can be asked
// about: whether a command that carries it would alter the data point.
// The values are lower-case string labels, so a payload key can be compared
// with them directly.
type StateChangeArg string

// StateChangeArg values, grouped by domain for readability.
const (
	// On/Off state — shared by Switch, Valve, Light, Siren.
	StateChangeArgOn  StateChangeArg = "on"
	StateChangeArgOff StateChangeArg = "off"

	// Light-specific.
	StateChangeArgBrightness      StateChangeArg = "brightness"
	StateChangeArgHsColor         StateChangeArg = "hs_color"
	StateChangeArgColorTempKelvin StateChangeArg = "color_temp_kelvin"
	StateChangeArgEffect          StateChangeArg = "effect"
	StateChangeArgOnTime          StateChangeArg = "on_time"
	StateChangeArgRampTime        StateChangeArg = "ramp_time"

	// Climate-specific.
	StateChangeArgTargetTemperature StateChangeArg = "target_temperature"
	StateChangeArgMode              StateChangeArg = "mode"
	StateChangeArgProfile           StateChangeArg = "profile"

	// Cover-specific.
	StateChangeArgClose        StateChangeArg = "close"
	StateChangeArgOpen         StateChangeArg = "open"
	StateChangeArgPosition     StateChangeArg = "position"
	StateChangeArgTiltClose    StateChangeArg = "tilt_close"
	StateChangeArgTiltOpen     StateChangeArg = "tilt_open"
	StateChangeArgTiltPosition StateChangeArg = "tilt_position"
	StateChangeArgVent         StateChangeArg = "vent"
)

// StateChangeArgs is a map of [StateChangeArg] keys to arbitrary values
// (any, because each key has its own value type: bool, number, colour pair,
// mode label).
//
// The profiles do not use it: their checks take typed arguments, either a
// single target (the IsStateChange methods) or a struct of the package
// (StateChangeArgs in cover and light).
type StateChangeArgs map[StateChangeArg]any
