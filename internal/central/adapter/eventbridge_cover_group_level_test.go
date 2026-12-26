// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestOnValueChanged_GroupLevel_PublishesEveryCoverOnTheGroupChannel pins
// the fan-out of the state channel's LEVEL to the covers that read it.
//
// An HmIP-BROLL carries its actuator state on the transmitter channel (3)
// and one cover per virtual receiver channel (4, 5, 6); each cover reads its
// position from channel 3 while use_group_channel_for_cover_state is on (the
// default). A write lands on channel 4 first and the device reports
// channel 3 after it, so when the channel-4 event re-renders the cover the
// group level still holds the old position. Unless the channel-3 event
// re-renders every cover again, all three stay on the stale position — the
// e2e parity gate caught HA showing 50 % on a cover godevccu had closed.
func TestOnValueChanged_GroupLevel_PublishesEveryCoverOnTheGroupChannel(t *testing.T) {
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("register: %v", err)
	}

	// Channel types and LEVEL operations as godevccu's HmIP-BROLL
	// description carries them: read + event on the transmitter, read +
	// write + event on the virtual receivers.
	d := device.New(device.Config{
		InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF,
		Address: "0001BROLL001", Model: "HmIP-BROLL", Name: "Rollladen",
	})
	transmitter := d.AddChannel("0001BROLL001:3", 3, "SHUTTER_TRANSMITTER", hmenum.ParamsetKeyValues)
	putCrossChannelDP(t, transmitter, "LEVEL", hmenum.ParameterTypeFloat,
		hmenum.OperationsRead|hmenum.OperationsEvent)
	receivers := []int{4, 5, 6}
	for _, no := range receivers {
		ch := d.AddChannel("0001BROLL001:"+itoaSmall(no), no, "SHUTTER_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
		putCrossChannelDP(t, ch, "LEVEL", hmenum.ParameterTypeFloat,
			hmenum.OperationsRead|hmenum.OperationsWrite|hmenum.OperationsEvent)
	}
	if err := custom.CreateCustomDataPoints(d, custom.DefaultRegistry()); err != nil {
		t.Fatalf("materialize custom data points: %v", err)
	}
	for _, no := range receivers {
		if d.Channel("0001BROLL001:"+itoaSmall(no)).CustomDataPoint() == nil {
			t.Fatalf("channel %d must host a cover custom DP", no)
		}
	}
	if transmitter.CustomDataPoint() != nil {
		t.Fatal("the transmitter channel must host no custom DP — the premise of this test")
	}
	c.ModelRegistry.Put(d)

	hub := ws.NewHub()
	bridge := NewEventBridge(reg, hub, nil)

	groupLevel, ok := transmitter.Parameter(hmenum.ParameterLevel).(interface{ OnEvent(float64) })
	if !ok {
		t.Fatal("the transmitter LEVEL must accept wire events")
	}
	groupLevel.OnEvent(0.5)
	bridge.onValueChangedKind(context.Background(), "ccu-01", ws.KindChange, hmevent.DataPointValueChangedEvent{
		Key: hmtypes.DataPointKey{
			ChannelAddress: transmitter.Address,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterLevel),
		},
		NewValue: hmtypes.FloatValue(0.5),
		OldValue: hmtypes.FloatValue(0),
	})

	var channels []int
	for _, ev := range hub.Replay(0, nil).Events {
		if ev.Type != string(hmevent.EventTypeCustomDataPointStateChanged) {
			continue
		}
		p, ok := ev.Payload.(ws.CustomDataPointStateChangedPayload)
		if !ok {
			t.Fatalf("unexpected CDP payload type %T", ev.Payload)
		}
		channels = append(channels, p.Channel)
		if pos, ok := p.State["current_position"].(float64); !ok || pos != 50 {
			t.Errorf("channel %d: state[current_position] = %v (%T), want 50 from the group level",
				p.Channel, p.State["current_position"], p.State["current_position"])
		}
	}
	slices.Sort(channels)
	if !slices.Equal(channels, receivers) {
		t.Fatalf("custom_data_point.state_changed on channels %v, want one per cover %v", channels, receivers)
	}
}
