// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"slices"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// maxHistoryPerDevice bounds the entries one device keeps; the oldest go
// first. A flapping device fills it with availability changes, and the
// newest of those are the ones a report asks about.
const maxHistoryPerDevice = 32

// maxHistoryDevices bounds the devices the history tracks. A central
// holds far fewer; the bound only stops an endless stream of addresses
// (a removal and re-creation loop) from growing the map without end. The
// device touched longest ago goes first.
const maxHistoryDevices = 4096

// HistoryKind is the kind of one entry of a device's history.
type HistoryKind string

// HistoryKind values.
const (
	// HistoryCreated is a device that appeared while the daemon ran: paired
	// or found by a refresh, not loaded at start.
	HistoryCreated HistoryKind = "created"
	// HistoryRemoved is a device the CCU deleted.
	HistoryRemoved HistoryKind = "removed"
	// HistoryRenamed is a new name of the device.
	HistoryRenamed HistoryKind = "renamed"
	// HistoryReplaced is a replacement: Other names the device on the other
	// side of it.
	HistoryReplaced HistoryKind = "replaced"
	// HistoryReadded is the device paired again.
	HistoryReadded HistoryKind = "readded"
	// HistoryAvailability is a change of the device's effective
	// availability.
	HistoryAvailability HistoryKind = "availability"
)

// HistoryEntry is one observation of a device's history.
type HistoryEntry struct {
	At   time.Time
	Kind HistoryKind
	// Name is the name after a rename; PreviousName the one before.
	Name         string
	PreviousName string
	// Other is the other device of a replacement — the new one in the old
	// device's history and the old one in the new device's — OtherModel
	// its type, and Replacement whether this device is the new one.
	Other       string
	OtherModel  string
	Replacement bool
	// Available and Cause are an availability change's new state and what
	// moved it.
	Available bool
	Cause     hmenum.AvailabilityCause
}

// DeviceHistory is what the daemon saw of one device while it ran: its
// name and model as last known, whether the model holds it now, and its
// entries, oldest first.
type DeviceHistory struct {
	Address string
	Name    string
	Model   string
	// Present reports that the device is in the central's model.
	Present bool
	Entries []HistoryEntry
	// Dropped counts the entries the bound pushed out.
	Dropped int
}

// deviceTrack is one device's history.
type deviceTrack struct {
	name    string
	model   string
	present bool
	entries []HistoryEntry
	dropped int
	touched time.Time
}

// deviceHistory is the device history of one central.
type deviceHistory struct {
	mu      sync.Mutex
	devices map[string]*deviceTrack
}

func newDeviceHistory() *deviceHistory {
	return &deviceHistory{devices: map[string]*deviceTrack{}}
}

// track returns the track of address, creating it; mu must be held.
func (h *deviceHistory) track(address string, now time.Time) *deviceTrack {
	t, ok := h.devices[address]
	if !ok {
		if len(h.devices) >= maxHistoryDevices {
			h.evictLocked()
		}
		t = &deviceTrack{}
		h.devices[address] = t
	}
	t.touched = now
	return t
}

// evictLocked drops the device touched longest ago.
func (h *deviceHistory) evictLocked() {
	var oldest string
	var at time.Time
	for addr, t := range h.devices {
		if oldest == "" || t.touched.Before(at) {
			oldest, at = addr, t.touched
		}
	}
	delete(h.devices, oldest)
}

func (t *deviceTrack) add(e HistoryEntry) {
	if len(t.entries) >= maxHistoryPerDevice {
		t.entries = slices.Delete(t.entries, 0, 1)
		t.dropped++
	}
	t.entries = append(t.entries, e)
}

// created records a device the model took in. A device loaded at start
// or from the cache only seeds its name and model: it did not appear, the
// daemon started.
func (h *deviceHistory) created(address, name, model string, source hmenum.SourceOfDeviceCreation, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.track(address, now)
	appeared := !t.present && source != hmenum.SourceOfDeviceCreationInit && source != hmenum.SourceOfDeviceCreationCache
	t.present = true
	if model != "" {
		t.model = model
	}
	if name != "" {
		t.name = name
	}
	if appeared {
		t.add(HistoryEntry{At: now, Kind: HistoryCreated, Name: name})
	}
}

// removed records a deletion by the CCU.
func (h *deviceHistory) removed(address string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.track(address, now)
	t.present = false
	t.add(HistoryEntry{At: now, Kind: HistoryRemoved})
}

// renamed records name as the device's name when it differs from the one
// known; the first name the history learns is no rename.
func (h *deviceHistory) renamed(address, name string, now time.Time) {
	if name == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.track(address, now)
	prev := t.name
	t.name = name
	if prev != "" && prev != name {
		t.add(HistoryEntry{At: now, Kind: HistoryRenamed, Name: name, PreviousName: prev})
	}
}

// replaced records a replacement in both devices' histories.
func (h *deviceHistory) replaced(e *hmevent.DeviceReplacedEvent, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := h.track(e.OldAddress, now)
	if e.OldModel != "" {
		old.model = e.OldModel
	}
	old.add(HistoryEntry{At: now, Kind: HistoryReplaced, Other: e.NewAddress, OtherModel: e.NewModel})
	nw := h.track(e.NewAddress, now)
	if e.NewModel != "" {
		nw.model = e.NewModel
	}
	nw.add(HistoryEntry{At: now, Kind: HistoryReplaced, Other: e.OldAddress, OtherModel: e.OldModel, Replacement: true})
}

// readded records the device paired again.
func (h *deviceHistory) readded(address string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.track(address, now).add(HistoryEntry{At: now, Kind: HistoryReadded})
}

// availability records a change of the device's effective availability.
func (h *deviceHistory) availability(address string, available bool, cause hmenum.AvailabilityCause, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.track(address, now).add(HistoryEntry{At: now, Kind: HistoryAvailability, Available: available, Cause: cause})
}

// get returns the history of address; false when the history holds none.
func (h *deviceHistory) get(address string) (DeviceHistory, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.devices[address]
	if !ok {
		return DeviceHistory{}, false
	}
	return DeviceHistory{
		Address: address, Name: t.name, Model: t.model, Present: t.present,
		Entries: slices.Clone(t.entries), Dropped: t.dropped,
	}, true
}

// subscribeHistory feeds the device history from the central's bus: the
// device's appearance, removal, renames, replacement, re-pairing and
// availability. The bus is the central's own, so every event is this
// central's.
func (r *Recorder) subscribeHistory(bus *events.Bus) []func() {
	h := r.history
	name := func(interfaceID, address string) (string, string) {
		if r.devices == nil {
			return "", ""
		}
		f, ok := r.devices(interfaceID, address)
		if !ok {
			return "", ""
		}
		return f.Name, f.Model
	}
	return []func(){
		bus.Subscribe(func(e hmevent.DeviceCreatedEvent) {
			n, m := name(e.InterfaceID, e.Address)
			if e.Model != "" {
				m = e.Model
			}
			h.created(e.Address, n, m, e.Source, r.now())
		}),
		bus.Subscribe(func(e hmevent.DeviceRemovedEvent) {
			// A teardown re-pulls the model at once; the device was not
			// deleted.
			if !e.ModelTeardown {
				h.removed(e.Address, r.now())
			}
		}),
		bus.Subscribe(func(e hmevent.DeviceMetadataChangedEvent) {
			n, _ := name(e.InterfaceID, e.Address)
			h.renamed(e.Address, n, r.now())
		}),
		bus.Subscribe(func(e hmevent.DeviceReplacedEvent) {
			h.replaced(&e, r.now())
		}),
		bus.Subscribe(func(e hmevent.DeviceReaddedEvent) {
			h.readded(e.Address, r.now())
		}),
		bus.Subscribe(func(e hmevent.DeviceLifecycleEvent) {
			if e.Subtype == hmenum.DeviceLifecycleSubtypeAvailabilityChanged {
				h.availability(e.Address, e.Available, e.Cause, r.now())
			}
		}),
	}
}

// DeviceHistory returns what the recorder saw of the device at address
// (a device address, without a channel) while the daemon ran; false when
// it saw nothing of it.
func (r *Recorder) DeviceHistory(address string) (DeviceHistory, bool) {
	if r == nil || r.history == nil {
		return DeviceHistory{}, false
	}
	return r.history.get(address)
}
