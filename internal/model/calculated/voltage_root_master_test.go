// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package calculated_test

import (
	"encoding/json"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/calculated"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestOperatingVoltageLevelReadsLowBatLimitFromDeviceRoot covers the classic RF
// thermostats, which report BATTERY_STATE on a channel and declare
// LOW_BAT_LIMIT (2.0 to 2.5 V, default 2.1 V) in the MASTER paramset of the
// device itself. The sensor is created by the factory the device pipeline calls.
func TestOperatingVoltageLevelReadsLowBatLimitFromDeviceRoot(t *testing.T) {
	for _, model := range []string{"HM-CC-RT-DN", "HM-CC-RT-DN-BoM", "HM-TC-IT-WM-W-EU"} {
		t.Run(model, func(t *testing.T) {
			d := device.New(device.Config{InterfaceID: "BidCos-RF", Address: "ROOTLBL1", Model: model})
			root := d.EnsureRootChannel()
			ch := d.AddChannel("ROOTLBL1:4", 4, "CLIMATECONTROL_RT_TRANSCEIVER", hmenum.ParamsetKeyValues)

			limit := generic.NewFloat(generic.Spec{
				Key: hmtypes.DataPointKey{
					ChannelAddress: root.Address, ParamsetKey: hmenum.ParamsetKeyMaster,
					Parameter: string(hmenum.ParameterLowBatLimit),
				},
				Descriptor: hmproto.ParameterData{
					Type:       hmenum.ParameterTypeFloat,
					Operations: hmenum.OperationsRead | hmenum.OperationsWrite,
					Min:        json.RawMessage(`2.0`),
					Max:        json.RawMessage(`2.5`),
					Default:    json.RawMessage(`2.1`),
				},
			})
			limit.OnEvent(2.0)
			root.PutMaster(limit)

			battery := generic.NewFloatSensor(generic.Spec{
				Key: hmtypes.DataPointKey{ChannelAddress: ch.Address, Parameter: string(hmenum.ParameterBatteryState)},
				Descriptor: hmproto.ParameterData{
					Type:       hmenum.ParameterTypeFloat,
					Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
					Min:        json.RawMessage(`1.5`),
					Max:        json.RawMessage(`4.6`),
				},
			})
			ch.Put(battery)

			sensors := calculated.CreateCalculatedDataPoints(ch, model)
			if len(sensors) != 1 {
				t.Fatalf("got %d calculated sensors, want the battery level alone", len(sensors))
			}
			sensor, ok := sensors[0].(*calculated.OperatingVoltageLevelSensor)
			if !ok {
				t.Fatalf("got %T, want *OperatingVoltageLevelSensor", sensors[0])
			}

			// Two cells of 1.5 V: 2.5 V is half way between 2.0 V and 3.0 V.
			battery.OnEvent(2.5)
			if got, ok := sensor.Value(); !ok || got != 50 {
				t.Errorf("level = %v (observed %v), want 50", got, ok)
			}
			if def, ok := sensor.LowBatLimitDefault(); !ok || def != 2.1 {
				t.Errorf("default limit = %v (known %v), want 2.1", def, ok)
			}
			// A changed limit on the device root moves the level.
			limit.OnEvent(2.25)
			if got, _ := sensor.Value(); got >= 50 {
				t.Errorf("level = %v after the limit rose to 2.25 V, want less than 50", got)
			}
		})
	}
}
