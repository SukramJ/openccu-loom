// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package harness

import "testing"

func TestParseEndpointSource(t *testing.T) {
	t.Parallel()
	got, ok := parseEndpointSource("ccu|VCU1|2|generic|BUTTON")
	if want := (EndpointSource{DeviceAddress: "VCU1", ChannelNo: 2, DPKind: "generic", DPKey: "BUTTON"}); !ok || got != want {
		t.Errorf("parseEndpointSource = %+v, %t; want %+v", got, ok, want)
	}
	for _, key := range []string{"", "ccu|VCU1|2|generic", "ccu|VCU1|x|generic|BUTTON"} {
		if got, ok := parseEndpointSource(key); ok {
			t.Errorf("parseEndpointSource(%q) = %+v, want no source", key, got)
		}
	}
}

func TestPickExposureKeepsToTheEndpointsChannel(t *testing.T) {
	t.Parallel()
	const (
		swc   = 0x003B
		power = 0x0090
		batt  = 0x002F
	)
	row := func(ch int, key string, cluster uint32) ExposureItem {
		return ExposureItem{DeviceAddress: "VCU1", ChannelNo: ch, DPKey: key, Enabled: true, Clusters: []uint32{cluster}}
	}
	items := []ExposureItem{
		row(1, "PRESS_SHORT", swc), row(1, "PRESS_LONG", swc),
		row(2, "PRESS_SHORT", swc),
		row(6, "CURRENT", power), row(6, "POWER", power),
		row(0, "LOW_BAT", batt), row(3, "OPERATING_VOLTAGE", batt),
		{DeviceAddress: "VCU2", ChannelNo: 2, DPKey: "PRESS_SHORT", Enabled: true, Clusters: []uint32{swc}},
	}
	button2 := EndpointSource{DeviceAddress: "VCU1", ChannelNo: 2, DPKey: "BUTTON"}

	if got, err := pickExposure(items, button2, swc, nil); err != nil || got.ChannelNo != 2 {
		t.Errorf("second button = %+v, %v; want channel 2", got, err)
	}
	if got, err := pickExposure(items, button2, power, []string{"POWER"}); err != nil || got.DPKey != "POWER" {
		t.Errorf("meter of the device = %+v, %v; want POWER", got, err)
	}
	if got, err := pickExposure(items, button2, batt, nil); err == nil {
		t.Errorf("a cluster of two other channels resolved to %+v, want an error", got)
	}
	if got, err := pickExposure(items, button2, 0x0101, nil); err == nil {
		t.Errorf("a cluster nobody carries resolved to %+v, want an error", got)
	}
}
