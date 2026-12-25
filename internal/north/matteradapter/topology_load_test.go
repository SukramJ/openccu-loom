// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package matteradapter_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/matteradapter"

	"thingfabric.dev/go-fabric/datatype"
)

// TestAssemble_LargeFleet600Endpoints assembles a fleet of 200 devices with
// three channels each, the size ADR 0012 names as its endpoint topology risk.
// Endpoint numbers are 16 bits wide, so a node can hold more than 256; the test
// takes assembly and lookup past that number.
//
// It fails on:
//   - an endpoint missing, or a number given twice or out of order;
//   - FindByID not finding a high number, or finding the root instead;
//   - a bridged endpoint without its Source.
func TestAssemble_LargeFleet600Endpoints(t *testing.T) {
	if testing.Short() {
		t.Skip("topology load test (skipped under -short)")
	}
	t.Parallel()
	ctx := context.Background()

	const (
		centralName = "ccu-large"
		devices     = 200
		channels    = 3
	)
	wantEndpoints := devices*channels + 2 // +2 for root (ID 0) + aggregator (ID 1)

	devs := make([]*device.Device, 0, devices)
	for d := range devices {
		dev := newDevice(fmt.Sprintf("LRG%05d", d), fmt.Sprintf("device-%d", d))
		for c := 1; c <= channels; c++ {
			chAddr := fmt.Sprintf("LRG%05d:%d", d, c)
			ch := addChannel(dev, chAddr, c)
			src := &stubEndpointSource{
				key:        dpKey(chAddr, "STATE"),
				deviceType: 0x010A, // OnOffPlugInUnit; concrete type irrelevant for the count.
			}
			ch.SetCustomDataPoint(src)
		}
		devs = append(devs, dev)
	}

	snap := matteradapter.DeviceSnapshot{CentralName: centralName, Devices: devs}
	a := matteradapter.New(validConfig(), nil)
	top, err := assembleDevicesWith(ctx, a, newFakeStore(), testEndpointConfig(), []matteradapter.DeviceSnapshot{snap})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	if got := len(top.Endpoints); got != wantEndpoints {
		t.Fatalf("len(Endpoints)=%d, want %d", got, wantEndpoints)
	}

	// Spot-check IDs across the > 256 boundary.
	// Bridged endpoints start at ID 2 (root=0, aggregator=1).
	for _, id := range []datatype.EndpointNumber{2, 255, 256, 257, 500, 600} {
		ep := top.FindByID(id)
		if ep == nil {
			t.Errorf("FindByID(%d) returned nil; topology should contain it", id)
			continue
		}
		if ep.ID != id {
			t.Errorf("FindByID(%d).ID=%d, mismatch", id, ep.ID)
		}
		if ep.IsRoot() {
			t.Errorf("FindByID(%d) returned root", id)
		}
		if ep.Source == nil {
			t.Errorf("FindByID(%d).Source is nil; expected stubEndpointSource", id)
		}
	}

	// Endpoint IDs must be unique and monotonic across the bridged
	// range. A regression in the ID assigner would surface here.
	seen := make(map[datatype.EndpointNumber]struct{}, wantEndpoints)
	var prev datatype.EndpointNumber
	for i, ep := range top.Endpoints {
		if _, dup := seen[ep.ID]; dup {
			t.Fatalf("duplicate endpoint ID %d at index %d", ep.ID, i)
		}
		seen[ep.ID] = struct{}{}
		if i > 0 && ep.ID <= prev {
			t.Fatalf("endpoint IDs not monotonic at index %d: prev=%d, this=%d", i, prev, ep.ID)
		}
		prev = ep.ID
	}
}

// TestAssemble_RejectEndpointIDOverflow assembles one device with a store
// whose next number is 0xFFFE, the last a bridged endpoint can have (0xFFFF
// is reserved). The endpoint must get neither 0 nor 0xFFFF. The numbering is
// the test's fakeStore's, and no second endpoint is assigned, so an overflow
// itself is not measured.
func TestAssemble_RejectEndpointIDOverflow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	const centralName = "ccu-overflow"

	dev := newDevice("OVF00001", "overflow-device")
	ch := addChannel(dev, "OVF00001:1", 1)
	src := &stubEndpointSource{
		key:        dpKey("OVF00001:1", "STATE"),
		deviceType: 0x010A,
	}
	ch.SetCustomDataPoint(src)

	snap := matteradapter.DeviceSnapshot{CentralName: centralName, Devices: []*device.Device{dev}}

	fs := newFakeStore()
	fs.nextID = 0xFFFE // next assignment would land on 0xFFFE; the one after that overflows.

	a := matteradapter.New(validConfig(), nil)
	top, err := assembleDevicesWith(ctx, a, fs, testEndpointConfig(), []matteradapter.DeviceSnapshot{snap})
	if err != nil {
		// Acceptable: the assigner refused to mint near the boundary.
		// The goal is "no silent wraparound" — log and move on.
		t.Logf("assignment near upper bound surfaced error (acceptable): %v", err)
		return
	}
	// If the assigner did mint, the resulting ID must be non-zero and
	// not 0xFFFF (Matter reserved). 0xFFFE is the legal last bridged ID.
	// Endpoints[2] is the first bridged endpoint (root=0, aggregator=1, bridged=2).
	if got := top.Endpoints[2].ID; got == 0 || got == 0xFFFF {
		t.Fatalf("assigned endpoint ID=0x%04X; must not be 0 or 0xFFFF", got)
	}
}
