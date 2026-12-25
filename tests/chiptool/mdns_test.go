// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

//go:build chiptool

package chiptool

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/chiptool/harness"
)

// TestMDNS_DiscoverCommissionable runs `chip-tool discover
// commissionables` against a bridge of its own and asserts that a
// commissionable record with the harness's vendor ID appears.
//
// The harness always advertises over zeroconf, because chip-tool needs the
// operational record after CASE; the other tests take the address from the
// harness instead of discovering it. This one is opt-in
// (`OPENCCU_LOOM_CHIPTOOL_MDNS=1`): it finds nothing on a host without
// working multicast, and it takes any commissionable node on the network
// for an answer.
func TestMDNS_DiscoverCommissionable(t *testing.T) {
	if os.Getenv(harness.EnableMDNSDiscoveryEnv) != "1" {
		t.Skipf("opt-in: set %s=1 to enable mDNS discovery", harness.EnableMDNSDiscoveryEnv)
	}
	chipBin := harness.RequireChipTool(t)

	// A bridge of its own is uncommissioned, so it advertises itself as
	// commissionable; the shared one is paired and does not.
	b := harness.Start(t, chipBin, harness.Options{
		CASEEnabled: false, // commissioning window only — no fabric needed
		EnableMDNS:  true,
	})
	if b.MDNS != "zeroconf" {
		t.Fatalf("harness did not switch to zeroconf advertiser (got %q)", b.MDNS)
	}

	// Fresh chip-tool with its own KVS — `discover commissionables`
	// does not need a paired controller, but a clean KVS dodges
	// state from previous runs.
	ctl := harness.NewController(t, chipBin, 0x4000)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	out, _ := ctl.Discover(ctx, t, 15*time.Second)
	// Check the markers rather than the exit status. They are the lines
	// connectedhomeip logs for a discovered node (src/lib/dnssd/Types.h,
	// CommissionNodeData::LogDetail).
	if !strings.Contains(out, "Discovered") && !strings.Contains(out, "Vendor ID:") {
		t.Errorf("chip-tool found no commissionable records:\n%s", out)
	}
	// Vendor ID 0xFFF1 = 65521 (matches harness config).
	if !strings.Contains(out, "65521") && !strings.Contains(out, "0xFFF1") {
		t.Errorf("commissionable record missing harness Vendor ID 0xFFF1:\n%s", out)
	}
}
