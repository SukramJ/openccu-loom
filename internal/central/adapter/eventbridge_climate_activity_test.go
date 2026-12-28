// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

const wireReadEvent = hmenum.OperationsRead | hmenum.OperationsEvent

// activityRig runs wire events through the callback handler, the central's
// event bus and a started event bridge with both the WebSocket and MQTT.
type activityRig struct {
	t       *testing.T
	unit    *central.Unit
	handler *CallbackHandlers
	hub     *ws.Hub
	pub     *mqtt.NoopClient
}

func newActivityRig(t *testing.T, devices ...*device.Device) *activityRig {
	t.Helper()
	unit, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("register: %v", err)
	}
	for _, d := range devices {
		if err := custom.CreateCustomDataPoints(d, custom.DefaultRegistry()); err != nil {
			t.Fatalf("materialize custom data points of %s: %v", d.Address, err)
		}
		unit.ModelRegistry.Put(d)
	}
	unit.MarkSouthboundReady()

	rig := &activityRig{t: t, unit: unit, handler: NewCallbackHandlers(unit, nil), hub: ws.NewHub(), pub: mqtt.NewNoopClient()}
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{Base: "openccu-loom", CentralName: "ccu-01", RawEnabled: true}, rig.pub)
	eb := NewEventBridge(reg, rig.hub, mqtt.NewWiring(bridge, nil))
	eb.Start(context.Background())
	t.Cleanup(eb.Stop)
	return rig
}

// busMarker is an event only [activityRig.settle] publishes.
type busMarker struct{ hmevent.Base }

func (busMarker) Type() hmevent.EventType { return "test.bus_marker" }

// settle waits until the bus has handled every event published so far and
// what their handlers published in turn. The bus runs one dispatch at a time:
// while the bridge's background work publishes, an event is queued and handled
// on that goroutine, after Publish has returned here. A marker that finds the
// queue empty behind it was the last event to handle.
func (r *activityRig) settle() {
	r.t.Helper()
	empty := make(chan bool, 1)
	defer r.unit.EventBus.Subscribe(func(busMarker) { empty <- r.unit.EventBus.DeferredDepth() == 0 })()
	timeout := time.After(10 * time.Second)
	for {
		r.unit.EventBus.Publish(busMarker{Base: hmevent.NewBase()})
		select {
		case done := <-empty:
			if done {
				return
			}
		case <-timeout:
			r.t.Fatal("the event bus did not settle")
		}
	}
}

// event delivers one wire event and returns the actions the WebSocket pushed
// for the climate channel in response.
func (r *activityRig) event(iface, channel, parameter string, v value.Value, climateChannel string) []string {
	r.t.Helper()
	r.settle()
	before := len(r.hub.Replay(0, nil).Events)
	if err := r.handler.Event(context.Background(), iface, channel, parameter, v); err != nil {
		r.t.Fatalf("event %s.%s: %v", channel, parameter, err)
	}
	r.settle()
	var actions []string
	for _, ev := range r.hub.Replay(0, nil).Events[before:] {
		p, ok := ev.Payload.(ws.CustomDataPointStateChangedPayload)
		if !ok || p.DeviceAddress+":"+itoaSmall(p.Channel) != climateChannel {
			continue
		}
		action, _ := p.State["action"].(string)
		actions = append(actions, action)
	}
	return actions
}

func (r *activityRig) wantPush(iface, channel, parameter string, v value.Value, climateChannel, want string) {
	r.t.Helper()
	if got := r.event(iface, channel, parameter, v, climateChannel); !slices.Equal(got, []string{want}) {
		r.t.Errorf("%s.%s: pushed actions = %q, want exactly one %q", channel, parameter, got, want)
	}
}

// wantMQTT waits for the climate state on MQTT, which a worker publishes.
func (r *activityRig) wantMQTT(iface, deviceAddr, want string) {
	r.t.Helper()
	var last string
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for _, p := range r.pub.Published() {
			if !strings.Contains(p.Topic, "/status/") || !strings.Contains(p.Topic, "/"+iface+"/"+deviceAddr+"/1/custom/climate") {
				continue
			}
			var state struct {
				Val struct {
					Action string `json:"action"`
				} `json:"val"`
			}
			if json.Unmarshal(p.Payload, &state) == nil {
				last = state.Val.Action
			}
		}
		if last == want {
			return
		}
	}
	r.t.Errorf("last MQTT action of %s on %s = %q, want %q", deviceAddr, iface, last, want)
}

func putStateDP(ch *device.Channel) {
	ch.Put(generic.NewBinarySensor(generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: ch.Address, ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterState),
		},
		Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeBool, Operations: wireReadEvent},
	}))
}

func newThermostatDevice(t *testing.T, iface hmenum.Interface, address, model string, stateChannel int) *device.Device {
	t.Helper()
	d := device.New(device.Config{InterfaceID: string(iface), Interface: iface, Address: address, Model: model, Name: model})
	ch := d.AddChannel(address+":1", 1, "HEATING_CLIMATECONTROL_TRANSCEIVER", hmenum.ParamsetKeyValues)
	putCrossChannelDP(t, ch, "ACTUAL_TEMPERATURE", hmenum.ParameterTypeFloat, wireReadEvent)
	putCrossChannelDP(t, ch, "SET_POINT_TEMPERATURE", hmenum.ParameterTypeFloat, wireReadEvent|hmenum.OperationsWrite)
	putCrossChannelDP(t, ch, "SET_POINT_MODE", hmenum.ParameterTypeInteger, wireReadEvent)
	if stateChannel > 0 {
		putStateDP(d.AddChannel(address+":"+itoaSmall(stateChannel), stateChannel, "SWITCH_TRANSMITTER", hmenum.ParamsetKeyValues))
	}
	return d
}

// TestClimateActivity_SiblingStateIsPushedAtOnce covers thermostats whose
// heating state arrives on another channel of the device. The new action has
// to be pushed with that event, not with the next event of the climate
// channel, which for a room temperature is minutes later.
func TestClimateActivity_SiblingStateIsPushedAtOnce(t *testing.T) {
	for _, tc := range []struct {
		model        string
		iface        hmenum.Interface
		stateChannel int
	}{
		{"HmIP-HEATING", hmenum.InterfaceVirtualDevices, 4},
		{"HmIP-BWTH", hmenum.InterfaceHmIPRF, 9},
	} {
		t.Run(tc.model, func(t *testing.T) {
			const addr = "0001THERMO01"
			d := newThermostatDevice(t, tc.iface, addr, tc.model, tc.stateChannel)
			putCrossChannelDP(t, d.Channel(addr+":1"), "LEVEL", hmenum.ParameterTypeFloat, wireReadEvent)
			rig := newActivityRig(t, d)
			iface, climateCh, stateCh := string(tc.iface), addr+":1", addr+":"+itoaSmall(tc.stateChannel)

			rig.event(iface, climateCh, "SET_POINT_MODE", value.Int(1), climateCh)
			rig.event(iface, stateCh, "STATE", value.Bool(false), climateCh)
			rig.wantMQTT(iface, addr, "idle")
			rig.wantPush(iface, stateCh, "STATE", value.Bool(true), climateCh, "heating")
			rig.wantMQTT(iface, addr, "heating")
			// A closed valve does not end the heating the switch reports.
			rig.wantPush(iface, climateCh, "LEVEL", value.Double(0), climateCh, "heating")
			rig.wantPush(iface, stateCh, "STATE", value.Bool(false), climateCh, "idle")
			rig.wantMQTT(iface, addr, "idle")
		})
	}
}

// linkOps answers getLinks with a list the test can change.
type linkOps struct {
	*fakeOperations
	mu    sync.Mutex
	links []hmproto.LinkDescription
	err   error
	calls int
}

func (o *linkOps) GetLinks(ctx context.Context, channelAddress string) ([]hmproto.LinkDescription, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if channelAddress != "" {
		return nil, errors.New("want one request for the whole interface")
	}
	if _, bounded := ctx.Deadline(); !bounded {
		return nil, errors.New("want a bounded request")
	}
	o.calls++
	return o.links, o.err
}

func (o *linkOps) set(err error, links ...hmproto.LinkDescription) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.links, o.err = links, err
}

func link(sender, receiver string) hmproto.LinkDescription {
	return hmproto.LinkDescription{Sender: sender, Receiver: receiver}
}

// linkedThermostat is a wall thermostat without an actuator of its own. Its
// channel types and roles are those of the HmIP-WTH-2, plus a button and the
// dehumidifier output other wall thermostats have.
func linkedThermostat(t *testing.T, addr string) *device.Device {
	t.Helper()
	d := newThermostatDevice(t, hmenum.InterfaceHmIPRF, addr, "HmIP-WTH-2", 0)
	d.Channel(addr+":1").SetLinkRoles([]string{"CLIMATE_CONTROL_WTH_TRV"}, nil)
	d.AddChannel(addr+":4", 4, "HEATING_SHUTTER_CONTACT_RECEIVER", hmenum.ParamsetKeyValues).SetLinkRoles(nil, []string{"WINDOW_SWITCH"})
	d.AddChannel(addr+":6", 6, "KEY_TRANSCEIVER", hmenum.ParamsetKeyValues).SetLinkRoles([]string{"REMOTE_CONTROL"}, nil)
	d.AddChannel(addr+":15", 15, "CLIMATECONTROL_DEHUMIDIFIER_TRANSMITER", hmenum.ParamsetKeyValues).SetLinkRoles([]string{"CONDITIONAL_SWITCH"}, nil)
	d.AddChannel(addr+":7", 7, "CLIMATECONTROL_FLOOR_TRANSMITTER", hmenum.ParamsetKeyValues).SetLinkRoles([]string{"CLIMATE_CONTROL_FLOOR"}, nil)
	return d
}

func newLevelDevice(t *testing.T, addr, model string, channel int, channelType string) *device.Device {
	t.Helper()
	d := device.New(device.Config{InterfaceID: string(hmenum.InterfaceHmIPRF), Interface: hmenum.InterfaceHmIPRF, Address: addr, Model: model, Name: model})
	putCrossChannelDP(t, d.AddChannel(addr+":"+itoaSmall(channel), channel, channelType, hmenum.ParamsetKeyValues),
		"LEVEL", hmenum.ParameterTypeFloat, wireReadEvent)
	return d
}

// TestClimateActivity_FollowsLinkedActuator covers a wall thermostat whose
// heating is done by another device. The thermostat hosts its climate on
// channel 1 but is linked on the channel for the kind of actuator.
func TestClimateActivity_FollowsLinkedActuator(t *testing.T) {
	const thermostat, actuator = "0001THERMO02", "0001VALVE002"
	iface, climateCh := string(hmenum.InterfaceHmIPRF), thermostat+":1"
	radiator := func() *device.Device {
		d := newThermostatDevice(t, hmenum.InterfaceHmIPRF, actuator, "HmIP-eTRV-2", 0)
		putCrossChannelDP(t, d.Channel(actuator+":1"), "LEVEL", hmenum.ParameterTypeFloat, wireReadEvent)
		d.AddChannel(actuator+":6", 6, "HEATING_ROOM_TH_RECEIVER", hmenum.ParamsetKeyValues)
		return d
	}
	for _, tc := range []struct {
		name         string
		dev          *device.Device
		link         hmproto.LinkDescription
		levelChannel string
	}{
		{
			"floor heating actuator", newLevelDevice(t, actuator, "HmIP-FALMOT-C12", 3, "CLIMATECONTROL_FLOOR_TRANSCEIVER"),
			link(thermostat+":7", actuator+":3"), actuator + ":3",
		},
		{"radiator thermostat", radiator(), link(climateCh, actuator+":6"), actuator + ":1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newActivityRig(t, linkedThermostat(t, thermostat), tc.dev)
			ops := &linkOps{fakeOperations: &fakeOperations{kind: backends.KindCCU}}
			ops.set(nil, tc.link)
			// The bring-up runs in the background and can read the links
			// before the climate wiring subscribes.
			refreshLinkPeers(context.Background(), rig.unit, iface, ops, nil)
			t.Cleanup(WireClimateLinkPeerRefresh(rig.unit))

			rig.event(iface, climateCh, "SET_POINT_MODE", value.Int(1), climateCh)
			rig.event(iface, tc.levelChannel, "LEVEL", value.Double(0), climateCh)
			rig.wantMQTT(iface, thermostat, "idle")
			rig.wantPush(iface, tc.levelChannel, "LEVEL", value.Double(0.4), climateCh, "heating")
			rig.wantMQTT(iface, thermostat, "heating")

			// A failed read says nothing about the links.
			ops.set(errors.New("busy"))
			refreshLinkPeers(context.Background(), rig.unit, iface, ops, nil)
			rig.wantPush(iface, tc.levelChannel, "LEVEL", value.Double(0), climateCh, "idle")
			rig.wantPush(iface, tc.levelChannel, "LEVEL", value.Double(0.4), climateCh, "heating")

			ops.set(nil, tc.link)
			// A removed actuator takes its last level with it.
			rig.unit.ModelRegistry.Remove(actuator)
			rig.unit.EventBus.Publish(hmevent.DeviceRemovedEvent{Base: hmevent.NewBase(), CentralName: "ccu-01", Address: actuator})
			if got := rig.event(iface, climateCh, "ACTUAL_TEMPERATURE", value.Double(19), climateCh); !slices.Equal(got, []string{""}) {
				t.Errorf("activity after the actuator was removed = %q, want none", got)
			}
			rig.unit.ModelRegistry.Put(tc.dev)
			refreshLinkPeers(context.Background(), rig.unit, iface, ops, nil)
			rig.wantPush(iface, tc.levelChannel, "LEVEL", value.Double(0.4), climateCh, "heating")

			ops.set(nil)
			refreshLinkPeers(context.Background(), rig.unit, iface, ops, nil)
			if got := rig.event(iface, tc.levelChannel, "LEVEL", value.Double(0.7), climateCh); got != nil {
				t.Errorf("an unlinked actuator still pushed the thermostat: %q", got)
			}
			if got := rig.event(iface, climateCh, "ACTUAL_TEMPERATURE", value.Double(20), climateCh); !slices.Equal(got, []string{""}) {
				t.Errorf("activity after the last link is gone = %q, want none", got)
			}
		})
	}
}

// TestClimateActivity_IgnoresOtherLinks pins which links do not count: an
// open window must not read as heating, nor a lamp that a button of the
// thermostat switches.
func TestClimateActivity_IgnoresOtherLinks(t *testing.T) {
	const thermostat, contact, lamp = "0001THERMO05", "0001WINDOW05", "0001LAMP0005"
	iface, climateCh := string(hmenum.InterfaceHmIPRF), thermostat+":1"
	window := device.New(device.Config{InterfaceID: iface, Interface: hmenum.InterfaceHmIPRF, Address: contact, Model: "HmIP-SWDO-I"})
	putStateDP(window.AddChannel(contact+":1", 1, "SHUTTER_CONTACT", hmenum.ParamsetKeyValues))
	rig := newActivityRig(t, linkedThermostat(t, thermostat), window, newLevelDevice(t, lamp, "HmIP-BDT", 4, "DIMMER_VIRTUAL_RECEIVER"))
	t.Cleanup(WireClimateLinkPeerRefresh(rig.unit))
	ops := &linkOps{fakeOperations: &fakeOperations{kind: backends.KindCCU}}
	ops.set(nil, link(contact+":1", thermostat+":4"), link(thermostat+":6", lamp+":4"), link(thermostat+":15", lamp+":4"))
	refreshLinkPeers(context.Background(), rig.unit, iface, ops, nil)

	rig.event(iface, contact+":1", "STATE", value.Bool(true), climateCh)
	rig.event(iface, lamp+":4", "LEVEL", value.Double(1), climateCh)
	if got := rig.event(iface, climateCh, "ACTUAL_TEMPERATURE", value.Double(20), climateCh); !slices.Equal(got, []string{""}) {
		t.Errorf("activity = %q, want none", got)
	}
}

// TestUpdateDevice_LinkChangeReadsTheLinksOnce pins that a link change on the
// CCU, reported for both its ends, reaches the thermostat with one request.
func TestUpdateDevice_LinkChangeReadsTheLinksOnce(t *testing.T) {
	const thermostat, valve = "0001THERMO06", "0001VALVE006"
	th := linkedThermostat(t, thermostat)
	rig := newActivityRig(t, th, newLevelDevice(t, valve, "HmIP-FALMOT-C12", 3, "CLIMATECONTROL_FLOOR_TRANSCEIVER"))
	iface := rig.handler.canonicalInterfaceID("HmIP-RF")
	for _, d := range rig.unit.ModelRegistry.List() {
		d.InterfaceID = iface
	}
	ops := &linkOps{fakeOperations: &fakeOperations{kind: backends.KindCCU}}
	ops.set(nil, link(thermostat+":7", valve+":3"))
	w := client.NewValueWriter()
	w.Register(rig.unit.Name(), hmtypes.ParseWireInterfaceID(iface), ops)
	rig.handler.SetWriter(w)
	rig.handler.linksDebounce = 20 * time.Millisecond
	t.Cleanup(rig.handler.Stop)

	for _, addr := range []string{thermostat, valve} {
		if err := rig.handler.UpdateDevice(context.Background(), "HmIP-RF", addr, 1); err != nil {
			t.Fatal(err)
		}
	}
	for deadline := time.Now().Add(2 * time.Second); th.Channel(thermostat+":7").LinkPeers() == nil && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if got := th.Channel(thermostat + ":7").LinkPeers(); !slices.Equal(got, []string{valve + ":3"}) {
		t.Errorf("link peers = %v, want the valve", got)
	}
	ops.mu.Lock()
	defer ops.mu.Unlock()
	if ops.calls != 1 {
		t.Errorf("links read %d times, want once", ops.calls)
	}
}

// TestEvent_DebugLogCarriesTheValue pins that a debug recording shows what
// the CCU reported; without the values it cannot explain a wrong state.
func TestEvent_DebugLogCarriesTheValue(t *testing.T) {
	const addr = "0001THERMO03"
	rig := newActivityRig(t, newThermostatDevice(t, hmenum.InterfaceHmIPRF, addr, "HmIP-BWTH", 9))
	for _, tc := range []struct {
		level slog.Level
		want  bool
	}{{slog.LevelDebug, true}, {slog.LevelInfo, false}} {
		var buf bytes.Buffer
		h := NewCallbackHandlers(rig.unit, slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: tc.level})))
		if err := h.Event(context.Background(), "HmIP-RF", addr+":9", "STATE", value.Bool(true)); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(buf.String(), "channel="+addr+":9 parameter=STATE value=true"); got != tc.want {
			t.Errorf("level %s: value logged = %v, want %v\n%s", tc.level, got, tc.want, buf.String())
		}
	}
}

// TestEvent_DebugLogOmitsText pins that a text value is not written out: an
// access point reports its IP address that way, and logs get published.
func TestEvent_DebugLogOmitsText(t *testing.T) {
	const addr = "0001THERMO04"
	d := newThermostatDevice(t, hmenum.InterfaceHmIPRF, addr, "HmIP-BWTH", 9)
	ch := d.Channel(addr + ":1")
	ch.Put(generic.NewSensor[string](generic.Spec{
		Key:        hmtypes.DataPointKey{ChannelAddress: ch.Address, ParamsetKey: hmenum.ParamsetKeyValues, Parameter: "IP_ADDRESS"},
		Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeString, Operations: wireReadEvent},
	}))
	rig := newActivityRig(t, d)
	var buf bytes.Buffer
	h := NewCallbackHandlers(rig.unit, slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err := h.Event(context.Background(), "HmIP-RF", ch.Address, "IP_ADDRESS", value.String("192.0.2.7")); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "parameter=IP_ADDRESS") || strings.Contains(out, "192.0.2.7") {
		t.Errorf("want the parameter without its text:\n%s", out)
	}
}
