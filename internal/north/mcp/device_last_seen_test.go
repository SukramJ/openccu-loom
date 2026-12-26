// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp_test

import (
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestGetDeviceCarriesLastSeen pins the device's "last seen" time on the
// MCP device summary: absent while the device was never observed, and the
// exact time of its latest report once it was.
func TestGetDeviceCarriesLastSeen(t *testing.T) {
	devs, lamp, _ := makeDeviceFixture()
	cs := connect(t, mcp.Deps{Centrals: &fakeCentrals{names: []string{"ccu1", "ccu2"}}, Devices: devs})
	defer cs.Close()

	type out struct {
		Device struct {
			LastSeen *time.Time `json:"last_seen"`
		} `json:"device"`
	}
	var before out
	unmarshalStructured(t, callTool(t, cs, "get_device", map[string]any{"address": "ADDR001"}), &before)
	if before.Device.LastSeen != nil {
		t.Fatalf("last_seen = %v before any observation, want absent", before.Device.LastSeen)
	}

	ch := lamp.AddChannel("ADDR001:3", 3, "SWITCH_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	key, err := hmtypes.NewDataPointKey("HmIP-RF", "ADDR001:3", hmenum.ParamsetKeyValues, "STATE")
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	dp := generic.NewBinarySensor(generic.Spec{Key: key, Descriptor: hmproto.ParameterData{}, CentralName: "ccu1"})
	ch.Put(dp)
	at := time.Date(2030, 5, 1, 10, 0, 0, 0, time.UTC)
	dp.OnEventAt(true, at)

	var after out
	unmarshalStructured(t, callTool(t, cs, "get_device", map[string]any{"address": "ADDR001"}), &after)
	if after.Device.LastSeen == nil || !after.Device.LastSeen.Equal(at) {
		t.Fatalf("last_seen = %v, want %v", after.Device.LastSeen, at)
	}
}
