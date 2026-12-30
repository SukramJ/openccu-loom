// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// The callback listener takes no authentication, so what a callback says
// about the devices of an interface is a reason to look, not a fact. This
// file keeps the open reports of each interface and settles them against the
// interface's own listDevices answer, in one goroutine per interface however
// many reports arrive.

// inventoryKind is what a callback reported about a device. The order is the
// order one look settles its reports in: a replacement moves the old device
// before a deletion of the same address is considered.
type inventoryKind int

const (
	// inventoryReplaced: another device took this one's place.
	inventoryReplaced inventoryKind = iota
	// inventoryDeleted: the device was deleted.
	inventoryDeleted
	// inventoryAnnounced: the device, or a new description of it, was
	// announced and has been taken over already.
	inventoryAnnounced
	// inventoryChanged: the device's descriptions have to be read again.
	inventoryChanged
)

// String names the callback a report came from, for the log.
func (k inventoryKind) String() string {
	switch k {
	case inventoryReplaced:
		return "replaced"
	case inventoryDeleted:
		return "deleted"
	case inventoryAnnounced:
		return "announced"
	case inventoryChanged:
		return "changed"
	}
	return "unknown"
}

// inventoryKey identifies one open report. A repeated one adds nothing.
type inventoryKey struct {
	kind    inventoryKind
	address string
	// replacement is the new device's address of an inventoryReplaced. It
	// is part of the key so that a report naming a wrong one does not stand
	// in for the right one.
	replacement string
}

// inventoryReport is the state of one open report.
type inventoryReport struct {
	// looks counts the listings that did not settle the report.
	looks int
	// due is when the next look takes the report up. Zero while an
	// announced device is still being built.
	due time.Time
	// stranger marks a report naming an address the interface did not hold
	// when it was reported, also when the report is opened again after the
	// device was taken over. Only those count against maxInventoryStrangers.
	stranger bool
}

// inventoryQueue holds the open reports of one interface.
type inventoryQueue struct {
	reports   map[inventoryKey]*inventoryReport
	strangers int
	running   bool
	// wake tells the running goroutine that a report became due earlier
	// than the one it is waiting for.
	wake chan struct{}
}

// defaultInventoryDelays is the wait before each look at the listing. The
// first collects a burst. The others exist because a report can precede the
// change it reports: rfd and hs485d send deleteDevices before they take the
// device out of their own list (../OpenCCU-Base/src/rfd/RFManager.cpp:961-964,
// ../OpenCCU-Base/src/hs485d/HS485Manager.cpp:615-618).
var defaultInventoryDelays = []time.Duration{time.Second, 5 * time.Second, 15 * time.Second, 40 * time.Second}

const (
	// maxInventoryStrangers bounds the open reports about devices the
	// interface does not hold. It leaves room for a fleet announced to an
	// empty model.
	maxInventoryStrangers = 4096
	// maxAnnouncedDescriptions bounds the announced descriptions, one per
	// device and channel, that wait for the running ingest.
	maxAnnouncedDescriptions = 65536
	// maxReportedAddress bounds an address a callback reports. A device or
	// channel address is some twenty characters.
	maxReportedAddress = 128
)

// holds reports whether address is a device or channel this process has on
// iface: in the model, in a registry or on the inbox.
func (h *CallbackHandlers) holds(iface hmtypes.WireInterfaceID, address string) bool {
	if dev, ok := h.unit.ModelRegistry.Get(address); ok && dev != nil {
		return dev.InterfaceID == string(iface)
	}
	if h.unit.DeviceRegistry.Has(iface, address) {
		return true
	}
	if _, ok := h.unit.DescRegistry.Get(iface, address); ok {
		return true
	}
	return h.unit.Devices != nil && h.unit.Devices.IsParked(iface, address)
}

// noteInventory opens a report and has the interface's listing looked at
// after the first delay.
func (h *CallbackHandlers) noteInventory(iface hmtypes.WireInterfaceID, key inventoryKey) {
	if len(key.address) > maxReportedAddress || len(key.replacement) > maxReportedAddress {
		return
	}
	stranger := !h.holds(iface, key.address) || (key.replacement != "" && !h.holds(iface, key.replacement))
	h.inventoryMu.Lock()
	defer h.inventoryMu.Unlock()
	if h.openReport(iface, key, &inventoryReport{
		due:      time.Now().Add(h.inventoryDelays[0]),
		stranger: stranger,
	}) {
		h.startInventory(iface)
	}
}

// openReport files a report unless the same one is open already, and
// reports whether it is open afterwards. The caller holds inventoryMu.
func (h *CallbackHandlers) openReport(iface hmtypes.WireInterfaceID, key inventoryKey, r *inventoryReport) bool {
	q := h.inventory[iface]
	if q == nil {
		q = &inventoryQueue{reports: make(map[inventoryKey]*inventoryReport), wake: make(chan struct{}, 1)}
		h.inventory[iface] = q
	}
	if open := q.reports[key]; open != nil {
		if r.due.IsZero() {
			// Announced again: the look has to follow this ingest too.
			open.due = time.Time{}
		}
		return true
	}
	if r.stranger && q.strangers >= maxInventoryStrangers {
		h.logger.Debug("callback.inventory.full",
			slog.String("interface", string(iface)),
			slog.String("report", key.kind.String()),
			slog.String("address", key.address))
		return false
	}
	q.put(key, r)
	return true
}

// put files r under key. The caller holds inventoryMu.
func (q *inventoryQueue) put(key inventoryKey, r *inventoryReport) {
	q.reports[key] = r
	if r.stranger {
		q.strangers++
	}
}

// startInventory makes sure a goroutine serves iface's reports and knows of
// the newest one. The caller holds inventoryMu.
func (h *CallbackHandlers) startInventory(iface hmtypes.WireInterfaceID) {
	q := h.inventory[iface]
	if q.running {
		select {
		case q.wake <- struct{}{}:
		default:
		}
		return
	}
	q.running = h.goBackground(func() { h.serveInventory(iface, q) })
}

// serveInventory settles iface's reports as they become due and returns when
// none is waiting for a look.
func (h *CallbackHandlers) serveInventory(iface hmtypes.WireInterfaceID, q *inventoryQueue) {
	for {
		h.inventoryMu.Lock()
		// The reports of one burst fall due microseconds apart; a tenth of
		// the first delay ahead takes them up together.
		due, next := q.takeDue(time.Now().Add(h.inventoryDelays[0] / 10))
		if len(due) == 0 && next.IsZero() {
			q.running = false
			h.inventoryMu.Unlock()
			return
		}
		h.inventoryMu.Unlock()

		if len(due) > 0 {
			runSafely(h.logger, "callback.inventory", func() { h.lookAtInventory(iface, due) })
			if h.ctx.Err() != nil {
				return
			}
			continue
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-h.ctx.Done():
			timer.Stop()
			return
		case <-q.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// takeDue removes the reports due by then and returns them with the time the
// next one is due, zero when none is waiting for a look. The caller holds
// inventoryMu.
func (q *inventoryQueue) takeDue(by time.Time) (due map[inventoryKey]*inventoryReport, next time.Time) {
	due = make(map[inventoryKey]*inventoryReport)
	for key, r := range q.reports {
		switch {
		case r.due.IsZero():
		case !r.due.After(by):
			due[key] = r
			delete(q.reports, key)
			if r.stranger {
				q.strangers--
			}
		case next.IsZero() || r.due.Before(next):
			next = r.due
		}
	}
	return due, next
}

// lookAtInventory reads iface's listing once and settles reports with it:
//
//   - a deleted device is dropped once the listing lacks it;
//   - a replaced device gives way once the listing has the new one and lacks
//     the old one;
//   - an announced device takes its descriptions from the listing, and is
//     dropped when the last look still lacks it;
//   - a changed device has its descriptions and paramset descriptions read
//     again once the listing has it. Until then what is cached stays,
//     because stale metadata still types the device's values.
//
// A report the listing does not settle waits for the next look. After the
// last one the model stays as it is; the comparison that follows a
// reconnect ([ccuGeneration.pruneUnlisted]) and the one at start remain.
func (h *CallbackHandlers) lookAtInventory(iface hmtypes.WireInterfaceID, reports map[inventoryKey]*inventoryReport) {
	ctx, cancel := context.WithTimeout(h.ctx, deviceRefreshTimeout)
	defer cancel()

	b, ok := h.backendOf(iface, "callback.inventory")
	if !ok {
		return // the interface was taken down, and its devices with it
	}
	descs, err := b.ListDevices(ctx)
	if h.ctx.Err() != nil {
		return
	}
	if err != nil {
		h.logger.Warn("callback.inventory.list_failed",
			slog.String("interface", string(iface)),
			slog.Int("reports", len(reports)),
			slog.String("err", err.Error()))
	}
	listing := newListedDevices(descs)
	// Absence counts only in a listing that can be true.
	complete := err == nil && (len(descs) > 0 || h.emptyListingPlausible(iface, reports))

	keys := slices.SortedFunc(maps.Keys(reports), func(a, b inventoryKey) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.address, b.address), cmp.Compare(a.replacement, b.replacement))
	})
	described := make(map[string][]string)
	for _, addr := range h.unit.DescRegistry.GetAddresses(iface) {
		root := deviceAddressOf(addr)
		described[root] = append(described[root], addr)
	}
	applied := false
	var invented []string
	for _, key := range keys {
		if h.ctx.Err() != nil {
			return
		}
		r := reports[key]
		present := listing.has(key.address)
		last := r.looks+1 >= len(h.inventoryDelays)
		settled := false
		switch key.kind {
		case inventoryReplaced:
			if settled = complete && listing.has(key.replacement) && !present; settled {
				h.replaceListed(ctx, b, iface, listing, key.address, key.replacement)
			}
		case inventoryDeleted:
			if settled = complete && !present; settled {
				h.dropDevice(ctx, iface, key.address)
			}
		case inventoryAnnounced:
			switch {
			case present:
				// A device waiting for the operator stays out of the registry;
				// it is built from what the inbox holds.
				if !h.unit.Devices.RefreshParked(iface, key.address, listing.byDevice[key.address]) {
					h.adoptListed(iface, listing.byDevice[key.address], described[key.address])
				}
				settled = true
			case complete && last:
				invented = append(invented, key.address)
				h.dropDevice(ctx, iface, key.address)
				settled = true
			}
		case inventoryChanged:
			if settled = present && ctx.Err() == nil; !settled {
				break
			}
			if !applied {
				applied = true
				h.applyListing(ctx, iface, listing)
			}
			h.unit.Devices.InvalidateFirmwareCache(iface, key.address)
			root := deviceAddressOf(key.address)
			h.adoptListed(iface, listing.byDevice[root], described[root])
			h.reloadDeviceParamsets(ctx, b, iface, "callback.inventory", key.address)
		}
		if !settled {
			h.lookAgain(iface, key, r, last)
		}
	}
	if len(invented) > 0 {
		h.logger.Warn("callback.inventory.announced_not_listed",
			slog.String("interface", string(iface)),
			slog.Int("devices", len(invented)),
			slog.String("first", invented[0]))
	}
}

// lookAgain puts an unsettled report back for the next look, or gives it up
// after the last. A report opened anew during this look takes its place.
func (h *CallbackHandlers) lookAgain(iface hmtypes.WireInterfaceID, key inventoryKey, r *inventoryReport, last bool) {
	if last {
		h.logger.Warn("callback.inventory.unconfirmed",
			slog.String("interface", string(iface)),
			slog.String("report", key.kind.String()),
			slog.String("address", key.address),
			slog.String("impact", "no readable listing of the interface showed the change, nothing was done"))
		return
	}
	r.looks++
	r.due = time.Now().Add(h.inventoryDelays[r.looks])
	h.inventoryMu.Lock()
	defer h.inventoryMu.Unlock()
	if q := h.inventory[iface]; q.reports[key] == nil {
		q.put(key, r)
	}
}

// emptyListingPlausible reports whether an empty listing can be the truth:
// only when every device held on iface is one the reports put in question. An
// interface that lists nothing while it holds other devices is taken as not
// loaded yet, as [ccuGeneration.pruneUnlisted] does.
func (h *CallbackHandlers) emptyListingPlausible(iface hmtypes.WireInterfaceID, reports map[inventoryKey]*inventoryReport) bool {
	h.inventoryMu.Lock()
	defer h.inventoryMu.Unlock()
	open := h.inventory[iface].reports
	for _, addr := range h.unit.DeviceRegistry.Addresses(iface) {
		questioned := false
		for _, kind := range []inventoryKind{inventoryDeleted, inventoryAnnounced} {
			key := inventoryKey{kind: kind, address: addr}
			questioned = questioned || reports[key] != nil || open[key] != nil
		}
		if !questioned {
			return false
		}
	}
	return true
}

// adoptListed makes the cached descriptions of one device those of the
// listing. described are the addresses of the device cached so far; one the
// listing lacks goes.
func (h *CallbackHandlers) adoptListed(iface hmtypes.WireInterfaceID, listed []hmproto.DeviceDescription, described []string) {
	stale := make(map[string]struct{}, len(described))
	for _, addr := range described {
		stale[addr] = struct{}{}
	}
	for i := range listed {
		h.unit.DescRegistry.Put(iface, listed[i])
		delete(stale, listed[i].Address)
	}
	for addr := range stale {
		h.unit.DescRegistry.Delete(iface, addr)
		h.unit.ParamsetReg.DeleteChannel(iface, addr)
	}
}

// applyListing stores every description of the listing and registers the
// devices it adds.
func (h *CallbackHandlers) applyListing(ctx context.Context, iface hmtypes.WireInterfaceID, listing *listedDevices) {
	if err := h.unit.Devices.RefreshDeviceDescriptionsAndCreateMissingDevices(ctx, listing, iface); err != nil {
		h.logger.Warn("callback.inventory.refresh_failed",
			slog.String("interface", string(iface)),
			slog.String("err", err.Error()))
	}
}

// replaceListed carries out a replacement the listing shows. The
// replacement's descriptions come from the listing; its paramset
// descriptions are read here, per channel.
func (h *CallbackHandlers) replaceListed(
	ctx context.Context, b backends.Operations, iface hmtypes.WireInterfaceID, listing *listedDevices, oldAddress, newAddress string,
) {
	if err := h.unit.Devices.ReplaceDevice(ctx, listing, iface, oldAddress, newAddress); err != nil {
		h.logger.Warn("callback.replace_device.failed",
			slog.String("interface", string(iface)),
			slog.String("old", oldAddress),
			slog.String("new", newAddress),
			slog.String("err", err.Error()))
		return
	}
	h.reloadDeviceParamsets(ctx, b, iface, "callback.replace_device", newAddress)
}

// listedDevices serves a listing already read as a
// [coordinators.DeviceDescriptionFetcher].
type listedDevices struct {
	descs []hmproto.DeviceDescription
	// byDevice groups descs by the device's root address.
	byDevice map[string][]hmproto.DeviceDescription
}

func newListedDevices(descs []hmproto.DeviceDescription) *listedDevices {
	l := &listedDevices{descs: descs, byDevice: make(map[string][]hmproto.DeviceDescription)}
	for i := range descs {
		root := deviceAddressOf(descs[i].Address)
		l.byDevice[root] = append(l.byDevice[root], descs[i])
	}
	return l
}

// has reports whether the listing carries a device or channel address.
func (l *listedDevices) has(address string) bool {
	return slices.ContainsFunc(l.byDevice[deviceAddressOf(address)], func(d hmproto.DeviceDescription) bool {
		return d.Address == address
	})
}

// ListDevices implements [coordinators.DeviceDescriptionFetcher].
func (l *listedDevices) ListDevices(context.Context, hmtypes.WireInterfaceID) ([]hmproto.DeviceDescription, error) {
	return l.descs, nil
}

// newDevicesBatch is what the running ingest of an interface takes up next.
type newDevicesBatch struct {
	// descs keeps the order of arrival; index finds an address in it.
	descs []hmproto.DeviceDescription
	index map[string]int
	// doubted are the devices whose announcement a listing has to confirm.
	doubted map[string]struct{}
	// baseline marks a batch holding an announcement that arrived before
	// the interface's inventory was taken.
	baseline bool
}

// doubtAnnounced opens a report for every announced device and returns the
// descriptions that may be taken over with those devices. A device already
// known counts too, whatever its description says: an earlier announcement
// still being built may be what made it known. The reports wait until
// [CallbackHandlers.checkAnnounced]. A device beyond maxInventoryStrangers is
// left out; the CCU announces it again on the next registration.
func (h *CallbackHandlers) doubtAnnounced(
	iface hmtypes.WireInterfaceID, descriptions []hmproto.DeviceDescription,
) (accepted []hmproto.DeviceDescription, doubted []string) {
	strangers := make(map[string]bool)
	for i := range descriptions {
		if len(descriptions[i].Address) > maxReportedAddress {
			continue
		}
		root := deviceAddressOf(descriptions[i].Address)
		if _, seen := strangers[root]; !seen {
			strangers[root] = !h.holds(iface, root)
		}
	}

	refused := make(map[string]bool)
	h.inventoryMu.Lock()
	for root, stranger := range strangers {
		key := inventoryKey{kind: inventoryAnnounced, address: root}
		if h.openReport(iface, key, &inventoryReport{stranger: stranger}) {
			doubted = append(doubted, root)
		} else {
			refused[root] = true
		}
	}
	h.inventoryMu.Unlock()
	if len(refused) > 0 {
		h.logger.Warn("callback.new_devices.refused",
			slog.String("interface", string(iface)),
			slog.Int("devices", len(refused)),
			slog.String("reason", "too many unconfirmed devices"))
	}
	for i := range descriptions {
		addr := descriptions[i].Address
		if len(addr) <= maxReportedAddress && !refused[deviceAddressOf(addr)] {
			accepted = append(accepted, descriptions[i])
		}
	}
	return accepted, doubted
}

// checkAnnounced has the listing looked at for announced devices that have
// been taken over. A report settled while they were being taken over is
// opened again: that look saw the state before.
func (h *CallbackHandlers) checkAnnounced(iface hmtypes.WireInterfaceID, doubted []string) {
	if len(doubted) == 0 {
		return
	}
	h.inventoryMu.Lock()
	defer h.inventoryMu.Unlock()
	due := time.Now().Add(h.inventoryDelays[0])
	for _, root := range doubted {
		q, key := h.inventory[iface], inventoryKey{kind: inventoryAnnounced, address: root}
		switch r := q.reports[key]; {
		case r == nil:
			q.put(key, &inventoryReport{due: due, stranger: true})
		case r.due.IsZero():
			r.due = due
		}
	}
	h.startInventory(iface)
}

// buildAnnounced hands announced descriptions to the ingest of iface. One
// goroutine per interface runs it; what arrives meanwhile is collected and
// taken up next.
func (h *CallbackHandlers) buildAnnounced(iface hmtypes.WireInterfaceID, descriptions []hmproto.DeviceDescription, doubted []string, baseline bool) {
	h.inventoryMu.Lock()
	batch, running := h.building[iface]
	if batch == nil {
		batch = &newDevicesBatch{index: make(map[string]int), doubted: make(map[string]struct{})}
		h.building[iface] = batch
	}
	dropped := 0
	for i := range descriptions {
		at, waiting := batch.index[descriptions[i].Address]
		switch {
		case waiting:
			batch.descs[at] = descriptions[i]
		case len(batch.descs) >= maxAnnouncedDescriptions:
			dropped++
		default:
			batch.index[descriptions[i].Address] = len(batch.descs)
			batch.descs = append(batch.descs, descriptions[i])
		}
	}
	for _, root := range doubted {
		batch.doubted[root] = struct{}{}
	}
	batch.baseline = batch.baseline || baseline
	h.inventoryMu.Unlock()
	if dropped > 0 {
		h.logger.Warn("callback.new_devices.refused",
			slog.String("interface", string(iface)),
			slog.Int("descriptions", dropped),
			slog.String("reason", "too many announcements waiting"))
	}
	if !running {
		h.goBackground(func() { h.serveAnnounced(iface) })
	}
}

// serveAnnounced builds the collected announcements of iface until none is
// left. An entry in h.building, empty while a batch is being built, marks it
// as running.
func (h *CallbackHandlers) serveAnnounced(iface hmtypes.WireInterfaceID) {
	for {
		h.inventoryMu.Lock()
		batch := h.building[iface]
		if batch == nil {
			delete(h.building, iface)
			h.inventoryMu.Unlock()
			return
		}
		h.building[iface] = nil
		h.inventoryMu.Unlock()

		runSafely(h.logger, "callback.new_devices", func() { h.ingestAnnounced(iface, batch.descs, batch.baseline) })
		h.checkAnnounced(iface, slices.Collect(maps.Keys(batch.doubted)))
		if h.ctx.Err() != nil {
			return
		}
	}
}

// ingestAnnounced materialises one batch and does the registry bookkeeping.
func (h *CallbackHandlers) ingestAnnounced(iface hmtypes.WireInterfaceID, descriptions []hmproto.DeviceDescription, baseline bool) {
	ctx, cancel := context.WithTimeout(h.ctx, newDevicesIngestTimeout)
	defer cancel()
	if err := h.unit.IngestDevices(ctx, string(iface), descriptions); err != nil {
		h.logger.Warn("callback.new_devices.ingest_failed",
			slog.String("interface", string(iface)),
			slog.String("err", err.Error()))
	} else if baseline {
		h.unit.Devices.MarkInventoryBaselined(iface)
	}
	// Registry + description-cache bookkeeping and the (at-least-once)
	// DeviceCreatedEvent — after materialisation, see NewDevices.
	h.unit.Devices.HandleNewDevices(ctx, iface, descriptions)
}
