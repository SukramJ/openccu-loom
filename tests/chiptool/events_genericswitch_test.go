// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

//go:build chiptool

package chiptool

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/chiptool/harness"
)

// TestSendReceive_GenericSwitch covers the GenericSwitch (Switch, 0x003B)
// cluster — HmIP button/action DPs surfaced through a button channel
// (HmIP-BSM ch1/2). It differs from every other row of
// notes/contributor/chiptool-send-receive-matrix.md in two ways:
//
//   - It is EVENT-driven, not attribute-driven. A button press leaves no
//     value to read back once the button is released, so the
//     read-reflection AwaitProactiveReport path cannot observe it. The
//     RECEIVE cells instead drive a PERSISTENT chip-tool interactive event
//     listener (Controller.SubscribeEventInteractiveAndAwait): the single-command subscribe-event is a one-shot Subscribe-Init that exits
//     before an event fired afterwards arrives, so the subscription must live in
//     an interactive session across the injected press.
//   - The button channel's GenericSwitch endpoint is beyond the shared bridge's
//     wildcard-discovery truncation point, so this test brings up its own
//     isolated single-device bridge and enumerates the endpoint itself.
func TestSendReceive_GenericSwitch(t *testing.T) {
	chipBin := harness.RequireChipTool(t)
	b := harness.Start(t, chipBin, harness.Options{
		CASEEnabled: true,
		Devices:     []string{"HmIP-BSM"},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Light up the exposures so the button channel materialises a GenericSwitch
	// endpoint, then commission so the controller can subscribe to it.
	expCtx, expCancel := context.WithTimeout(ctx, 15*time.Second)
	if _, err := b.EnableAllExposures(expCtx); err != nil {
		t.Fatalf("enable exposures: %v", err)
	}
	expCancel()
	time.Sleep(1500 * time.Millisecond)

	ctl := harness.NewController(t, chipBin, 0x5201)
	out, err := ctl.PairFull(ctx, t, harness.PairTargetHost, b.MatterPort())
	if err != nil {
		t.Fatalf("commission: %v\n%s", err, out)
	}
	if !harness.PairingSuccess(out) {
		t.Fatalf("pairing did not report success:\n%s", out)
	}
	// Find every GenericSwitch (0x003B) endpoint via one wildcard server-list
	// read (per-EP reads accumulate CASE sessions).
	slOut, err := ctl.ReadAttr(ctx, t, "descriptor", "server-list", 0xFFFF)
	if err != nil {
		t.Fatalf("wildcard server-list: %v", err)
	}
	perEP := harness.ServerListIDsPerEndpoint(slOut)
	var eps []uint16
	for ep, clusters := range perEP {
		if harness.HasCluster(clusters, 0x003B) {
			eps = append(eps, ep)
		}
	}
	slices.Sort(eps)
	if len(eps) == 0 {
		t.Fatal("no GenericSwitch (0x003B) endpoint for HmIP-BSM's button channels")
	}

	// SEND — negative: Switch (0x003B) is server-to-client only. Every attribute
	// is read-only (Matter Application Clusters §1.13.5); the bridge answers
	// the write with UNSUPPORTED_WRITE (0x88).
	t.Run("send/current-position-rejected", func(t *testing.T) {
		out, _ := ctl.WriteAttr(ctx, t, "switch", "current-position", "1", eps[0])
		status, ok := harness.WriteStatus(out)
		if !ok {
			t.Fatalf("could not parse write status from output:\n%s", out)
		}
		if status != "0x88" {
			t.Fatalf("CurrentPosition write status = %s, want 0x88 (UNSUPPORTED_WRITE)\n%s", status, out)
		}
	})

	// RECEIVE — a simulated press must reach the controller as an InitialPress
	// event on the endpoint of the button that was pressed. HmIP-BSM has two
	// buttons, so each endpoint is driven through its own channel. The press
	// parameters of one channel share one endpoint, and each of them starts a
	// press cycle, which begins with InitialPress (model/generic/button.go,
	// ButtonGroup).
	exposures := b.FetchExposable(t)
	for _, ep := range eps {
		src, ok := b.EndpointSource(ctx, t, ep)
		if !ok {
			t.Fatalf("no source channel for GenericSwitch endpoint %d", ep)
		}
		var keys []string
		for _, it := range exposures {
			if it.Enabled && it.DeviceAddress == src.DeviceAddress && it.ChannelNo == src.ChannelNo &&
				harness.HasCluster(it.Clusters, 0x003B) {
				keys = append(keys, it.DPKey)
			}
		}
		if len(keys) == 0 {
			t.Fatalf("no press parameter exposed on %s (endpoint %d)", src.Address(), ep)
		}
		for _, key := range keys {
			t.Run(fmt.Sprintf("receive/initial-press/%s/%s", src.Address(), key), func(t *testing.T) {
				out, err := ctl.SubscribeEventInteractiveAndAwait(ctx, t, "switch", "initial-press", ep, 0, 90,
					func() error { return b.CCU.FireDeviceEvent(src.Address(), key, true) },
					func(out string) bool { return harness.EventReceived(out, ep, 0x003B, 0x01) },
					30*time.Second)
				if err != nil {
					t.Fatalf("await InitialPress on endpoint %d: %v\n%s", ep, err, out)
				}
			})
		}
	}
}
