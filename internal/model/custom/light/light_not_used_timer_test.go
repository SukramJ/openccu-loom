// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package light

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestRampSendsTheOnTimeTheDescriptorCallsNotUsed drives a ramp on, and a
// ramp off, on a channel with a bare ON_TIME. The value that says "no
// switch-off timer" is the one the descriptor names NOT_USED: 16383000 s on
// HBW-LC4-IN4-DR and HBW-LC-RGBWW-IN6-DR (godevccu paramset_descriptions),
// where 111600 s is an ordinary duration below MAX and would switch the light
// off after 31 h. A channel that names no such value keeps 111600 s.
func TestRampSendsTheOnTimeTheDescriptorCallsNotUsed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		special string
		want    float64
	}{
		{"wired dimmer", `[{"ID": "NOT_USED", "VALUE": 16383000.0}]`, 16383000},
		{"object form", `{"NOT_USED": 16383000.0}`, 16383000},
		{"no special value", ``, custom.TimerNotUsed},
		{"another special value", `[{"ID": "OTHER", "VALUE": 5.0}]`, custom.TimerNotUsed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &putWriter{}
			const address = "HBW0001:5"
			d := device.New(device.Config{InterfaceID: "BidCos-Wired", Address: "HBW0001", Model: "HBW-LC4-IN4-DR"})
			ch := d.AddChannel(address, 5, "DIMMER", hmenum.ParamsetKeyValues)
			putWritableFloat(ch, address, hmenum.ParameterLevel, w)
			putWritableFloat(ch, address, hmenum.ParameterRampTime, w)
			ch.Put(generic.NewFloat(generic.Spec{
				Key: hmtypes.DataPointKey{
					ChannelAddress: address,
					ParamsetKey:    hmenum.ParamsetKeyValues,
					Parameter:      string(hmenum.ParameterOnTime),
				},
				Descriptor: hmproto.ParameterData{
					Type:       hmenum.ParameterTypeFloat,
					Operations: hmenum.OperationsWrite,
					Min:        json.RawMessage(`0.0`),
					Max:        json.RawMessage(`982980.0`),
					Special:    json.RawMessage(tc.special),
				},
				Writer: w,
			}))
			l := New(Config{Channel: ch, Writer: w, Capabilities: custom.LightCapabilities{Dimmable: true}})

			ramp, level := 2*time.Second, 0.5
			if err := l.TurnOnWith(context.Background(), OnConfig{Brightness: &level, RampTime: &ramp}, hmenum.CommandPriorityHigh); err != nil {
				t.Fatalf("TurnOnWith: %v", err)
			}
			if err := l.TurnOffWithRamp(context.Background(), ramp, hmenum.CommandPriorityHigh); err != nil {
				t.Fatalf("TurnOffWithRamp: %v", err)
			}
			if len(w.puts) != 2 {
				t.Fatalf("%d paramset writes, want 2: %v", len(w.puts), w.puts)
			}
			for i, put := range w.puts {
				if got := put[string(hmenum.ParameterOnTime)]; got != tc.want {
					t.Errorf("write %d: ON_TIME = %v, want %v (payload %v)", i, got, tc.want, put)
				}
			}
		})
	}
}
