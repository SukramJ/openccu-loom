// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// lastSeenFixture is a started EventBridge over one released device whose
// VALUES data point is wired to the bus the way the device pipeline wires
// it ([wireDeviceRefreshedToBus]), publishing to a recording client.
type lastSeenFixture struct {
	eb     *EventBridge
	unit   *central.Unit
	dev    *device.Device
	dp     *generic.Sensor[float64]
	client *mqtt.NoopClient
}

func newLastSeenFixture(t *testing.T, interval time.Duration, discovery bool) *lastSeenFixture {
	t.Helper()
	reg, d := registryWithDevice(t)
	u, _ := reg.Get("ccu-01")
	ch := d.AddChannel(d.Address+":1", 1, "WEATHER_TRANSMIT", hmenum.ParamsetKeyValues)
	key, err := hmtypes.NewDataPointKey("HmIP-RF", d.Address+":1", hmenum.ParamsetKeyValues, "ACTUAL_TEMPERATURE")
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	dp := generic.NewFloatSensor(generic.Spec{Key: key, Descriptor: hmproto.ParameterData{}, CentralName: "ccu-01"})
	ch.Put(dp)
	wireDeviceRefreshedToBus(u.EventBus, "ccu-01", d)

	client := mqtt.NewNoopClient()
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base: "openccu-loom", CentralName: "ccu-01", RawEnabled: true,
		HADiscoveryEnabled: discovery, LastSeenInterval: interval,
	}, client)
	eb := NewEventBridge(reg, nil, mqtt.NewWiring(bridge, nil))
	eb.Start(context.Background())
	t.Cleanup(eb.Stop)
	return &lastSeenFixture{eb: eb, unit: u, dev: d, dp: dp, client: client}
}

// lastSeenValues returns the `val` of every last_seen publish so far, in
// order; an empty payload (a retraction) reads as "".
func (f *lastSeenFixture) lastSeenValues(t *testing.T) []string {
	t.Helper()
	return f.lastSeenValuesFrom(t, 0)
}

// lastSeenValuesFrom is [lastSeenFixture.lastSeenValues] over the
// publishes from index from on.
func (f *lastSeenFixture) lastSeenValuesFrom(t *testing.T, from int) []string {
	t.Helper()
	var out []string
	for _, p := range f.client.Published()[from:] {
		if !statusSuffix(p.Topic, "/"+f.dev.Address+"/last_seen") {
			continue
		}
		if len(p.Payload) == 0 {
			out = append(out, "")
			continue
		}
		var body struct {
			Val string `json:"val"`
		}
		if err := json.Unmarshal(p.Payload, &body); err != nil {
			t.Fatalf("last_seen payload: %v", err)
		}
		out = append(out, body.Val)
	}
	return out
}

func rfc(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

// TestLastSeenPublishesLeadingAndTrailingPerInterval drives reports through
// the real path — data point, device refresh bus event, EventBridge — and
// pins the interval: the first report goes out at once, a second report
// inside the interval is held back, and the interval's end publishes it, so
// the item lands on the device's real last report. Both reports carry the
// same value: a cyclic report that changes nothing still advances the item.
func TestLastSeenPublishesLeadingAndTrailingPerInterval(t *testing.T) {
	t.Parallel()
	const interval = 300 * time.Millisecond
	f := newLastSeenFixture(t, interval, false)

	t0 := time.Now()
	f.dp.OnEventAt(21.5, t0)
	f.eb.Flush()
	if got := f.lastSeenValues(t); len(got) != 1 || got[0] != rfc(t0) {
		t.Fatalf("after the first report: %v, want [%s]", got, rfc(t0))
	}

	t1 := t0.Add(10 * time.Millisecond)
	f.dp.OnEventAt(21.5, t1) // unchanged value, inside the interval
	f.eb.Flush()
	if got := f.lastSeenValues(t); len(got) != 1 {
		t.Fatalf("a report inside the interval published at once: %v", got)
	}

	waitFor(t, func() bool { f.eb.Flush(); return len(f.lastSeenValues(t)) == 2 })
	if got := f.lastSeenValues(t); got[1] != rfc(t1) {
		t.Fatalf("interval end published %q, want %q", got[1], rfc(t1))
	}

	// Nothing moved during the second interval: its end publishes nothing.
	time.Sleep(2 * interval)
	f.eb.Flush()
	if got := f.lastSeenValues(t); len(got) != 2 {
		t.Fatalf("an interval without a report published: %v", got)
	}
}

// TestLastSeenDoesNotAdvanceOnReseed pins that the bulk reseed, which reads
// the CCU's value store and not the device, leaves the item alone.
func TestLastSeenDoesNotAdvanceOnReseed(t *testing.T) {
	t.Parallel()
	f := newLastSeenFixture(t, 50*time.Millisecond, false)

	t0 := time.Now().Add(-time.Minute)
	f.dp.OnEventAt(21.5, t0)
	f.eb.Flush()
	time.Sleep(100 * time.Millisecond) // past the interval

	f.dp.OnSeedValue(22.0)
	// A reseed publishes no refresh event; a forced pass over the model
	// must find nothing to publish either.
	f.eb.onDeviceRefreshed(f.unit, hmevent.DeviceRefreshedEvent{
		CentralName: "ccu-01", InterfaceID: "HmIP-RF", DeviceAddress: f.dev.Address,
	})
	f.eb.Flush()
	if got := f.lastSeenValues(t); len(got) != 1 || got[0] != rfc(t0) {
		t.Fatalf("after a reseed: %v, want only [%s]", got, rfc(t0))
	}
}

// TestLastSeenSnapshotPublishesTheModelTime pins the restart case: the
// snapshot pass publishes the entity and the time the model holds — after a
// restart the persisted one — before the device reports again.
func TestLastSeenSnapshotPublishesTheModelTime(t *testing.T) {
	t.Parallel()
	f := newLastSeenFixture(t, time.Hour, true)
	persisted := time.Date(2030, 5, 1, 9, 30, 0, 0, time.UTC)
	f.dp.OnEventAt(21.5, persisted)
	f.eb.Flush()
	from := len(f.client.Published())

	f.eb.publishDeviceSnapshot(context.Background(), "ccu-01", f.dev)

	if got := f.lastSeenValuesFrom(t, from); len(got) != 1 || got[0] != rfc(persisted) {
		t.Fatalf("snapshot published %v, want [%s]", got, rfc(persisted))
	}
	var announced bool
	for _, p := range f.client.Published()[from:] {
		if strings.HasPrefix(p.Topic, "homeassistant/sensor/") && strings.HasSuffix(p.Topic, "_last_seen/config") {
			announced = true
		}
	}
	if !announced {
		t.Fatal("snapshot announced no last_seen sensor")
	}
}

// TestLastSeenRemovedDeviceIsNotRepublished pins that a removal ends the
// device's interval: the time the interval end would have published is
// dropped, so the retracted item stays empty.
func TestLastSeenRemovedDeviceIsNotRepublished(t *testing.T) {
	t.Parallel()
	const interval = 100 * time.Millisecond
	f := newLastSeenFixture(t, interval, false)

	t0 := time.Now()
	f.dp.OnEventAt(21.5, t0)
	f.dp.OnEventAt(21.5, t0.Add(5*time.Millisecond)) // held for the interval end
	f.eb.Flush()

	f.eb.onDeviceRemoved(context.Background(), false, hmevent.DeviceRemovedEvent{
		CentralName: "ccu-01", InterfaceID: "HmIP-RF", Address: f.dev.Address,
	})
	time.Sleep(3 * interval)
	f.eb.Flush()

	got := f.lastSeenValues(t)
	if len(got) == 0 || got[len(got)-1] != "" {
		t.Fatalf("last_seen after removal: %v, want the retraction last", got)
	}
}
