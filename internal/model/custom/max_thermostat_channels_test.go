// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package custom

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestMAXThermostatsBindTheirClimateChannel drives the MAX! thermostats through
// the production catalogue with the channel layout Homegear describes for them
// (Homegear-MAX 19b48df, misc/Device Description Files/BC-RT-TRX-CyG-2.xml and
// BC-TC-C-WM-4.xml). Their climate channel has a type of its own; without it in
// the RfThermostat schema the devices get no climate data point.
func TestMAXThermostatsBindTheirClimateChannel(t *testing.T) {
	t.Parallel()

	radiator := map[int]string{
		0: "MAINTENANCE",
		1: "CLIMATECONTROL_TRANSCEIVER",
		3: "CLIMATECONTROL_RECEIVER",
		4: "WINDOW_SWITCH_RECEIVER",
	}
	wall := map[int]string{
		0: "MAINTENANCE",
		1: "CLIMATECONTROL_TRANSCEIVER",
		4: "WINDOW_SWITCH_RECEIVER",
	}
	tests := []struct {
		model  string
		layout map[int]string
	}{
		{model: "BC-RT-TRX-CyG", layout: radiator},
		{model: "BC-RT-TRX-CyG-2", layout: radiator},
		{model: "BC-RT-TRX-CyG-3", layout: radiator},
		{model: "BC-RT-TRX-CyN", layout: radiator},
		{model: "BC-TC-C-WM-2", layout: wall},
		{model: "BC-TC-C-WM-4", layout: wall},
	}

	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			t.Parallel()

			r := NewRegistry()
			RegisterProfiles(r)
			ctor, captured := fakeCtor("RfThermostat")
			r.MustRegisterConstructor("RfThermostat", ctor)

			dev := device.New(device.Config{
				InterfaceID:  "BidCos-RF",
				Interface:    hmenum.InterfaceBidCosRF,
				Address:      "0001MX",
				Model:        tt.model,
				ProductGroup: hmenum.ProductGroupHM,
			})
			for no, channelType := range tt.layout {
				dev.AddChannel("0001MX:"+itoaSmall(no), no, channelType, hmenum.ParamsetKeyValues)
			}

			if err := CreateCustomDataPoints(dev, r); err != nil {
				t.Fatalf("CreateCustomDataPoints: %v", err)
			}
			if len(*captured) != 1 {
				t.Fatalf("got %d climate data points, want 1", len(*captured))
			}
			if got := (*captured)[0].channel.Number; got != 1 {
				t.Errorf("climate bound to channel %d, want 1", got)
			}
		})
	}
}
