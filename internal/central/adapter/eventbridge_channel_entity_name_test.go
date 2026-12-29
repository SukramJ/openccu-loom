// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestDiscoveryNamesChannelsWithoutTheDeviceName publishes devices through
// the real EventBridge and the embedded translation catalogue and compares
// the `name` Home Assistant receives. The expected names are those of the
// reference stack: get_data_point_name_data for a switch and a press button,
// get_event_name for the keypress event.
func TestDiscoveryNamesChannelsWithoutTheDeviceName(t *testing.T) {
	t.Parallel()

	translations, err := ccudata.LoadTranslationsEmbedded()
	if err != nil {
		t.Fatalf("translations: %v", err)
	}
	labels := NewMqttParameterLabelAdapter(NewParameterLabelAdapter(translations, "de"))

	cases := []struct {
		name        string
		deviceName  string
		model       string
		channelType string
		parameter   string
		paramType   hmenum.ParameterType
		operations  hmenum.Operations
		// channels holds the CCU channel names of channels 1..n.
		channels []string
		// component is the discovery platform compared, want its names per
		// channel; an empty string stands for `name: null`.
		component string
		want      []string
	}{
		{
			name: "generic switch with several channels", deviceName: "OG_Steckdose", model: "HM-MOD-Re-8",
			channelType: "SWITCH", parameter: "STATE", paramType: hmenum.ParameterTypeBool,
			operations: hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent,
			channels:   []string{"OG_Steckdose:1", "OG_SteckdoseTV", "HM-MOD-Re-8 ABC0000001:3", "Lampe", "Lampe"},
			component:  "switch",
			want:       []string{"ch1", "TV", "ch3", "Lampe ch4", "Lampe ch5"},
		},
		{
			name: "generic switch with one channel", deviceName: "Lampe", model: "HM-LC-Sw1-Pl",
			channelType: "SWITCH", parameter: "STATE", paramType: hmenum.ParameterTypeBool,
			operations: hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent,
			channels:   []string{"Lampe:1"},
			component:  "switch",
			want:       []string{""},
		},
		{
			name: "keypress event", deviceName: "HG_Markise", model: "HmIP-FROLL",
			channelType: "KEY_TRANSCEIVER", parameter: "PRESS_SHORT", paramType: hmenum.ParameterTypeAction,
			operations: hmenum.OperationsEvent,
			channels:   []string{"HG_MarkiseAufTaster", "HG_Markise:2", "Zu", "HG_Markise"},
			component:  "event",
			want:       []string{"AufTaster", "ch2", "Zu", ""},
		},
		{
			name: "press button", deviceName: "HG_Markise", model: "HM-RC-4-3",
			channelType: "KEY", parameter: "PRESS_SHORT", paramType: hmenum.ParameterTypeAction,
			operations: hmenum.OperationsWrite | hmenum.OperationsEvent,
			channels:   []string{"HG_MarkiseAufTaster", "HG_Markise:2", "Zu"},
			component:  "button",
			want:       []string{"AufTaster Kurzer Tastendruck", "Kurzer Tastendruck ch2", "Zu Kurzer Tastendruck"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dev := device.New(device.Config{
				InterfaceID: "BidCos-RF",
				Interface:   hmenum.InterfaceBidCosRF,
				Address:     "ABC0000001",
				Model:       tc.model,
				Name:        tc.deviceName,
			})
			for i, chName := range tc.channels {
				addr := dev.Address + ":" + strconv.Itoa(i+1)
				ch := dev.AddChannel(addr, i+1, tc.channelType, hmenum.ParamsetKeyValues)
				ch.SetName(chName)
				dp := resolveDataPointWithUnIgnore(generic.Spec{
					Key: hmtypes.DataPointKey{
						InterfaceID: "BidCos-RF", ChannelAddress: addr,
						ParamsetKey: hmenum.ParamsetKeyValues, Parameter: tc.parameter,
					},
					Descriptor: hmproto.ParameterData{Type: tc.paramType, Operations: tc.operations},
				}, false)
				if dp == nil {
					t.Fatalf("no data point for %s", tc.parameter)
				}
				ch.Put(dp)
			}

			got := publishedEntityNames(t, dev, labels, tc.component)
			for i, want := range tc.want {
				name, published := got[i+1]
				if !published {
					t.Errorf("channel %d (%q): no %s config published", i+1, tc.channels[i], tc.component)
					continue
				}
				if name != want {
					t.Errorf("channel %d (%q): name = %q, want %q", i+1, tc.channels[i], name, want)
				}
			}
		})
	}
}

// publishedEntityNames returns the `name` of every discovery config of the
// platform, keyed by channel number. A null name reads as the empty string;
// an absent key fails the test, because Home Assistant then derives a name.
func publishedEntityNames(
	t *testing.T, dev *device.Device, labels mqtt.ParameterLabeler, component string,
) map[int]string {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("register: %v", err)
	}
	c.ModelRegistry.Put(dev)
	c.MarkSouthboundReady()

	pub := mqtt.NewNoopClient()
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base: "openccu-loom", CentralName: "ccu-01", RawEnabled: true, HADiscoveryEnabled: true,
	}, pub)
	eb := NewEventBridge(reg, nil, mqtt.NewWiring(bridge, nil)).WithParameterLabels(labels)
	eb.Start(context.Background())
	defer eb.Stop()
	eb.PublishInitialSnapshot(context.Background())

	names := map[int]string{}
	for _, p := range pub.Published() {
		parts := strings.Split(p.Topic, "/")
		if len(parts) != 5 || parts[0] != "homeassistant" || parts[1] != component {
			continue
		}
		number, _, _ := strings.Cut(parts[3], "_")
		no, err := strconv.Atoi(number)
		if err != nil {
			continue
		}
		var body map[string]any
		if err := json.Unmarshal(p.Payload, &body); err != nil {
			t.Fatalf("%s is not JSON: %v", p.Topic, err)
		}
		name, present := body["name"]
		if !present {
			t.Fatalf("%s carries no name key", p.Topic)
		}
		names[no], _ = name.(string)
	}
	return names
}
