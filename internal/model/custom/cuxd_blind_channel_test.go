// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package custom

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestCUxDBlindBindsItsDimmerChannel drives a CUxD blind through the production
// catalogue. CUxD reports the model HM-LC-Bl1-FM, but channel 1 has the type
// DIMMER. Without that type in the RfCover schema the device gets no cover data
// point.
func TestCUxDBlindBindsItsDimmerChannel(t *testing.T) {
	t.Parallel()

	r := NewRegistry()
	RegisterProfiles(r)
	ctor, captured := fakeCtor("RfCover")
	r.MustRegisterConstructor("RfCover", ctor)

	dev := device.New(device.Config{
		InterfaceID:  "CUxD",
		Interface:    hmenum.InterfaceCUxD,
		Address:      "CUX0400001",
		Model:        "HM-LC-Bl1-FM",
		ProductGroup: hmenum.ProductGroupHM,
	})
	dev.AddChannel("CUX0400001:0", 0, "MAINTENANCE", hmenum.ParamsetKeyValues)
	dev.AddChannel("CUX0400001:1", 1, "DIMMER", hmenum.ParamsetKeyValues)

	if err := CreateCustomDataPoints(dev, r); err != nil {
		t.Fatalf("CreateCustomDataPoints: %v", err)
	}
	if len(*captured) != 1 {
		t.Fatalf("got %d cover data points, want 1", len(*captured))
	}
	if got := (*captured)[0].channel.Number; got != 1 {
		t.Errorf("cover bound to channel %d, want 1", got)
	}
}
