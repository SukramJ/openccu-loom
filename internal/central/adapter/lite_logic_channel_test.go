// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// logicChannelVar serves one Logic variable, with a LOGIC_CHANNEL unless
// channel is empty.
type logicChannelVar struct {
	backends.Operations

	channel string
}

func (f *logicChannelVar) ListDevices(context.Context) ([]hmproto.DeviceDescription, error) {
	d := hmproto.DeviceDescription{Address: "var-counter", Type: "LOGIC-VARIABLE"}
	if f.channel != "" {
		raw, err := json.Marshal(f.channel)
		if err != nil {
			return nil, err
		}
		d.Extra = map[string]json.RawMessage{logicFieldChannel: raw}
	}
	return []hmproto.DeviceDescription{
		d,
		{Address: "var-counter:1", Parent: "var-counter", Flags: logicFlagVisible | logicFlagInternal},
	}, nil
}

func (*logicChannelVar) GetParamsetDescription(context.Context, string, hmenum.ParamsetKey) (map[string]hmproto.ParameterData, error) {
	return map[string]hmproto.ParameterData{
		logicParamValue: {Type: "FLOAT", Operations: hmenum.OperationsRead | hmenum.OperationsEvent},
	}, nil
}

func (*logicChannelVar) GetParamset(context.Context, string, hmenum.ParamsetKey) (map[string]any, error) {
	return map[string]any{logicParamValue: 6317.0}, nil
}

// putMeter registers a device with the channels :1 and :2.
func putMeter(unit *central.Unit) {
	d := device.New(device.Config{Address: "003FA2699ABCDE"})
	d.AddChannel("003FA2699ABCDE:1", 1, "TYPE", hmenum.ParamsetKeyValues)
	d.AddChannel("003FA2699ABCDE:2", 2, "TYPE", hmenum.ParamsetKeyValues)
	unit.ModelRegistry.Put(d)
}

// TestLogicVariableLinksToItsChannel pins that a Logic variable is linked
// to the channel LOGIC_CHANNEL names, else to the one its name carries,
// whether the device or the variable loads first.
func TestLogicVariableLinksToItsChannel(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, channel, metaName, want string
	}{
		{"assigned, name without address", "HmIP-RF.003FA2699ABCDE:2", "svEnergyCounterToday_102561", "003FA2699ABCDE:2"},
		{"assigned channel wins over the name", "HmIP-RF.003FA2699ABCDE:2", "svEnergyCounter_1_003FA2699ABCDE:1", "003FA2699ABCDE:2"},
		{"no field, address in the name", "", "svEnergyCounter_1_003FA2699ABCDE:2", "003FA2699ABCDE:2"},
		{"assigned channel not on this central", "HmIP-RF.00FFFFFFFFFFFF:1", "svEnergyCounterToday_102561", ""},
		{"neither", "", "svEnergyCounterToday_102561", ""},
	} {
		for _, deviceFirst := range []bool{true, false} {
			order := "variable first"
			if deviceFirst {
				order = "device first"
			}
			t.Run(tc.name+"/"+order, func(t *testing.T) {
				t.Parallel()
				unit, l := logicChannelFixture(t, tc.metaName)
				if deviceFirst {
					putMeter(unit)
				}
				if err := l.reloadFrom(context.Background(), &logicChannelVar{channel: tc.channel}); err != nil {
					t.Fatalf("reloadFrom: %v", err)
				}
				if !deviceFirst {
					// What ingestOnce does once an interface's devices are in.
					putMeter(unit)
					assignHubChannels(unit, nil)
				}
				wantLogicLink(t, unit, tc.metaName, tc.want)
			})
		}
	}
}

// TestLogicVariableLinkFollowsTheAddon pins that a later read moves and
// clears the link, and that a name arriving after the read links too.
func TestLogicVariableLinkFollowsTheAddon(t *testing.T) {
	t.Parallel()
	const name = "svEnergyCounterToday_102561"
	unit, l := logicChannelFixture(t, name)
	putMeter(unit)
	for _, step := range []struct{ channel, want string }{
		{"HmIP-RF.003FA2699ABCDE:1", "003FA2699ABCDE:1"},
		{"HmIP-RF.003FA2699ABCDE:2", "003FA2699ABCDE:2"},
		{"", ""},
	} {
		if err := l.reloadFrom(context.Background(), &logicChannelVar{channel: step.channel}); err != nil {
			t.Fatalf("reloadFrom: %v", err)
		}
		wantLogicLink(t, unit, name, step.want)
	}

	const renamed = "svEnergyCounter_102561_003FA2699ABCDE:2"
	l.setNames(map[string]string{"var-counter": renamed})
	wantLogicLink(t, unit, renamed, "003FA2699ABCDE:2")
}

func logicChannelFixture(t *testing.T, metaName string) (*central.Unit, *logicHub) {
	t.Helper()
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	opts := hubScanOptions{enableSysvarScan: true, includeInternalSysvars: true}
	l := newLogicHub(unit, "box", &liteBackendSet{}, opts, slog.New(slog.DiscardHandler), nil)
	t.Cleanup(l.close)
	l.setNames(map[string]string{"var-counter": metaName})
	return unit, l
}

func wantLogicLink(t *testing.T, unit *central.Unit, name, want string) {
	t.Helper()
	sv, ok := unit.HubModel.Sysvar(name)
	if !ok {
		t.Fatalf("no variable %q on the hub", name)
	}
	if got := sv.Channel(); got != want {
		t.Errorf("%s is linked to %q, want %q", name, got, want)
	}
}
