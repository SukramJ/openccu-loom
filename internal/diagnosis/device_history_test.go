// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"strconv"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// historyHarness is a recorder whose device model is a name table.
type historyHarness struct {
	bus   *events.Bus
	rec   *Recorder
	names map[string]string
}

func newHistoryHarness(t *testing.T) *historyHarness {
	t.Helper()
	h := &historyHarness{bus: events.NewBus(), names: map[string]string{}}
	h.rec = NewRecorder(tCentral, h.bus, mustCatalog(t), WithDeviceLookup(func(_, dev string) (DeviceFlags, bool) {
		n, ok := h.names[dev]
		return DeviceFlags{Name: n, Model: "HmIP-PS"}, ok
	}))
	t.Cleanup(h.rec.Close)
	return h
}

func (h *historyHarness) history(t *testing.T, addr string) DeviceHistory {
	t.Helper()
	got, ok := h.rec.DeviceHistory(addr)
	if !ok {
		t.Fatalf("the recorder saw nothing of %s", addr)
	}
	return got
}

func kinds(h *DeviceHistory) []HistoryKind {
	out := make([]HistoryKind, 0, len(h.Entries))
	for i := range h.Entries {
		out = append(out, h.Entries[i].Kind)
	}
	return out
}

// TestDeviceHistoryLoadIsNoAppearance: a device the daemon loaded at
// start seeds its name and model; it did not appear. A device paired
// while the daemon ran did.
func TestDeviceHistoryLoadIsNoAppearance(t *testing.T) {
	t.Parallel()
	h := newHistoryHarness(t)
	h.names["0001A"] = "Lamp"
	h.names["0001B"] = "Pump"
	h.bus.Publish(hmevent.DeviceCreatedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A", Source: hmenum.SourceOfDeviceCreationInit})
	h.bus.Publish(hmevent.DeviceCreatedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001B", Model: "HmIP-FSM", Source: hmenum.SourceOfDeviceCreationNew})

	a := h.history(t, "0001A")
	if a.Name != "Lamp" || a.Model != "HmIP-PS" || !a.Present || len(a.Entries) != 0 {
		t.Errorf("loaded device = %+v, want name/model seeded, present, no entry", a)
	}
	b := h.history(t, "0001B")
	if b.Model != "HmIP-FSM" || len(b.Entries) != 1 || b.Entries[0].Kind != HistoryCreated {
		t.Errorf("paired device = %+v, want the event's model and one created entry", b)
	}
}

// TestDeviceHistoryRenameNeedsAnotherName: a metadata change records a
// rename only when the name moved; a room change is none.
func TestDeviceHistoryRenameNeedsAnotherName(t *testing.T) {
	t.Parallel()
	h := newHistoryHarness(t)
	h.names["0001A"] = "Lamp"
	h.bus.Publish(hmevent.DeviceCreatedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A", Source: hmenum.SourceOfDeviceCreationCache})
	h.bus.Publish(hmevent.DeviceMetadataChangedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A"})
	h.names["0001A"] = "Desk lamp"
	h.bus.Publish(hmevent.DeviceMetadataChangedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A"})

	got := h.history(t, "0001A")
	if len(got.Entries) != 1 {
		t.Fatalf("entries = %v, want one rename", kinds(&got))
	}
	if e := got.Entries[0]; e.Kind != HistoryRenamed || e.Name != "Desk lamp" || e.PreviousName != "Lamp" {
		t.Errorf("rename = %+v, want Lamp → Desk lamp", e)
	}
	if got.Name != "Desk lamp" {
		t.Errorf("name = %q, want the new one", got.Name)
	}
}

// TestDeviceHistoryReplacementJoinsBothDevices: the replacement is in
// both devices' histories, each naming the other and which side it is.
func TestDeviceHistoryReplacementJoinsBothDevices(t *testing.T) {
	t.Parallel()
	h := newHistoryHarness(t)
	h.bus.Publish(hmevent.DeviceRemovedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001OLD"})
	h.bus.Publish(hmevent.DeviceReplacedEvent{
		CentralName: tCentral, InterfaceID: tBidCos,
		OldAddress: "0001OLD", NewAddress: "0001NEW", OldModel: "HmIP-PS", NewModel: "HmIP-PSM",
	})

	old := h.history(t, "0001OLD")
	if got := kinds(&old); len(got) != 2 || got[0] != HistoryRemoved || got[1] != HistoryReplaced {
		t.Fatalf("old device entries = %v, want removed, replaced", got)
	}
	if e := old.Entries[1]; e.Other != "0001NEW" || e.OtherModel != "HmIP-PSM" || e.Replacement || old.Present {
		t.Errorf("old side = %+v (present %v), want the new device named, not the replacement, absent", e, old.Present)
	}
	nw := h.history(t, "0001NEW")
	if len(nw.Entries) != 1 || nw.Entries[0].Other != "0001OLD" || !nw.Entries[0].Replacement || nw.Model != "HmIP-PSM" {
		t.Errorf("new side = %+v, want the old device named as the replaced one", nw)
	}
}

// TestDeviceHistoryKeepsAvailabilityWithItsCause and the re-pairing; a
// model teardown is no removal.
func TestDeviceHistoryKeepsAvailabilityWithItsCause(t *testing.T) {
	t.Parallel()
	h := newHistoryHarness(t)
	h.bus.Publish(hmevent.DeviceLifecycleEvent{
		CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A",
		Subtype: hmenum.DeviceLifecycleSubtypeAvailabilityChanged, Available: false, Cause: hmenum.AvailabilityCauseInterface,
	})
	h.bus.Publish(hmevent.DeviceLifecycleEvent{
		CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A",
		Subtype: hmenum.DeviceLifecycleSubtypeUpdated,
	})
	h.bus.Publish(hmevent.DeviceRemovedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A", ModelTeardown: true})
	h.bus.Publish(hmevent.DeviceReaddedEvent{CentralName: tCentral, InterfaceID: tBidCos, Address: "0001A"})

	got := h.history(t, "0001A")
	if k := kinds(&got); len(k) != 2 || k[0] != HistoryAvailability || k[1] != HistoryReadded {
		t.Fatalf("entries = %v, want availability, readded", k)
	}
	if e := got.Entries[0]; e.Available || e.Cause != hmenum.AvailabilityCauseInterface {
		t.Errorf("availability = %+v, want unreachable by the interface", e)
	}
}

// TestDeviceHistoryIsBounded per device, the oldest entries first, and
// across devices, the device touched longest ago first.
func TestDeviceHistoryIsBounded(t *testing.T) {
	t.Parallel()
	h := newDeviceHistory()
	now := time.Now()
	for i := range maxHistoryPerDevice + 3 {
		h.availability("0001A", i%2 == 0, hmenum.AvailabilityCauseDevice, now.Add(time.Duration(i)*time.Second))
	}
	got, _ := h.get("0001A")
	if len(got.Entries) != maxHistoryPerDevice || got.Dropped != 3 {
		t.Errorf("one device: %d entries, %d dropped; want %d and 3", len(got.Entries), got.Dropped, maxHistoryPerDevice)
	}
	if first := got.Entries[0].At; !first.Equal(now.Add(3 * time.Second)) {
		t.Errorf("oldest kept entry at %v, want the fourth", first)
	}
	for i := range maxHistoryDevices {
		h.readded("D"+strconv.Itoa(i), now.Add(time.Hour+time.Duration(i)*time.Millisecond))
	}
	if _, ok := h.get("0001A"); ok {
		t.Error("the device touched longest ago survived the device bound")
	}
	if _, ok := h.get("D0"); !ok {
		t.Error("a newer device was evicted instead of the oldest")
	}
}
