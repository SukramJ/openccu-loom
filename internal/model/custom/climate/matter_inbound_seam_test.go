// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package climate

import "thingfabric.dev/go-fabric/cluster/thermo"

// The Climate reaches the kit's Thermostat server through structural
// interfaces asserted on Device.Server, so a changed setter signature in
// go-fabric would not fail the build: the assertion would answer false and
// every inbound value would be dropped silently. These lines make that
// drift a compile error.
var (
	_ thermostatInbound       = (*thermo.ThermostatServer)(nil)
	_ thermostatExtrasInbound = (*thermo.ThermostatServer)(nil)
)
