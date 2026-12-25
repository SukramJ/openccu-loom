// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package calculated

import (
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Sensor is the common contract every calculated sensor (climate-derived,
// derived-binary, voltage-level, …) implements. North-bound adapters can
// register them by their stable [hmenum.CalculatedParameter] id and let
// Subscribe wire the underlying generic data points so updates flow into the
// sensor without every adapter knowing the per-sensor source list.
//
//   - CalculatedParameter names the derived parameter, e.g. DEW_POINT.
//   - Subscribe wires the source data points and returns the closure that
//     undoes it.
//   - IsRefreshed reports whether the sensor has emitted a value of its own.
//   - StateUncertain aggregates over the source data points; see
//     [sourceSink.StateUncertain].
//   - LoadDataPointValue asks loader for a fresh value of every source.
//
// `Subscribe` may be a no-op when the sensor has no auxiliary inputs — e.g. a
// derived-binary sensor that already wraps a single source DP in its
// constructor.
type Sensor interface {
	CalculatedParameter() hmenum.CalculatedParameter
	Subscribe(c *device.Channel) func()
	IsRefreshed() bool
	StateUncertain() bool
	// LoadDataPointValue triggers a CCU-side value refresh for all underlying
	// source data points. The loader function is invoked once per source
	// parameter with (channelAddress, parameterName) arguments. Implementations
	// iterate their registered source DPs and delegate the load to the supplied
	// function. A nil loader is a no-op.
	LoadDataPointValue(loader func(channelAddress, parameter string))
}

// Compile-time interface assertions. Failing the cast at build time is
// the right place to catch drift.
var (
	_ Sensor = (*DewPointSensor)(nil)
	_ Sensor = (*DewPointSpreadSensor)(nil)
	_ Sensor = (*FrostPointSensor)(nil)
	_ Sensor = (*VaporConcentrationSensor)(nil)
	_ Sensor = (*EnthalpySensor)(nil)
	_ Sensor = (*ApparentTemperatureSensor)(nil)
	_ Sensor = (*OperatingVoltageLevelSensor)(nil)
	_ Sensor = (*DerivedBinarySensor)(nil)
)
