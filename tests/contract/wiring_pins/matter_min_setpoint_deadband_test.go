// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package wiring_pins

import (
	"context"
	"testing"

	thermostatspec "thingfabric.dev/go-fabric/cluster/spec/thermostat"

	"thingfabric.dev/go-fabric/cluster/thermo"

	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// TestPin_ThermostatServer_MinSetpointDeadBand_Default pins that a freshly
// constructed HEAT+COOL+AUTO ThermostatServer reports MinSetpointDeadBand
// (attribute 0x0019) as 20 (= 2.0°C), matching the matter.js HEAD default
// in packages/model/src/standard/elements/thermostat-cluster.element.ts.
func TestPin_ThermostatServer_MinSetpointDeadBand_Default(t *testing.T) {
	t.Parallel()
	// The default configuration carries the setpoint limits the server
	// checks since go-fabric validates them in thermo.New (an all-zero
	// configuration cannot hold the AUTO deadband between its limits).
	cfg := thermo.DefaultThermostatConfig(interfaces.MatterProfile())
	cfg.Features = thermostatspec.FeatureHeating | thermostatspec.FeatureCooling | thermostatspec.FeatureAutoMode
	srv, err := thermo.NewThermostat(cfg)
	if err != nil {
		t.Fatalf("thermo.NewThermostat: %v", err)
	}
	v, ok := srv.MatterRead(context.Background(), thermostatspec.AttrMinSetpointDeadBand)
	if !ok {
		t.Fatal("MatterRead(MinSetpointDeadBand 0x0019): ok=false (AUTO feature is present)")
	}
	got, ok2 := v.(int8)
	if !ok2 {
		t.Fatalf("MatterRead(0x0019): expected int8, got %T", v)
	}
	if got != 20 {
		t.Errorf("MinSetpointDeadBand = %d (%.1f°C), want 20 (2.0°C)", got, float64(got)/10)
	}
}
