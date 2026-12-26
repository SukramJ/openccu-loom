// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.
//
// The default data points every custom data point marks for creation.
// Hand-maintained — see ADR 0063.

package custom

import "github.com/SukramJ/openccu-loom/pkg/hmenum"

// DefaultDataPoints is the per-channel-offset table of generic data
// points every profile inherits unless
// [ProfileConfig.IncludeDefaultDataPoints] is false.
var DefaultDataPoints = map[int][]hmenum.Parameter{
	0: {
		hmenum.ParameterActualTemperature,
		hmenum.ParameterDutyCycle,
		hmenum.ParameterDutycycle,
		hmenum.ParameterLowBat,
		hmenum.ParameterLowbat,
		hmenum.ParameterOperatingVoltage,
		hmenum.ParameterRSSIDevice,
		hmenum.ParameterRSSIPeer,
		hmenum.ParameterSabotage,
		hmenum.ParameterTimeOfOperation,
	},
	2: {
		hmenum.ParameterBatteryState,
	},
	4: {
		hmenum.ParameterBatteryState,
	},
}
