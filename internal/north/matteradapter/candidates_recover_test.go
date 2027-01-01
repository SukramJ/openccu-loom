// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package matteradapter_test

import (
	"testing"

	"thingfabric.dev/go-fabric/surface"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/matteradapter"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// panickingCustomDP models a structurally-incomplete device — e.g. a custom
// light whose LEVEL data point never materialised, leaving a nil embedded
// pointer that a promoted accessor dereferences. Its DataPointKey has no
// parameter, so the candidate-label helper falls through to Name(), which
// panics like the real nil-embed deref.
type panickingCustomDP struct{}

func (p *panickingCustomDP) DataPointKey() hmtypes.DataPointKey { return hmtypes.DataPointKey{} }

func (p *panickingCustomDP) Name() string {
	panic("simulated nil embedded-pointer dereference in an incomplete custom device")
}

// TestCollectCandidates_SkipsPanickingDevice guarantees that one
// structurally-broken device does not crash the whole exposable enumeration:
// it is skipped, and every healthy device in the same batch still surfaces.
//
// The device it stands for is a custom colour light whose LEVEL data point
// never materialised: Name(), promoted from a nil embedded *generic.Float,
// panics. Unrecovered inside CollectCandidates, that would take the whole
// selection list with it.
func TestCollectCandidates_SkipsPanickingDevice(t *testing.T) {
	t.Parallel()

	broken := device.New(device.Config{Address: "BROKEN:0", Model: "HmIP-LSC"})
	bch := broken.AddChannel("BROKEN:1", 1, "RGBW", hmenum.ParamsetKeyValues)
	bch.SetCustomDataPoint(&panickingCustomDP{})

	healthy := device.New(device.Config{Address: "OK:0", Name: "Test Switch", Model: "HmIP-PS"})
	hch := healthy.AddChannel("OK:1", 1, "SWITCH_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	hch.SetCustomDataPoint(&mappableDP{
		key:     hmtypes.DataPointKey{Parameter: "STATE"},
		devType: 0x0100,
		cluster: 0x0006,
	})

	var got []matteradapter.Candidate
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("CollectCandidates panicked on a broken device instead of skipping it: %v", r)
			}
		}()
		got = matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "central", []*device.Device{broken, healthy})
	}()

	if len(got) != 1 {
		t.Fatalf("want exactly 1 candidate (broken skipped, healthy kept), got %d: %+v", len(got), got)
	}
	if got[0].Key.DeviceAddress != "OK:0" {
		t.Fatalf("healthy candidate missing after skipping the broken one; got device %q", got[0].Key.DeviceAddress)
	}
}
