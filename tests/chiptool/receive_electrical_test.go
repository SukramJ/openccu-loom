// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

//go:build chiptool

package chiptool

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/chiptool/harness"
)

// TestReceive_ElectricalPowerMeasurement exercises ElectricalPowerMeasurement
// (0x0090) on HmIP-BSM in both directions: a device-originated POWER push must
// show in the ActivePower a controller's subscription is primed with, and a
// controller write must be rejected (the cluster is read-only).
//
// The electrical parameters of the BSM's meter channel share one
// ElectricalSensor endpoint (matteradapter.ElectricalGroupDPKey). That a push
// also marks ActivePower as changed is not measured here, see
// [harness.AwaitProactiveReport].
func TestReceive_ElectricalPowerMeasurement(t *testing.T) {
	b := requireBridge(t)
	eps := discoverEndpointsWith(t, b, 0x0090, 0)
	if len(eps) == 0 {
		t.Skip("no ElectricalPowerMeasurement endpoint — godevccu fleet lacks a HmIP-BSM device")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// Prefer the POWER row: the resolve works per device, and the injection
	// has to name the channel and parameter POWER lives on.
	address, dpKey, ok := b.ResolveCCUAddress(ctx, t, eps[0], 0x0090, "POWER")
	if !ok {
		t.Fatalf("could not resolve CCU address for ElectricalPowerMeasurement endpoint %d", eps[0])
	}

	// Pick the endpoint whose ActivePower tracks the POWER parameter: fire
	// it once and take the endpoint that shows it. Another metering device's
	// endpoint would serve the cluster too, and endpoint numbers depend on
	// the store's history, so the lowest one need not be the right one.
	ep, ok := electricalEndpointFor(ctx, t, b, eps,
		"electricalpowermeasurement", "active-power",
		func() error { return b.CCU.FireDeviceEvent(address, dpKey, 100.0) },
		func(out string) bool {
			v, ok := harness.FindAttrInt(out, "ActivePower")
			return ok && v == 100000
		})
	if !ok {
		t.Fatalf("no ElectricalPowerMeasurement endpoint in %v reflects the injected POWER value", eps)
	}

	// SEND — negative. Every attribute of the cluster is read-only, so the
	// write is answered with UNSUPPORTED_WRITE (go-fabric
	// cluster/measurement/definitions.go, refuseWrite).
	t.Run("send/active-power-write-rejected", func(t *testing.T) {
		out, _ := b.SharedCtl.WriteAttr(ctx, t, "electricalpowermeasurement", "active-power", "100000", ep)
		statusHex, ok := harness.WriteStatus(out)
		if !ok {
			t.Fatalf("no write status in chip-tool output:\n%s", out)
		}
		if statusHex != "0x88" {
			t.Fatalf("write ActivePower status = %s, want 0x88 (UNSUPPORTED_WRITE)\n%s", statusHex, out)
		}
	})

	// RECEIVE — a device-originated POWER push must reach the controller as
	// ActivePower (100 W → 100000 mW). AwaitProactiveReport fires first and
	// subscribes afterwards; the probe above fired the same value already, so
	// this cell shows the value is served and encoded, not that this push
	// caused a report.
	t.Run("receive/active-power", func(t *testing.T) {
		out, err := harness.AwaitProactiveReport(ctx, t, b.SharedCtl,
			"electricalpowermeasurement", "active-power", ep,
			func() error { return b.CCU.FireDeviceEvent(address, dpKey, 100.0) },
			func(out string) bool {
				v, ok := harness.FindAttrInt(out, "ActivePower")
				return ok && v == 100000
			},
			30*time.Second)
		if err != nil {
			t.Fatalf("await proactive ActivePower=100000: %v\n%s", err, out)
		}
	})
}

// TestReceive_ElectricalEnergyMeasurement is the ElectricalEnergyMeasurement
// (0x0091) counterpart of [TestReceive_ElectricalPowerMeasurement]: an
// ENERGY_COUNTER push on the meter channel must reach the controller as
// CumulativeEnergyImported, with the same read-only wire contract.
func TestReceive_ElectricalEnergyMeasurement(t *testing.T) {
	b := requireBridge(t)
	eps := discoverEndpointsWith(t, b, 0x0091, 0)
	if len(eps) == 0 {
		t.Skip("no ElectricalEnergyMeasurement endpoint — godevccu fleet lacks a HmIP-BSM device")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// Prefer the ENERGY_COUNTER row: inject against the channel and parameter
	// the counter lives on.
	address, dpKey, ok := b.ResolveCCUAddress(ctx, t, eps[0], 0x0091, "ENERGY_COUNTER")
	if !ok {
		t.Fatalf("could not resolve CCU address for ElectricalEnergyMeasurement endpoint %d", eps[0])
	}

	// Same endpoint disambiguation as the power test: pick the endpoint
	// whose CumulativeEnergyImported actually tracks ENERGY_COUNTER.
	// The probe matcher is value-only: a plain chip-tool READ renders
	// the EnergyMeasurementStruct differently than the report logger
	// (the strict "Data = …" shape below is report-specific), and the
	// injected 1'500'000 mWh is unambiguous within a single-attribute
	// read either way.
	ep, ok := electricalEndpointFor(ctx, t, b, eps,
		"electricalenergymeasurement", "cumulative-energy-imported",
		func() error { return b.CCU.FireDeviceEvent(address, dpKey, 1500.0) },
		func(out string) bool {
			return strings.Contains(out, "1500000")
		})
	if !ok {
		t.Fatalf("no ElectricalEnergyMeasurement endpoint in %v reflects the injected ENERGY_COUNTER value", eps)
	}

	// SEND — negative, answered as for ElectricalPowerMeasurement.
	// CumulativeEnergyImported's wire schema is EnergyMeasurementStruct,
	// so the write value is chip-tool's JSON struct form for field 0
	// ("Energy" -> "energy") — the server rejects it before ever
	// looking at the payload, so the exact field values are immaterial.
	t.Run("send/cumulative-energy-imported-write-rejected", func(t *testing.T) {
		out, _ := b.SharedCtl.WriteAttr(ctx, t, "electricalenergymeasurement", "cumulative-energy-imported", `{"energy": 1500000}`, ep)
		statusHex, ok := harness.WriteStatus(out)
		if !ok {
			t.Fatalf("no write status in chip-tool output:\n%s", out)
		}
		if statusHex != "0x88" {
			t.Fatalf("write CumulativeEnergyImported status = %s, want 0x88 (UNSUPPORTED_WRITE)\n%s", statusHex, out)
		}
	})

	// RECEIVE — an ENERGY_COUNTER push must reach the controller as
	// CumulativeEnergyImported (1500 Wh → 1500000 mWh); as for POWER, the
	// probe above fired the same value already.
	//
	// The match is on the path line chip-tool's DataModelLogger prints with
	// every attribute report, plus the mWh value: the struct's Energy field
	// stands on a nested line of its own.
	t.Run("receive/cumulative-energy-imported", func(t *testing.T) {
		out, err := harness.AwaitProactiveReport(ctx, t, b.SharedCtl,
			"electricalenergymeasurement", "cumulative-energy-imported", ep,
			func() error { return b.CCU.FireDeviceEvent(address, dpKey, 1500.0) },
			func(out string) bool {
				return strings.Contains(out, "Cluster: 0x0000_0091 Attribute 0x0000_0001") &&
					strings.Contains(out, "1500000")
			},
			30*time.Second)
		if err != nil {
			t.Fatalf("await proactive CumulativeEnergyImported=1500000: %v\n%s", err, out)
		}
	})
}

// electricalEndpointFor selects, among the endpoints advertising an
// electrical-measurement cluster, the one whose target attribute
// actually tracks the injected CCU parameter. fire pushes the
// device-originated value once; the candidates are then probed with a
// plain chip-tool read and the first endpoint whose output satisfies
// match wins. Returns false when no candidate reflects the value —
// that means the projection itself is broken, not the numbering, and
// callers should fail loudly.
func electricalEndpointFor(
	ctx context.Context, t *testing.T, b *harness.Bridge,
	eps []uint16, cluster, attr string,
	fire func() error, match func(out string) bool,
) (uint16, bool) {
	t.Helper()
	if err := fire(); err != nil {
		t.Fatalf("inject device-originated change: %v", err)
	}
	// Give the event a moment to propagate godevccu → daemon model.
	select {
	case <-time.After(500 * time.Millisecond):
	case <-ctx.Done():
		t.Fatalf("context done while settling: %v", ctx.Err())
	}
	probed := make(map[uint16]string, len(eps))
	for _, ep := range eps {
		out, err := b.SharedCtl.ReadAttr(ctx, t, cluster, attr, ep)
		if err != nil {
			probed[ep] = "read error: " + err.Error()
			continue
		}
		if match(out) {
			return ep, true
		}
		probed[ep] = out
	}
	// Self-diagnosing failure: dump what each candidate actually
	// answered so a matcher/format drift is attributable from the CI
	// log alone.
	for ep, out := range probed {
		if len(out) > 2000 {
			out = out[len(out)-2000:]
		}
		t.Logf("endpoint %d %s/%s probe output (tail):\n%s", ep, cluster, attr, out)
	}
	return 0, false
}
