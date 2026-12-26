// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package harness

import (
	"fmt"
	"net"
	"testing"

	"sukramj.dev/godevccu/pkg/godevccu"
)

// DefaultDevices is the device fleet pre-loaded into every harness
// run. The set mirrors defaultMockDevices in
// tests/integration/godevccu.go so existing fixtures stay
// recognisable.
var DefaultDevices = []string{
	"HmIP-SWSD",  // Smoke detector — SMOKE_DETECTOR_ALARM_STATUS
	"HmIP-BWTH",  // Wall thermostat — climate domain
	"HmIP-BSM",   // Switch + power meter — switch + sensor channels
	"HmIP-BROLL", // Roller shutter — cover domain
}

// MockCCU is a running godevccu virtual CCU bound to OS-assigned
// ports. It is the south-bound substitute for an HmIP CCU in E2E
// tests.
type MockCCU struct {
	v *godevccu.VirtualCCU
}

// XMLRPCURL returns the XML-RPC endpoint URL.
func (m *MockCCU) XMLRPCURL() string {
	return fmt.Sprintf("http://%s/", m.v.XMLRPCAddr().String())
}

// JSONRPCURL returns the JSON-RPC endpoint URL, or "" if the mock
// runs in a Homegear personality where the JSON-RPC listener is not
// started.
func (m *MockCCU) JSONRPCURL() string {
	addr := m.v.JSONRPCAddr()
	if addr == nil {
		return ""
	}
	return fmt.Sprintf("http://%s/api/homematic.cgi", addr.String())
}

// jsonrpcPort extracts godevccu's JSON-RPC port for the daemon's
// CentralConfig.JSONRPCPort override. Returns 0 when the mock has
// no JSON-RPC listener (Homegear mode), in which case the daemon
// keeps the default port 80 — and JSON-RPC seeding will fail, as
// expected for a HOMEGEAR backend.
func jsonrpcPort(m *MockCCU) int {
	if m == nil || m.v == nil {
		return 0
	}
	addr, ok := m.v.JSONRPCAddr().(*net.TCPAddr)
	if !ok || addr == nil {
		return 0
	}
	return addr.Port
}

// XMLRPCPort returns the OS-assigned XML-RPC port, or 0 when the mock
// is not running. Tests that adopt this CCU over the REST API need the
// bare number for the `port` field of the central row.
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

// JSONRPCPort returns the OS-assigned JSON-RPC port, or 0 when the mock
// has no JSON-RPC listener.
func (m *MockCCU) JSONRPCPort() int { return jsonrpcPort(m) }

// StartCCU brings up an ADDITIONAL godevccu instance beside the one
// [Start] already runs, on its own OS-assigned ports and with its own
// t.Cleanup. It exists for the multi-CCU paths — above all the runtime
// adopt of a second CCU over `POST /api/v1/centrals` — where pointing a
// second central at the harness's own simulator would make the two
// share callback state. An empty devices slice loads [DefaultDevices].
func StartCCU(t *testing.T, devices []string) *MockCCU {
	t.Helper()
	return startMockCCU(t, devices, false, nil, false)
}

// StartCCUWithInterfaces is [StartCCU] for a CCU that runs one interface
// process per name in interfaces (for example "HmIP-RF" and "BidCos-RF"),
// each with its own listener and only the devices of its protocol family.
// Read the resolved ports back with [MockCCU.InterfacePort].
func StartCCUWithInterfaces(t *testing.T, devices, interfaces []string) *MockCCU {
	t.Helper()
	return startMockCCU(t, devices, false, interfaces, false)
}

// InterfacePort returns the OS-assigned XML-RPC port of one interface
// process, or 0 when the mock has no such listener.
func (m *MockCCU) InterfacePort(name string) int {
	if m == nil || m.v == nil {
		return 0
	}
	addr, ok := m.v.InterfaceAddr(name).(*net.TCPAddr)
	if !ok || addr == nil {
		return 0
	}
	return addr.Port
}

// V returns the underlying VirtualCCU. Tests that need to inject
// events or add devices at runtime (hot-plug tests) use this to
// drive godevccu's RPC surface directly.
func (m *MockCCU) V() *godevccu.VirtualCCU {
	if m == nil {
		return nil
	}
	return m.v
}

// Stop drops the listeners. Tests do not normally call this — Start
// registers a t.Cleanup that does it for them.
func (m *MockCCU) Stop() error {
	if m == nil || m.v == nil {
		return nil
	}
	return m.v.Stop()
}

// startMockCCU spins up a godevccu instance in CCU mode (auth
// enabled, JSON-RPC available) on OS-assigned ephemeral ports and
// registers a t.Cleanup that stops it.
func startMockCCU(t *testing.T, devices []string, notReady bool, interfaces []string, withoutValueChange bool) *MockCCU {
	t.Helper()
	if len(devices) == 0 {
		devices = DefaultDevices
	}
	var ports map[string]int
	if len(interfaces) > 0 {
		ports = make(map[string]int, len(interfaces))
		for _, name := range interfaces {
			ports[name] = godevccu.EphemeralPort
		}
	}
	v, err := godevccu.New(godevccu.Config{
		InterfacePorts: ports,
		Mode:           godevccu.BackendModeCCU,
		Host:           "127.0.0.1",
		XMLRPCPort:     godevccu.EphemeralPort,
		JSONRPCPort:    godevccu.EphemeralPort,
		Username:       "Admin",
		Password:       "",
		AuthEnabled:    true,
		Devices:        devices,
		Serial:         "GODEVCCU0001",
		SetupDefaults:  true,
		StartNotReady:  notReady,
		// A CCU whose firmware predates the ValueChange JSON-RPC methods.
		DisableValueChange: withoutValueChange,
		// A CCU answers an unknown paramset with -3 and an unknown device
		// with -2 (godevccu internal/ccu/faults.go, measured on CCU 3.87);
		// the simulator's -1 default is a code a client retries.
		//
		// A CCU without the ValueChange methods answers them the way it
		// answers any unknown method, with code 401 in its own error model
		// (OpenCCU-Base src/webui/www/api/homematic.cgi:94); the
		// simulator's JSON-RPC 2.0 default would send -32601 instead.
		Realism: godevccu.Realism{FaultCodes: true, ErrorModel: withoutValueChange},
	})
	if err != nil {
		t.Fatalf("godevccu.New: %v", err)
	}
	if err := v.Start(); err != nil {
		t.Fatalf("godevccu.Start: %v", err)
	}
	t.Cleanup(func() { _ = v.Stop() })

	if addr, ok := v.XMLRPCAddr().(*net.TCPAddr); !ok || addr == nil || addr.Port == 0 {
		_ = v.Stop()
		t.Fatalf("godevccu: ephemeral XML-RPC port not resolved: %v", v.XMLRPCAddr())
	}
	if addr, ok := v.JSONRPCAddr().(*net.TCPAddr); !ok || addr == nil || addr.Port == 0 {
		_ = v.Stop()
		t.Fatalf("godevccu: ephemeral JSON-RPC port not resolved: %v", v.JSONRPCAddr())
	}
	return &MockCCU{v: v}
}
