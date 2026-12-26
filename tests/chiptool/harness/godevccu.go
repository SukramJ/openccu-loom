// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package harness

import (
	"fmt"
	"net"

	"sukramj.dev/godevccu/pkg/godevccu"
)

// DefaultDevices is the device fleet the chip-tool suite uses by
// default. Each entry adds a Matter cluster or a wire shape, so the
// cluster reads have something to talk to; the line comments name it.
//
// The shared bridge keeps a MODERATE fleet on purpose: cluster/endpoint
// discovery reads one wildcard `descriptor server-list 0xFFFF`, whose report
// truncates once the bridged-endpoint count grows large, hiding later
// endpoints from every discoverEndpointsWith caller. HmIP-LSC (ColorControl),
// HmIP-FBL (tilt blind), HmIP-MOD-HO (garage), HmIP-STHO (temperature +
// humidity) and HmIP-SCTH230 (CO2 + temperature + humidity) are therefore not
// in it, and the tests that need one of them skip on the shared bridge (see
// notes/contributor/chiptool-send-receive-matrix.md).
var DefaultDevices = []string{
	"HmIP-SWSD",  // Smoke detector    → SmokeCOAlarm + PowerSource
	"HmIP-BWTH",  // Wall thermostat   → Thermostat + TemperatureMeasurement + RelativeHumidity
	"HmIP-BSM",   // Switch + meter    → OnOff + ElectricalPower/Energy
	"HmIP-BROLL", // Roller shutter   → WindowCovering (lift)
	"HmIP-PS",    // Plug-in switch    → OnOff
	"HmIP-BDT",   // Dimmer            → OnOff + LevelControl
	"HmIP-DLD",   // Door lock drive   → DoorLock
	"HmIP-SMI",   // Motion detector   → OccupancySensing (+ IlluminanceMeasurement)
	"HmIP-SWDO",  // Window/door contact → BooleanState
}

// MockCCU wraps a running godevccu instance bound to OS-assigned
// loopback ports.
type MockCCU struct {
	v *godevccu.VirtualCCU
}

// XMLRPCPort returns the XML-RPC TCP port the simulator listens on.
func (m *MockCCU) XMLRPCPort() int {
	if m == nil || m.v == nil {
		return 0
	}
	addr, ok := m.v.XMLRPCAddr().(*net.TCPAddr)
	if !ok || addr == nil {
		return 0
	}
	return addr.Port
}

// JSONRPCPort returns the JSON-RPC TCP port the simulator listens
// on, or 0 when the personality has no JSON-RPC listener.
func (m *MockCCU) JSONRPCPort() int {
	if m == nil || m.v == nil {
		return 0
	}
	addr, ok := m.v.JSONRPCAddr().(*net.TCPAddr)
	if !ok || addr == nil {
		return 0
	}
	return addr.Port
}

// Stop releases the simulator's listeners. The harness wires this
// into its cleanup; tests do not normally invoke it directly.
func (m *MockCCU) Stop() error {
	if m == nil || m.v == nil {
		return nil
	}
	return m.v.Stop()
}

// startMockCCUShared spins up a godevccu instance in CCU personality
// (auth enabled, XML-RPC + JSON-RPC active) on ephemeral loopback
// ports. The returned `stop` callback releases the listeners; the
// caller (the bridge bring-up's rollback chain) owns its invocation.
func startMockCCUShared(devices []string) (*MockCCU, func(), error) {
	if len(devices) == 0 {
		devices = DefaultDevices
	}
	v, err := godevccu.New(godevccu.Config{
		Mode:          godevccu.BackendModeCCU,
		Host:          "127.0.0.1",
		XMLRPCPort:    godevccu.EphemeralPort,
		JSONRPCPort:   godevccu.EphemeralPort,
		Username:      "Admin",
		Password:      "",
		AuthEnabled:   true,
		Devices:       devices,
		Serial:        "CHIPTOOLDEV001",
		SetupDefaults: true,
		// A CCU answers an unknown paramset with -3 and an unknown device
		// with -2 (godevccu internal/ccu/faults.go, measured on CCU 3.87);
		// the simulator's -1 default is a code a client retries.
		Realism: godevccu.Realism{FaultCodes: true},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("godevccu.New: %w", err)
	}
	if err := v.Start(); err != nil {
		return nil, nil, fmt.Errorf("godevccu.Start: %w", err)
	}
	return &MockCCU{v: v}, func() { _ = v.Stop() }, nil
}
