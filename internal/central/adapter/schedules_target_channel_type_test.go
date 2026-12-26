// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/weekprofile"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// TestPutSimpleScheduleSendsTheTargetChannelsInTheDeclaredType verifies the
// type of the TARGET_CHANNELS mask on the wire, for the used slot and for a
// cleared one. HmIP-DRG-DALI declares the field as a STRING with a maximum of
// 281474976710655 (48 bits); the switching actuators declare an INTEGER.
func TestPutSimpleScheduleSendsTheTargetChannelsInTheDeclaredType(t *testing.T) {
	t.Parallel()
	const address, channel = "VCU7338277", "VCU7338277:49"
	for name, tc := range map[string]struct {
		declared     hmenum.ParameterType
		used, unused any
	}{
		"string":  {hmenum.ParameterTypeString, "140737488355329", "0"},
		"integer": {hmenum.ParameterTypeInteger, 1<<47 | 1, 0},
	} {
		unit, err := central.New(central.Config{Name: "ccu"})
		if err != nil {
			t.Fatalf("central.New: %v", err)
		}
		reg := central.NewRegistry()
		if err := reg.Register(unit); err != nil {
			t.Fatalf("register: %v", err)
		}
		dev := device.New(device.Config{
			InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Address: address, Model: "HmIP-DRG-DALI",
		})
		profile := weekprofile.NewProfileDataPoint(weekprofile.ProfileDataPointConfig{CentralName: "ccu", ChannelAddress: channel})
		profile.SetAvailableTargetChannels(map[string]weekprofile.TargetChannelInfo{
			"1_1":  {ChannelNo: 1, ChannelType: "primary", Bit: 0, BitKnown: true},
			"48_1": {ChannelNo: 48, ChannelType: "primary", Bit: 47, BitKnown: true},
		})
		dev.AddChannel(channel, 49, "UNIVERSAL_LIGHT_WEEK_PROFILE", hmenum.ParamsetKeyValues).AttachWeekProfile(profile)
		unit.ModelRegistry.Put(dev)

		desc := map[string]hmproto.ParameterData{}
		for _, slot := range []string{"01", "02"} {
			for _, field := range []string{"WEEKDAY", "FIXED_HOUR", "FIXED_MINUTE", "LEVEL", "CONDITION"} {
				desc[slot+"_WP_"+field] = hmproto.ParameterData{Type: hmenum.ParameterTypeInteger}
			}
			desc[slot+"_WP_TARGET_CHANNELS"] = hmproto.ParameterData{Type: tc.declared}
		}
		ops := &climateFieldFilterFakeOperations{fakeOperations: &fakeOperations{kind: backends.KindCCU}, descData: desc}
		writer := client.NewValueWriter()
		writer.Register("ccu", "HmIP-RF", ops)

		_, err = NewSchedulesDomain(reg, writer).PutClimateSchedule(context.Background(), address, 49, &hmapi.ClimateSchedule{
			Kind: "simple",
			SimpleEntries: []hmapi.SimpleScheduleEntry{{
				SlotNo: 1, Weekdays: []string{"MONDAY"}, Time: "07:30", Level: 1, TargetChannels: []string{"1_1", "48_1"},
			}},
		})
		if err != nil {
			t.Fatalf("%s: PutClimateSchedule: %v", name, err)
		}
		if len(ops.putCalls) != 1 {
			t.Fatalf("%s: %d paramset writes, want 1", name, len(ops.putCalls))
		}
		sent := ops.putCalls[0]
		if got := sent["01_WP_TARGET_CHANNELS"]; got != tc.used {
			t.Errorf("%s: used slot = %T(%v), want %T(%v)", name, got, got, tc.used, tc.used)
		}
		if got := sent["02_WP_TARGET_CHANNELS"]; got != tc.unused {
			t.Errorf("%s: cleared slot = %T(%v), want %T(%v)", name, got, got, tc.unused, tc.unused)
		}
	}
}
