// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/filter"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/internal/store/visibility"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// unreachSensor attaches a channel-0 UNREACH data point to d so
// [device.Device.Available] answers from it.
func unreachSensor(t *testing.T, d *device.Device) *generic.BinarySensor {
	t.Helper()
	ch := d.Channel(d.Address + ":0")
	if ch == nil {
		ch = d.AddChannel(d.Address+":0", 0, "MAINTENANCE", hmenum.ParamsetKeyValues)
	}
	dp := generic.NewBinarySensor(generic.Spec{
		Key: hmtypes.DataPointKey{
			InterfaceID:    "HmIP-RF",
			ChannelAddress: d.Address + ":0",
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterUnreach),
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeBool,
			Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
		},
	})
	ch.Put(dp)
	return dp
}

// collectAvailabilityEvents subscribes to the availability sub-type of
// [hmevent.DeviceLifecycleEvent] on u's bus and returns a reader of what
// arrived so far.
func collectAvailabilityEvents(t *testing.T, u *central.Unit) func() []hmevent.DeviceLifecycleEvent {
	t.Helper()
	var (
		mu  sync.Mutex
		got []hmevent.DeviceLifecycleEvent
	)
	unsub := u.EventBus.Subscribe(func(e hmevent.DeviceLifecycleEvent) {
		if e.Subtype != hmenum.DeviceLifecycleSubtypeAvailabilityChanged {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, e)
	})
	t.Cleanup(unsub)
	return func() []hmevent.DeviceLifecycleEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]hmevent.DeviceLifecycleEvent(nil), got...)
	}
}

// TestEventBridgeAnnouncesAvailabilityTransition drives an UNREACH push
// through the bridge and asserts the effective-availability flip is
// announced once on the central's bus — with and without MQTT wiring.
//
// Only the interface-level forced-availability path used to publish that
// event, so a single device the CCU stopped reaching stayed `available`
// on every consumer of the bus (the WebSocket device-lifecycle plane and
// the Matter reachability forward) until the next full resync. The MQTT
// availability topic already flipped from the same transition, which is
// what made the gap invisible.
func TestEventBridgeAnnouncesAvailabilityTransition(t *testing.T) {
	t.Parallel()

	for _, withMQTT := range []bool{true, false} {
		name := "without_mqtt"
		if withMQTT {
			name = "with_mqtt"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, u, d, stop := startedBridgeWS(t, withMQTT)
			t.Cleanup(stop)

			dp := unreachSensor(t, d)
			read := collectAvailabilityEvents(t, u)

			publishUnreach := func(v bool) {
				dp.OnEvent(v)
				u.EventBus.Publish(hmevent.DataPointValueChangedEvent{
					Base: hmevent.NewBase(),
					Key: hmtypes.DataPointKey{
						InterfaceID:    "HmIP-RF",
						ChannelAddress: d.Address + ":0",
						ParamsetKey:    hmenum.ParamsetKeyValues,
						Parameter:      string(hmenum.ParameterUnreach),
					},
					NewValue: hmtypes.BoolValue(v),
				})
			}

			publishUnreach(true)
			waitFor(t, func() bool { return len(read()) == 1 })
			if got := read()[0]; got.Available || got.Address != d.Address ||
				got.CentralName != u.Name() || got.InterfaceID != "HmIP-RF" ||
				got.Cause != hmenum.AvailabilityCauseDevice {
				t.Fatalf("first announcement = %+v, want unreachable by the device's own report", got)
			}

			// The same value again is not a transition — announcing it
			// would put one frame per wire event on every consumer.
			publishUnreach(true)
			time.Sleep(50 * time.Millisecond)
			if n := len(read()); n != 1 {
				t.Fatalf("announcements after a repeated value = %d, want 1", n)
			}

			publishUnreach(false)
			waitFor(t, func() bool { return len(read()) == 2 })
			if got := read()[1]; !got.Available {
				t.Fatalf("recovery announcement = %+v, want available", got)
			}
		})
	}
}

// waitFor polls cond until it holds or the deadline expires. The live
// dispatch hands the MQTT arm to the fan-out worker, so the announcement
// can land on a different goroutine than the publish.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not reached within deadline")
}

// availabilityPublishCount counts how often the device-availability topic of
// addr appears in what the fake client received.
func availabilityPublishCount(pub *mqtt.NoopClient, addr string) int {
	n := 0
	for _, p := range pub.Published() {
		if strings.Contains(p.Topic, addr) && statusSuffix(p.Topic, "/online") {
			n++
		}
	}
	return n
}

// TestPublishInitialSnapshotResetsAvailabilityGate pins that the transition
// gate does not outlive the retained topics it describes. The snapshot runs
// on every broker (re)connect, and a broker that came back without its
// retained store needs the availability topic re-published — the gate would
// otherwise report "no transition" forever and leave every HA entity of the
// device unavailable until the daemon restarts.
func TestPublishInitialSnapshotResetsAvailabilityGate(t *testing.T) {
	t.Parallel()
	eb, pub := buildBridgeEnv(t)
	ctx := context.Background()

	if !eb.markAvailability(ctx, "ccu-01", "HmIP-RF", "AVAILGATE01", true) {
		t.Fatal("first markAvailability must report a transition")
	}
	if eb.markAvailability(ctx, "ccu-01", "HmIP-RF", "AVAILGATE01", true) {
		t.Fatal("repeated markAvailability must stay deduped")
	}
	before := availabilityPublishCount(pub, "AVAILGATE01")

	eb.PublishInitialSnapshot(ctx)

	if !eb.markAvailability(ctx, "ccu-01", "HmIP-RF", "AVAILGATE01", true) {
		t.Fatal("markAvailability after a snapshot pass must publish again")
	}
	if got := availabilityPublishCount(pub, "AVAILGATE01"); got <= before {
		t.Fatalf("availability publishes = %d, want more than %d", got, before)
	}
}

// TestOnDeviceRemovedForgetsAvailability pins the same invariant for a single
// device: the removal retracts the availability topic, so a device readopted
// under the same address must be able to publish `online` again.
func TestOnDeviceRemovedForgetsAvailability(t *testing.T) {
	t.Parallel()
	eb, _ := buildBridgeEnv(t)
	ctx := context.Background()

	eb.markAvailability(ctx, "ccu-01", "HmIP-RF", "AVAILGATE02", true)

	eb.onDeviceRemoved(ctx, false, hmevent.DeviceRemovedEvent{
		CentralName: "ccu-01",
		InterfaceID: "HmIP-RF",
		Address:     "AVAILGATE02",
	})

	if !eb.markAvailability(ctx, "ccu-01", "HmIP-RF", "AVAILGATE02", true) {
		t.Fatal("availability must be publishable again after the topic was retracted")
	}
}

// TestEventBridgeAnnouncesAvailabilityOfSuppressedReachabilityParameter is
// [TestEventBridgeAnnouncesAvailabilityTransition] with the gate the daemon
// actually wires.
//
// UNREACH, STICKY_UNREACH and CONFIG_PENDING are the three parameters that
// carry per-device reachability, and all three are suppressed by the shipped
// visibility rules. A bridge built without a visibility set — which is how
// every other test here builds it — sees them, so an announcement placed
// behind that gate looks correct in the suite and reaches nobody in a running
// daemon: no WebSocket device-availability broadcast, no Matter
// ReachableChanged, no retained availability topic, on every deployment.
func TestEventBridgeAnnouncesAvailabilityOfSuppressedReachabilityParameter(t *testing.T) {
	t.Parallel()

	// The assertion below is only meaningful while the rules really do
	// suppress the parameter carrying the news.
	if visibility.NewRegistry().IsAllowedForChannel(
		"HmIP-STH", "MAINTENANCE", 0, hmenum.ParamsetKeyValues, hmenum.ParameterUnreach,
	) {
		t.Fatal("precondition: the shipped visibility rules are expected to suppress UNREACH")
	}

	reg, d := registryWithDevice(t)
	mqttBridge := mqtt.NewBridge(
		mqtt.BridgeConfig{Base: "openccu-loom", CentralName: "ccu-01", RawEnabled: true},
		mqtt.NewNoopClient(),
	)
	eb := NewEventBridge(reg, ws.NewHub(), mqtt.NewWiring(mqttBridge, nil)).
		WithVisibility(filter.NewAdapter(visibility.NewRegistry()))
	eb.Start(context.Background())
	t.Cleanup(func() { eb.Flush(); eb.Stop() })

	u := reg.List()[0]
	dp := unreachSensor(t, d)
	read := collectAvailabilityEvents(t, u)

	dp.OnEvent(true)
	u.EventBus.Publish(hmevent.DataPointValueChangedEvent{
		Base: hmevent.NewBase(),
		Key: hmtypes.DataPointKey{
			InterfaceID:    "HmIP-RF",
			ChannelAddress: d.Address + ":0",
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterUnreach),
		},
		NewValue: hmtypes.BoolValue(true),
	})

	waitFor(t, func() bool { return len(read()) == 1 })
	if got := read()[0]; got.Available || got.Address != d.Address {
		t.Fatalf("announcement = %+v, want the device announced unavailable", got)
	}
}

// hookedClient wraps a [mqtt.NoopClient] and runs onPublish before each
// write is recorded, so a test can interleave a second call with a
// publish that is still in flight.
type hookedClient struct {
	*mqtt.NoopClient
	onPublish func(topic string, payload []byte)
}

func (c *hookedClient) Publish(ctx context.Context, topic string, payload []byte, qos mqtt.QoS, retain bool, opts ...mqtt.PublishOption) error {
	if c.onPublish != nil {
		c.onPublish(topic, payload)
	}
	return c.NoopClient.Publish(ctx, topic, payload, qos, retain, opts...)
}

// TestOnDeviceRemovedForgetsAvailabilityAfterTheRetraction pins the
// order between clearing the retained availability topic and clearing
// the transition gate that describes it.
//
// The gate has to be cleared, or a device readopted under the same
// address reads as "no transition" and stays unavailable for the life of
// the daemon — that is what [TestOnDeviceRemovedForgetsAvailability]
// covers. Clearing it *first* opens the reverse window: the CCU keeps
// delivering values while the removal callback runs, so an inbound value
// for the device being removed can re-seed the gate with `true` while
// the retraction is still in flight, and the retraction then empties the
// topic underneath it. The gate is left believing a state the broker
// does not hold, and nothing ever publishes `online` again.
//
// The hook below is that interleaving, made deterministic: it fires
// exactly when the availability retraction reaches the client.
func TestOnDeviceRemovedForgetsAvailabilityAfterTheRetraction(t *testing.T) {
	t.Parallel()

	const addr = "AVAILGATE03"
	reg, _ := registryWithDevice(t)
	client := &hookedClient{NoopClient: mqtt.NewNoopClient()}
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base: "openccu-loom", CentralName: "ccu-01", RawEnabled: true,
	}, client)
	eb := NewEventBridge(reg, nil, mqtt.NewWiring(bridge, nil))
	eb.Start(context.Background())
	t.Cleanup(eb.Stop)

	ctx := context.Background()
	eb.markAvailability(ctx, "ccu-01", "HmIP-RF", addr, true)

	var once sync.Once
	client.onPublish = func(topic string, payload []byte) {
		if !strings.HasSuffix(topic, "/"+addr+"/online") || len(payload) != 0 {
			return
		}
		// A wire value for the device being removed, landing while the
		// retraction is in flight.
		once.Do(func() { eb.markAvailability(ctx, "ccu-01", "HmIP-RF", addr, true) })
	}

	eb.onDeviceRemoved(ctx, false, hmevent.DeviceRemovedEvent{
		CentralName: "ccu-01",
		InterfaceID: "HmIP-RF",
		Address:     addr,
	})
	client.onPublish = nil

	if !eb.markAvailability(ctx, "ccu-01", "HmIP-RF", addr, true) {
		t.Fatal("the availability gate outlived the retraction it describes: a readopted device can never publish `online` again")
	}
}
