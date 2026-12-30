// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/registry"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// testInventoryDelays are defaultInventoryDelays without the wait.
var testInventoryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}

// changingListing is a backend whose listing the test changes, and which
// counts how often it is read.
type changingListing struct {
	*fakeOperations
	mu    sync.Mutex
	descs []hmproto.DeviceDescription
	err   error
	looks int
	// onLook runs before each answer with the number of the look.
	onLook func(look int)
}

func (l *changingListing) ListDevices(context.Context) ([]hmproto.DeviceDescription, error) {
	l.mu.Lock()
	l.looks++
	look, hook := l.looks, l.onLook
	l.mu.Unlock()
	if hook != nil {
		hook(look)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.descs, l.err
}

func (l *changingListing) set(descs ...hmproto.DeviceDescription) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.descs = descs
}

func (l *changingListing) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.looks
}

// serveListing gives h a backend for iface whose listing carries descs, as a
// bring-up does before the interface registers, and lets the looks at that
// listing follow without delay.
func serveListing(t *testing.T, h *CallbackHandlers, iface string, descs ...hmproto.DeviceDescription) *changingListing {
	t.Helper()
	l := &changingListing{fakeOperations: &fakeOperations{kind: backends.KindCCU}, descs: descs}
	w := client.NewValueWriter()
	w.Register(h.unit.Name(), hmtypes.ParseWireInterfaceID(h.canonicalInterfaceID(iface)), l)
	h.SetWriter(w)
	h.inventoryDelays = testInventoryDelays
	t.Cleanup(h.Stop)
	return l
}

// waitInventorySettled waits until no announced device is being built and no
// report is open.
func waitInventorySettled(t *testing.T, h *CallbackHandlers) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		h.inventoryMu.Lock()
		busy := len(h.building)
		for _, q := range h.inventory {
			busy += len(q.reports)
			if q.running {
				busy++
			}
		}
		h.inventoryMu.Unlock()
		if busy == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the callbacks' reports were not settled")
		}
		time.Sleep(time.Millisecond)
	}
}

const inventoryIface = "ccu-01-HmIP-RF"

// inventoryRig is a central holding devices on HmIP-RF that the interface
// lists.
type inventoryRig struct {
	unit    *central.Unit
	h       *CallbackHandlers
	listing *changingListing
	wire    hmtypes.WireInterfaceID
}

func deviceDescs(address string) []hmproto.DeviceDescription {
	return []hmproto.DeviceDescription{
		{Address: address, Type: "HmIP-STH", Children: []string{address + ":1"}},
		{Address: address + ":1", Parent: address, Type: "WEATHER_TRANSMITTER"},
	}
}

func newInventoryRig(t *testing.T, held ...string) *inventoryRig {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	r := &inventoryRig{unit: c, h: NewCallbackHandlers(c, nil), wire: hmtypes.ParseWireInterfaceID(inventoryIface)}
	var listed []hmproto.DeviceDescription
	for _, addr := range held {
		dev := device.New(device.Config{InterfaceID: inventoryIface, Interface: hmenum.InterfaceHmIPRF, Address: addr, Model: "HmIP-STH"})
		c.ModelRegistry.Put(dev)
		c.DeviceRegistry.Put(registry.DeviceEntry{Interface: r.wire, Address: addr, Model: "HmIP-STH"})
		descs := deviceDescs(addr)
		for i := range descs {
			c.DescRegistry.Put(r.wire, descs[i])
		}
		listed = append(listed, descs...)
	}
	r.listing = serveListing(t, r.h, inventoryIface, listed...)
	return r
}

func (r *inventoryRig) has(address string) bool {
	_, ok := r.unit.ModelRegistry.Get(address)
	return ok
}

// TestDeleteDevicesKeepsADeviceTheInterfaceStillLists pins that the report
// of a deletion deletes nothing by itself: the callback port takes no
// authentication, and a device takes its operator settings with it.
func TestDeleteDevicesKeepsADeviceTheInterfaceStillLists(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001", "DEV0000002")
	removed := 0
	defer r.unit.EventBus.Subscribe(func(hmevent.DeviceRemovedEvent) { removed++ })()

	if err := r.h.DeleteDevices(t.Context(), inventoryIface, []string{"DEV0000001", "DEV0000001:1"}); err != nil {
		t.Fatalf("DeleteDevices: %v", err)
	}
	waitInventorySettled(t, r.h)

	if !r.has("DEV0000001") || removed != 0 {
		t.Errorf("device kept = %t, removal events = %d; the listing still carries it", r.has("DEV0000001"), removed)
	}
	if got := r.listing.count(); got != len(testInventoryDelays) {
		t.Errorf("listing read %d times, want %d", got, len(testInventoryDelays))
	}
}

// TestDeleteDevicesWaitsForTheListingToFollow pins the order rfd and hs485d
// keep: they report a deletion before their own list lacks the device, so a
// first listing that still has it must not end the matter.
func TestDeleteDevicesWaitsForTheListingToFollow(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001", "DEV0000002")
	r.listing.onLook = func(look int) {
		if look == 2 {
			r.listing.set(deviceDescs("DEV0000002")...)
		}
	}

	if err := r.h.DeleteDevices(t.Context(), inventoryIface, []string{"DEV0000001"}); err != nil {
		t.Fatalf("DeleteDevices: %v", err)
	}
	waitInventorySettled(t, r.h)

	if r.has("DEV0000001") {
		t.Error("the deleted device is still in the model")
	}
	if !r.has("DEV0000002") {
		t.Error("a device nobody reported as deleted is gone")
	}
}

// TestDeleteDevicesAgainstAnEmptyOrFailedListing pins when absence counts: a
// listing that names nothing is believed only when every device held was
// reported, and one that could not be read never is.
func TestDeleteDevicesAgainstAnEmptyOrFailedListing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		held []string
		err  error
		want bool
	}{
		{"other devices held", []string{"DEV0000001", "DEV0000002"}, nil, true},
		{"the last device", []string{"DEV0000001"}, nil, false},
		{"listing failed", []string{"DEV0000001"}, errors.New("refused"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newInventoryRig(t, tc.held...)
			r.listing.set()
			r.listing.err = tc.err
			if err := r.h.DeleteDevices(t.Context(), inventoryIface, []string{"DEV0000001"}); err != nil {
				t.Fatalf("DeleteDevices: %v", err)
			}
			waitInventorySettled(t, r.h)
			if got := r.has("DEV0000001"); got != tc.want {
				t.Errorf("device kept = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestDeleteDevicesNamesItsOwnInterface pins that an interface has no say
// about another one's devices.
func TestDeleteDevicesNamesItsOwnInterface(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	other := &changingListing{fakeOperations: &fakeOperations{kind: backends.KindCCU}}
	r.h.writer.Register("ccu-01", hmtypes.ParseWireInterfaceID("ccu-01-BidCos-RF"), other)

	for _, id := range []string{"ccu-01-BidCos-RF", "ccu-01-Nowhere"} {
		if err := r.h.DeleteDevices(t.Context(), id, []string{"DEV0000001"}); err != nil {
			t.Fatalf("DeleteDevices(%s): %v", id, err)
		}
	}
	waitInventorySettled(t, r.h)
	if !r.has("DEV0000001") {
		t.Error("a deletion reported for another interface removed the device")
	}
}

// TestReplaceDeviceNeedsTheListingToShowIt pins the same for a replacement:
// the old device goes when the listing has the new one in its place.
func TestReplaceDeviceNeedsTheListingToShowIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		listing []hmproto.DeviceDescription
		want    bool
	}{
		{"old still listed", append(deviceDescs("DEV0000001"), deviceDescs("DEV0000009")...), true},
		{"new not listed", deviceDescs("DEV0000002"), true},
		{"swapped", deviceDescs("DEV0000009"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newInventoryRig(t, "DEV0000001")
			r.listing.set(tc.listing...)
			if err := r.h.ReplaceDevice(t.Context(), inventoryIface, "DEV0000001", "DEV0000009"); err != nil {
				t.Fatalf("ReplaceDevice: %v", err)
			}
			waitInventorySettled(t, r.h)
			if got := r.has("DEV0000001"); got != tc.want {
				t.Errorf("old device kept = %t, want %t", got, tc.want)
			}
		})
	}
}

// announcement is the wire form of descs, as newDevices carries it.
func announcement(descs ...hmproto.DeviceDescription) []value.Value {
	out := make([]value.Value, 0, len(descs))
	for i := range descs {
		out = append(out, value.Struct{Members: []value.Member{
			{Name: "ADDRESS", Value: value.String(descs[i].Address)},
			{Name: "PARENT", Value: value.String(descs[i].Parent)},
			{Name: "TYPE", Value: value.String(descs[i].Type)},
		}})
	}
	return out
}

// TestNewDevicesIgnoresAnUnknownInterface pins that nothing is stored under
// an interface the central does not have: no listing would ever remove it.
func TestNewDevicesIgnoresAnUnknownInterface(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	created := 0
	defer r.unit.EventBus.Subscribe(func(hmevent.DeviceCreatedEvent) { created++ })()
	before := r.unit.DescRegistry.Len()

	if err := r.h.NewDevices(t.Context(), "ccu-01-Nowhere", announcement(deviceDescs("FORGED0001")...)); err != nil {
		t.Fatalf("NewDevices: %v", err)
	}
	waitInventorySettled(t, r.h)
	if got := r.unit.DescRegistry.Len(); got != before || created != 0 {
		t.Errorf("descriptions %d -> %d, creation events %d; want nothing stored", before, got, created)
	}
}

// TestNewDevicesAreComparedWithTheListing pins what an announcement leaves
// behind: a device the interface does not list goes again with its rows, and
// a known device keeps the description and the channels it is listed with.
func TestNewDevicesAreComparedWithTheListing(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	paired := deviceDescs("REAL000001")
	r.listing.set(append(deviceDescs("DEV0000001"), paired...)...)

	forged := append(deviceDescs("FORGED0001"), paired...)
	forged = append(forged,
		hmproto.DeviceDescription{Address: "DEV0000001", Type: "FORGED"},
		hmproto.DeviceDescription{Address: "DEV0000001:77", Parent: "DEV0000001", Type: "FORGED"})
	if err := r.h.NewDevices(t.Context(), inventoryIface, announcement(forged...)); err != nil {
		t.Fatalf("NewDevices: %v", err)
	}
	waitInventorySettled(t, r.h)

	if r.unit.DeviceRegistry.Has(r.wire, "FORGED0001") {
		t.Error("a device the interface does not list stayed in the registry")
	}
	if !r.unit.DeviceRegistry.Has(r.wire, "REAL000001") {
		t.Error("a listed device was not taken over")
	}
	if d, _ := r.unit.DescRegistry.Get(r.wire, "DEV0000001"); d.Type != "HmIP-STH" {
		t.Errorf("type of the known device = %q, want the listed HmIP-STH", d.Type)
	}
	for _, addr := range []string{"FORGED0001", "FORGED0001:1", "DEV0000001:77"} {
		if _, ok := r.unit.DescRegistry.Get(r.wire, addr); ok {
			t.Errorf("the description of %s stayed although it is not listed", addr)
		}
	}
}

// TestNewDevicesKeepsAHeldDeviceOutOfTheRegistry pins that confirming an
// announcement does not go around the hold: a device waiting for the
// operator is not described anywhere but on the inbox, and it leaves the
// inbox when the interface does not list it.
func TestNewDevicesKeepsAHeldDeviceOutOfTheRegistry(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	r.h.SetDelayNewDeviceCreation(true)
	takeStock(r.h, inventoryIface)
	r.listing.set(append(deviceDescs("DEV0000001"), deviceDescs("REAL000001")...)...)

	if err := r.h.NewDevices(t.Context(), inventoryIface,
		announcement(append(deviceDescs("REAL000001"), deviceDescs("FORGED0001")...)...)); err != nil {
		t.Fatalf("NewDevices: %v", err)
	}
	waitInventorySettled(t, r.h)

	if !r.unit.Devices.IsParked(r.wire, "REAL000001") {
		t.Error("the listed device no longer waits for the operator")
	}
	if r.unit.Devices.IsParked(r.wire, "FORGED0001") {
		t.Error("a device the interface does not list still waits for the operator")
	}
	if _, ok := r.unit.DescRegistry.Get(r.wire, "REAL000001"); ok {
		t.Error("the held device reached the description registry")
	}

	// A later announcement cannot change what the operator accepts.
	if err := r.h.NewDevices(t.Context(), inventoryIface, announcement(
		hmproto.DeviceDescription{Address: "REAL000001", Type: "FORGED"},
		hmproto.DeviceDescription{Address: "REAL000001:77", Parent: "REAL000001", Type: "FORGED"})); err != nil {
		t.Fatalf("NewDevices: %v", err)
	}
	waitInventorySettled(t, r.h)
	accepted := r.unit.Devices.TakeDelayedDeviceDescriptions(t.Context(), r.wire, "REAL000001")
	if len(accepted) != 2 || accepted[0].Type != "HmIP-STH" {
		t.Errorf("the inbox holds %+v, want the two listed descriptions", accepted)
	}
}

// TestNewDevicesUnderAForeignInterfaceSparesTheDevice pins that clearing up
// an announcement naming the wrong interface does not reach the device that
// really has the address.
func TestNewDevicesUnderAForeignInterfaceSparesTheDevice(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	const foreign = "ccu-01-BidCos-RF"
	r.h.writer.Register("ccu-01", hmtypes.ParseWireInterfaceID(foreign),
		&changingListing{fakeOperations: &fakeOperations{kind: backends.KindCCU}, descs: deviceDescs("BIDCOS0001")})

	if err := r.h.NewDevices(t.Context(), foreign, announcement(deviceDescs("DEV0000001")...)); err != nil {
		t.Fatalf("NewDevices: %v", err)
	}
	waitInventorySettled(t, r.h)
	if !r.has("DEV0000001") || !r.unit.DeviceRegistry.Has(r.wire, "DEV0000001") {
		t.Error("the device is gone from its own interface")
	}
	if r.unit.DeviceRegistry.Has(hmtypes.ParseWireInterfaceID(foreign), "DEV0000001") {
		t.Error("the device stayed registered under the foreign interface")
	}
}

// TestReplaceDeviceIsNotBlockedByAWrongReport pins that a report naming a
// wrong replacement does not stand in for the right one.
func TestReplaceDeviceIsNotBlockedByAWrongReport(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001", "DEV0000002")
	r.h.inventoryDelays = []time.Duration{50 * time.Millisecond, time.Millisecond}
	r.listing.set(append(deviceDescs("DEV0000002"), deviceDescs("DEV0000009")...)...)
	for _, replacement := range []string{"BOGUS00001", "DEV0000009"} {
		if err := r.h.ReplaceDevice(t.Context(), inventoryIface, "DEV0000001", replacement); err != nil {
			t.Fatalf("ReplaceDevice: %v", err)
		}
	}
	waitInventorySettled(t, r.h)
	if r.has("DEV0000001") {
		t.Error("the replaced device is still in the model")
	}
}

// TestNewDevicesAnnouncedAgainAreComparedAgain pins that an announcement
// arriving while an earlier one is built gets a comparison of its own, also
// when the earlier one's comparison ends first.
func TestNewDevicesAnnouncedAgainAreComparedAgain(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	started, release, looked := make(chan struct{}, 2), make(chan struct{}), make(chan struct{}, 100)
	r.listing.onLook = func(int) { looked <- struct{}{} }
	builds := 0
	r.unit.SetDeviceIngestFn(func(context.Context, string, []hmproto.DeviceDescription) error {
		builds++
		started <- struct{}{}
		if builds == 1 {
			<-release
			return nil
		}
		// The second build outlasts every look at the first.
		for range testInventoryDelays {
			<-looked
		}
		time.Sleep(20 * time.Millisecond)
		return nil
	})
	forged := announcement(
		hmproto.DeviceDescription{Address: "DEV0000001", Type: "FORGED"}, hmproto.DeviceDescription{Address: "FORGED0001", Type: "X"})
	for i := range 2 {
		if err := r.h.NewDevices(t.Context(), inventoryIface, forged); err != nil {
			t.Fatalf("NewDevices: %v", err)
		}
		if i == 0 {
			<-started
		}
	}
	close(release)
	waitInventorySettled(t, r.h)
	if d, _ := r.unit.DescRegistry.Get(r.wire, "DEV0000001"); d.Type != "HmIP-STH" {
		t.Errorf("type of the known device = %q, want the listed HmIP-STH", d.Type)
	}
	if r.unit.DeviceRegistry.Has(r.wire, "FORGED0001") {
		t.Error("the invented device stayed")
	}
}

// TestNewDevicesBoundsWhatWaitsForAConfirmation pins the limit on invented
// devices, in number and in the length of their addresses.
func TestNewDevicesBoundsWhatWaitsForAConfirmation(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	release := make(chan struct{})
	r.unit.SetDeviceIngestFn(func(ctx context.Context, _ string, _ []hmproto.DeviceDescription) error {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	defer close(release)

	flood := make([]hmproto.DeviceDescription, 0, 1+maxInventoryStrangers+500)
	flood = append(flood, hmproto.DeviceDescription{Address: strings.Repeat("A", maxReportedAddress+1), Type: "X"})
	for i := range maxInventoryStrangers + 500 {
		flood = append(flood, hmproto.DeviceDescription{Address: fmt.Sprintf("F%09d", i), Type: "X"})
	}
	if err := r.h.NewDevices(t.Context(), inventoryIface, announcement(flood...)); err != nil {
		t.Fatalf("NewDevices: %v", err)
	}
	r.h.inventoryMu.Lock()
	got := len(r.h.inventory[r.wire].reports)
	r.h.inventoryMu.Unlock()
	if got != maxInventoryStrangers {
		t.Errorf("%d devices wait for a confirmation, want the limit %d", got, maxInventoryStrangers)
	}
}

// TestDeviceCallbacksShareOneLook pins the cost of a burst: however many
// calls one request carries, an interface has one goroutine and one listing
// for them.
func TestDeviceCallbacksShareOneLook(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001", "DEV0000002")
	// Nothing falls due while the calls arrive, however slow the host is.
	r.h.inventoryDelays = []time.Duration{time.Hour, time.Millisecond}
	key := inventoryKey{kind: inventoryChanged, address: "DEV0000001"}
	_ = r.h.UpdateDevice(t.Context(), inventoryIface, "DEV0000001", 0)
	r.h.inventoryMu.Lock()
	first := r.h.inventory[r.wire].reports[key].due
	r.h.inventoryMu.Unlock()
	for range 100 {
		_ = r.h.UpdateDevice(t.Context(), inventoryIface, "DEV0000001", 0)
	}
	r.h.inventoryMu.Lock()
	if again := r.h.inventory[r.wire].reports[key]; again != nil && !again.due.Equal(first) {
		t.Error("repeated reports put the look off")
	}
	r.h.inventoryMu.Unlock()
	for range 2000 {
		_ = r.h.UpdateDevice(t.Context(), inventoryIface, "DEV0000001", 0)
		_ = r.h.ReaddedDevice(t.Context(), inventoryIface, []string{"DEV0000002"})
	}
	r.h.inventoryMu.Lock()
	q := r.h.inventory[r.wire]
	open := len(q.reports)
	for _, report := range q.reports {
		report.due = time.Now()
	}
	r.h.inventoryMu.Unlock()
	if open != 2 {
		t.Errorf("%d reports open, want one per device", open)
	}
	select {
	case q.wake <- struct{}{}:
	default: // a wake-up is waiting already
	}
	waitInventorySettled(t, r.h)
	if got := r.listing.count(); got != 1 {
		t.Errorf("listing read %d times for one burst, want one", got)
	}
}

// TestUpdateDeviceKeepsTheMetadataUntilItIsReadAgain pins the order: without
// a listing the cached descriptions stay, because they still type the
// device's values.
func TestUpdateDeviceKeepsTheMetadataUntilItIsReadAgain(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	r.unit.ParamsetReg.Put(r.wire, "DEV0000001:1", hmenum.ParamsetKeyValues, hmproto.Paramset{"STATE": {Type: "BOOL"}})
	r.listing.set()
	r.listing.err = errors.New("refused")

	if err := r.h.UpdateDevice(t.Context(), inventoryIface, "DEV0000001", 0); err != nil {
		t.Fatalf("UpdateDevice: %v", err)
	}
	waitInventorySettled(t, r.h)
	if _, ok := r.unit.ParamsetReg.Get(r.wire, "DEV0000001:1", hmenum.ParamsetKeyValues); !ok {
		t.Error("the paramset description is gone although nothing replaced it")
	}
}

// TestEventIgnoresAForeignInterface pins that a value reaches the consumers
// only under the interface the device belongs to: each of them keeps an entry
// per interface id.
func TestEventIgnoresAForeignInterface(t *testing.T) {
	t.Parallel()
	r := newInventoryRig(t, "DEV0000001")
	dev, _ := r.unit.ModelRegistry.Get("DEV0000001")
	dev.AddChannel("DEV0000001:1", 1, "KEY_TRANSCEIVER", hmenum.ParamsetKeyValues)
	var seen []string
	defer r.unit.EventBus.Subscribe(func(e hmevent.DeviceTriggerEvent) { seen = append(seen, e.InterfaceID) })()

	for _, id := range []string{"ccu-01-Invented", "ccu-01-BidCos-RF", inventoryIface} {
		if err := r.h.Event(t.Context(), id, "DEV0000001:1", "SEQUENCE_OK", value.Bool(true)); err != nil {
			t.Fatalf("Event(%s): %v", id, err)
		}
	}
	if len(seen) != 1 || seen[0] != inventoryIface {
		t.Errorf("events reached the bus under %q, want only %q", seen, inventoryIface)
	}
}
