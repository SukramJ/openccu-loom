// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/projection"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestDataPointListingPlaneListsLastSeen pins the REST plane's device-level
// entry: the "last seen" time, published on the device resource under
// availability.LastRefreshed.
func TestDataPointListingPlaneListsLastSeen(t *testing.T) {
	t.Parallel()
	dev := device.New(device.Config{Address: "0001ABCD", InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Model: "HmIP-STH"})
	view, err := NewDataPointListingPlane(nil).Project(context.Background(), "ccu-01", nil, dev)
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	for _, e := range view.Entries {
		if e.Kind != ListingKindDevice || e.Key != ListingKeyLastSeen {
			continue
		}
		if e.Channel != device.ChannelNumberDevice || e.Verdict != projection.VerdictPublished ||
			e.Identity[ListingIdentityPath] != "/api/v1/devices/0001ABCD" ||
			e.Identity[ListingIdentityField] != "availability.LastRefreshed" {
			t.Fatalf("last_seen entry = %+v", e)
		}
		return
	}
	t.Fatalf("no last_seen entry in %+v", view.Entries)
}
