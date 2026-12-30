// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/north/filter"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/internal/store/visibility"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// blindActuatorCCU serves one actuator group of a HmIPW-DRBL4: the transmitter
// with the operation mode on channel 1 and a cover on channel 2.
func blindActuatorCCU(address string, mode int) *paramsetFakeOps {
	level := hmproto.ParameterData{
		Type:       hmenum.ParameterTypeFloat,
		Operations: hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent,
		Min:        []byte(`0`),
		Max:        []byte(`1.01`),
	}
	return &paramsetFakeOps{
		listDevicesFn: func(context.Context) ([]hmproto.DeviceDescription, error) {
			return []hmproto.DeviceDescription{
				{Address: address, Type: "HmIPW-DRBL4"},
				{Address: address + ":1", Parent: address, Type: "BLIND_TRANSMITTER"},
				{Address: address + ":2", Parent: address, Type: "BLIND_VIRTUAL_RECEIVER"},
			}, nil
		},
		getParamsetDescriptionFn: func(_ context.Context, addr string, key hmenum.ParamsetKey) (map[string]hmproto.ParameterData, error) {
			switch {
			case addr == address+":1" && key == hmenum.ParamsetKeyMaster:
				return map[string]hmproto.ParameterData{string(hmenum.ParameterChannelOperationMode): {
					Type:       hmenum.ParameterTypeEnum,
					Operations: hmenum.OperationsRead | hmenum.OperationsWrite,
					ValueList:  []string{"SHUTTER", "BLIND"},
				}}, nil
			case addr == address+":2" && key == hmenum.ParamsetKeyValues:
				return map[string]hmproto.ParameterData{
					string(hmenum.ParameterLevel):  level,
					string(hmenum.ParameterLevel2): level,
				}, nil
			}
			return nil, nil
		},
		getParamsetFn: func(_ context.Context, addr string, key hmenum.ParamsetKey) (map[string]any, error) {
			if addr == address+":1" && key == hmenum.ParamsetKeyMaster {
				return map[string]any{string(hmenum.ParameterChannelOperationMode): mode}, nil
			}
			return map[string]any{}, nil
		},
	}
}

// TestBlindOperationModeReachesBothPushPlanes pins that a blind actuator set to
// roller shutter is announced over MQTT without slats, and that a change of the
// mode on the CCU re-announces the cover and pushes its state while the daemon
// runs. The mode is a hidden parameter of another channel, so neither the
// visibility filter nor the cover's own events carry the change.
func TestBlindOperationModeReachesBothPushPlanes(t *testing.T) {
	t.Parallel()
	const (
		centralName = "ccu-01"
		address     = "0001DRBL0001"
	)
	unit, err := central.New(central.Config{Name: centralName})
	if err != nil {
		t.Fatalf("central: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("register: %v", err)
	}
	unit.MarkSouthboundReady()
	visReg := visibility.NewRegistry()
	visReg.SetRequiredParameters(custom.DefaultRegistry().RequiredParameters())
	if err := NewDevicePipeline(unit).WithVisibility(visReg).IngestFromBackend(
		context.Background(), "HmIP-RF", hmenum.InterfaceHmIPRF,
		blindActuatorCCU(address, 0), client.NewValueWriter(), nil, slog.New(slog.DiscardHandler),
	); err != nil {
		t.Fatalf("ingest: %v", err)
	}

	pub := mqtt.NewNoopClient()
	builder := mqtt.NewDefaultDiscoveryBuilder(mqtt.NewTopicBuilder("openccu-loom"), centralName)
	builder.SetHubInfoFor(centralName, mqtt.HubInfo{Serial: "ABC0123456"})
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base: "openccu-loom", CentralName: centralName, RawEnabled: true,
		HADiscoveryEnabled: true, DiscoveryBuilder: builder,
	}, pub)
	hub := ws.NewHub()
	eb := NewEventBridge(reg, hub, mqtt.NewWiring(bridge, nil)).WithVisibility(filter.NewAdapter(visReg))
	eb.Start(context.Background())
	defer eb.Stop()
	eb.PublishInitialSnapshot(context.Background())
	eb.Flush()

	// config returns the cover's last published discovery config.
	config := func() map[string]any {
		t.Helper()
		var out map[string]any
		for _, p := range pub.Published() {
			if !strings.Contains(p.Topic, "/cover/") || !strings.HasSuffix(p.Topic, "/config") {
				continue
			}
			out = nil
			if err := json.Unmarshal(p.Payload, &out); err != nil {
				t.Fatalf("%s: %v", p.Topic, err)
			}
		}
		if out == nil {
			t.Fatal("the cover was not announced")
		}
		return out
	}
	hasTilt := func() bool { _, ok := config()["tilt_command_topic"]; return ok }

	if hasTilt() {
		t.Error("an actuator set to SHUTTER was announced with slats")
	}
	if _, ok := config()["set_position_topic"]; !ok {
		t.Error("an actuator set to SHUTTER lost its position control")
	}

	dev, ok := unit.ModelRegistry.Get(address)
	if !ok {
		t.Fatal("the actuator was not ingested")
	}
	applyMasterValuesToChannel(dev.Channel(address+":1"), map[string]any{
		string(hmenum.ParameterChannelOperationMode): 1,
	})
	eb.Flush()

	if !hasTilt() {
		t.Error("the change to BLIND did not announce the slats")
	}
	pushed := ""
	for _, e := range hub.Replay(0, nil).Events {
		if p, ok := e.Payload.(ws.CustomDataPointStateChangedPayload); ok &&
			e.Type == string(hmevent.EventTypeCustomDataPointStateChanged) && p.Channel == 2 {
			pushed, _ = p.State["operation_mode"].(string)
		}
	}
	if pushed != "BLIND" {
		t.Errorf("WebSocket pushed operation_mode %q after the change, want BLIND", pushed)
	}
}
