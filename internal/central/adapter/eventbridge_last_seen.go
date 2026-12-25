// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// lastSeenKey names one device's "last seen" item on the MQTT plane.
type lastSeenKey struct {
	central, iface, device string
}

// lastSeenSlot is the publish state of one device's "last seen" item.
type lastSeenSlot struct {
	// published is the time the item last carried.
	published time.Time
	// window is non-nil while an interval opened by a publish runs; its
	// end checks the model again and publishes what moved meanwhile.
	window *time.Timer
}

// lastSeenThrottle rate-limits the MQTT "last seen" item per device to one
// publish per interval, leading and trailing: the first report after a
// quiet interval goes out at once and opens an interval, reports inside it
// only move the model, and the interval's end publishes the latest time if
// it moved — so the item never stays behind the device's real last report,
// and a burst costs at most two broker writes per interval.
//
// The time published is always read from the model
// ([device.Device.LastRefreshed]) when the publish is decided, never taken
// from the triggering event: [hmevent.DeviceRefreshedEvent] is itself
// throttled and carries the time its own window opened.
type lastSeenThrottle struct {
	mu      sync.Mutex
	slots   map[lastSeenKey]*lastSeenSlot
	stopped bool
}

// slotLocked returns the slot for key, creating it. Caller holds mu.
func (t *lastSeenThrottle) slotLocked(key lastSeenKey) *lastSeenSlot {
	if t.slots == nil {
		t.slots = map[lastSeenKey]*lastSeenSlot{}
	}
	s, ok := t.slots[key]
	if !ok {
		s = &lastSeenSlot{}
		t.slots[key] = s
	}
	return s
}

// reset re-opens the throttle for a started bridge.
func (t *lastSeenThrottle) reset() {
	t.mu.Lock()
	t.stopped = false
	t.mu.Unlock()
}

// stop ends every running interval and drops all state, so no timer of a
// torn-down bridge publishes.
func (t *lastSeenThrottle) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	for key, s := range t.slots {
		if s.window != nil {
			s.window.Stop()
		}
		delete(t.slots, key)
	}
}

// forget drops one device's state. A publish job already queued for it
// finds no slot and does nothing, which keeps a removed device's item from
// being written again behind its retraction.
func (t *lastSeenThrottle) forget(key lastSeenKey) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.slots[key]; ok {
		if s.window != nil {
			s.window.Stop()
		}
		delete(t.slots, key)
	}
}

// claim decides whether at is published now: it is, when no interval is
// running and at is later than what the item carries. A claim opens an
// interval that calls onEnd when it runs out.
func (t *lastSeenThrottle) claim(key lastSeenKey, at time.Time, interval time.Duration, onEnd func()) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped || at.IsZero() {
		return false
	}
	s := t.slotLocked(key)
	if s.window != nil || !at.After(s.published) {
		return false
	}
	s.published = at
	s.window = time.AfterFunc(interval, onEnd)
	return true
}

// windowEnded closes key's interval and reports whether at, read from the
// model at the interval's end, is to be published; a publish opens the
// next interval.
func (t *lastSeenThrottle) windowEnded(key lastSeenKey, at time.Time, interval time.Duration, onEnd func()) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.slots[key]
	if !ok || t.stopped {
		return false
	}
	s.window = nil
	if at.IsZero() || !at.After(s.published) {
		return false
	}
	s.published = at
	s.window = time.AfterFunc(interval, onEnd)
	return true
}

// seed records at as published without opening an interval: the snapshot
// path publishes unthrottled, and the next live report is compared against
// what it wrote.
func (t *lastSeenThrottle) seed(key lastSeenKey, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	s := t.slotLocked(key)
	if at.After(s.published) {
		s.published = at
	}
}

// current reports whether key still has a slot, i.e. whether a queued
// publish for it is still wanted.
func (t *lastSeenThrottle) current(key lastSeenKey) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.slots[key]
	return ok && !t.stopped
}

// lastSeenDiscoveryEvent is the event that asks the MQTT bridge for a
// device's "last seen" entity. Every device has one, so unlike
// [updateDiscoveryEvent] it cannot decline.
func lastSeenDiscoveryEvent(centralName, iface string, d *device.Device) mqtt.LastSeenEvent {
	return mqtt.LastSeenEvent{
		Central:       centralName,
		Interface:     iface,
		DeviceAddress: d.Address,
		DeviceName:    d.Name(),
		Model:         d.Model,
		Device:        d,
	}
}

// publishLastSeenSnapshot announces the device's "last seen" entity and
// publishes the time the model holds, unthrottled: after a daemon restart
// that is the persisted time, so the item is right before the device
// reports again. A device never observed gets the entity and no state.
func (b *EventBridge) publishLastSeenSnapshot(ctx context.Context, centralName, iface string, d *device.Device) {
	if b.mqtt == nil || d == nil {
		return
	}
	bridge := b.mqtt.Bridge()
	if bridge == nil {
		return
	}
	notePublish(ctx, bridge.PublishLastSeenDiscovery(ctx, centralName, lastSeenDiscoveryEvent(centralName, iface, d)))
	at := d.LastRefreshed()
	if at.IsZero() {
		return
	}
	b.lastSeen.seed(lastSeenKey{central: centralName, iface: iface, device: d.Address}, at)
	notePublish(ctx, bridge.PublishDeviceLastSeen(ctx, centralName, iface, d.Address, at))
}

// onDeviceRefreshed moves a device's "last seen" item on the MQTT plane
// when the model reports a new observation, under the per-device interval
// of [mqtt.Bridge.LastSeenInterval]. A device the onboarding wizard has not
// released yet is skipped, as on every other path that reaches the broker.
func (b *EventBridge) onDeviceRefreshed(u *central.Unit, e hmevent.DeviceRefreshedEvent) {
	if b.mqtt == nil || u == nil || !u.IsSouthboundReady() {
		return
	}
	if u.Devices != nil && !u.Devices.IsReleased(hmtypes.ParseWireInterfaceID(e.InterfaceID), e.DeviceAddress) {
		return
	}
	centralName := e.CentralName
	if centralName == "" {
		centralName = u.Name()
	}
	key := lastSeenKey{central: centralName, iface: e.InterfaceID, device: e.DeviceAddress}
	b.lastSeenObserve(u, key, false)
}

// lastSeenObserve reads the device's time from the model and publishes it
// when the throttle lets it through: as the leading edge of an interval
// (windowEnd false) or at an interval's end (windowEnd true).
func (b *EventBridge) lastSeenObserve(u *central.Unit, key lastSeenKey, windowEnd bool) {
	bridge := b.mqtt.Bridge()
	if bridge == nil {
		return
	}
	var at time.Time
	if d, ok := u.ModelRegistry.Get(key.device); ok && d != nil {
		at = d.LastRefreshed()
	}
	interval := bridge.LastSeenInterval()
	onEnd := func() { b.lastSeenObserve(u, key, true) }
	var publish bool
	if windowEnd {
		publish = b.lastSeen.windowEnded(key, at, interval, onEnd)
	} else {
		publish = b.lastSeen.claim(key, at, interval, onEnd)
	}
	if !publish {
		return
	}
	b.enqueueDurable(func(ctx context.Context) {
		if !b.lastSeen.current(key) {
			return
		}
		notePublish(ctx, bridge.PublishDeviceLastSeen(ctx, key.central, key.iface, key.device, at))
	})
}
