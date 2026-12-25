// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"

	// The light constructors register on the default registry in init.
	_ "github.com/SukramJ/openccu-loom/internal/model/custom/light"
)

// lastLightState reports whether the newest
// custom_data_point.state_changed broadcast for the given channel says `ON`,
// and found=false
// when none was published.
func lastLightState(t *testing.T, hub *ws.Hub, channel int) (on, found bool) {
	t.Helper()
	for _, ev := range hub.Replay(0, nil).Events {
		if ev.Type != string(hmevent.EventTypeCustomDataPointStateChanged) {
			continue
		}
		p, ok := ev.Payload.(ws.CustomDataPointStateChangedPayload)
		if !ok || p.Channel != channel {
			continue
		}
		v, ok := p.State["state"].(string)
		if !ok {
			t.Fatalf("light state %v carries no string `state`", p.State)
		}
		on, found = v == "ON", true
	}
	return on, found
}

// TestUnchangedLevelRealRepublishesTheRFDimmerState drives an RF dimmer with
// virtual channels through the real callback order: the model data point
// absorbs the wire value, then the event coordinator sees it. The coordinator
// publishes no value change for an unchanged value, yet an unchanged
// LEVEL_REAL after a LEVEL event moves the primary channel's state. The
// bridge's subscription on the received event must carry that state to the
// WebSocket plane, or REST shows the light on while every push surface keeps
// it off.
func TestUnchangedLevelRealRepublishesTheRFDimmerState(t *testing.T) {
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("register: %v", err)
	}

	// Channel layout and parameters as in the godevccu fixture for the model.
	const addr = "VCU0000079"
	d := device.New(device.Config{
		InterfaceID: "BidCos-RF", Interface: hmenum.InterfaceBidCosRF,
		Address: addr, Model: "HM-LC-Dim1PWM-CV", ProductGroup: hmenum.ProductGroupHM,
	})
	chs := map[int]*device.Channel{}
	for no, typ := range []string{"MAINTENANCE", "DIMMER", "VIRTUAL_DIMMER", "VIRTUAL_DIMMER"} {
		chs[no] = d.AddChannel(fmt.Sprintf("%s:%d", addr, no), no, typ, hmenum.ParamsetKeyValues)
	}
	for no := 1; no <= 3; no++ {
		for _, p := range []struct {
			param hmenum.Parameter
			ops   hmenum.Operations
		}{
			{hmenum.ParameterLevel, hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent},
			{hmenum.ParameterLevelReal, hmenum.OperationsRead | hmenum.OperationsEvent},
		} {
			chs[no].Put(generic.NewFloat(generic.Spec{
				Key: hmtypes.DataPointKey{
					InterfaceID: "BidCos-RF", ChannelAddress: chs[no].Address,
					ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(p.param),
				},
				Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeFloat, Operations: p.ops},
			}))
		}
	}
	if err := custom.CreateCustomDataPoints(d, custom.DefaultRegistry()); err != nil {
		t.Fatalf("materialize custom data points: %v", err)
	}
	c.ModelRegistry.Put(d)

	hub := ws.NewHub()
	bridge := NewEventBridge(reg, hub, nil)
	bridge.Start(context.Background())
	t.Cleanup(bridge.Stop)

	// The callback order: the model data point first, then the coordinator.
	event := func(no int, param hmenum.Parameter, v float64) {
		dp, ok := chs[no].Parameter(param).(interface{ OnWireValue(any) bool })
		if !ok {
			t.Fatalf("%s on channel %d has no wire setter", param, no)
		}
		dp.OnWireValue(v)
		c.Events.HandleRawEvent(context.Background(), "BidCos-RF", chs[no].Address, string(param), hmtypes.FloatValue(v))
	}
	waitForState := func(want bool, what string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			on, found := lastLightState(t, hub, 1)
			if found && on == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: last state broadcast of channel 1 = (on %v, found %v), want on %v", what, on, found, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// Channel 2 holds the output at 100 %.
	event(2, hmenum.ParameterLevel, 1.0)
	event(1, hmenum.ParameterLevelReal, 1.0)
	waitForState(true, "output at 100 %")

	// Channel 1's own LEVEL goes to 0: until LEVEL_REAL follows, the newer LEVEL shows.
	event(1, hmenum.ParameterLevel, 0.0)
	waitForState(false, "own LEVEL 0 before LEVEL_REAL follows")

	// LEVEL_REAL follows unchanged: the coordinator publishes no value change,
	// and the state must still move back to on.
	event(1, hmenum.ParameterLevelReal, 1.0)
	waitForState(true, "unchanged LEVEL_REAL after the own LEVEL")
}
