// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package coordinators

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/central/registry"
	"github.com/SukramJ/openccu-loom/internal/observability"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// DeviceLister is the south-bound contract the coordinator calls during the
// initial pull / re-init pipeline. The CCU's XML-RPC `listDevices` returns
// both the top-level device entries and their child channels; the lister
// wraps that round-trip per interface.
type DeviceLister interface {
	ListDevices(ctx context.Context, iface hmtypes.WireInterfaceID) ([]hmproto.DeviceDescription, error)
}

// DeviceModel is the domain-model half of a device's lifecycle. The
// coordinator owns the registry mirrors (descriptions, paramsets, device
// entries); the model owns the device objects every north-bound surface
// reads. The two have to be evicted together — a device dropped from the
// registries but left in the model keeps answering REST / WebSocket reads
// and keeps its data points alive — and an announcement must only be made
// for a device the model can actually resolve.
type DeviceModel interface {
	// HasDevice reports whether address is materialised in the domain model.
	HasDevice(address string) bool
	// RemoveDevice tears the device down (channels, data-point
	// subscriptions), drops it from the model and reports whether it
	// existed. Implementations publish their own removal event.
	RemoveDevice(address string) bool
}

// DeviceCoordinator reconciles device-level events against the
// [registry.DeviceRegistry] and [registry.DeviceDescriptionRegistry].
type DeviceCoordinator struct {
	centralName string
	bus         *events.Bus
	devices     *registry.DeviceRegistry
	descs       *registry.DeviceDescriptionRegistry
	paramsets   *registry.ParamsetRegistry
	// model is the domain model this coordinator keeps in step with the
	// registries. Nil only in tests that exercise the registry side alone.
	model    DeviceModel
	logger   *slog.Logger
	recorder observability.Recorder

	// mu guards delayedDescs, parked, unreleased and baselined, below.
	//
	// delayedDescs stores device descriptions that have been announced
	// (newDevices callback) but not yet accepted, keyed by interface →
	// device address → descriptions. It is the payload half and is
	// rebuilt from the live pull on every boot.
	//
	// parked is the decision half: interface → device address, for every
	// device held back from the model. It survives a restart through
	// [PendingDeviceSink], which is what makes the deferred-creation
	// toggle a gate rather than a notice — before it, an unaccepted
	// device was materialised by the next boot's pull and its inbox entry
	// vanished with the process.
	//
	// The two are separate because they answer different questions and
	// have different lifetimes: "should this be held back" outlives the
	// process, "what does it look like" comes fresh from the CCU.
	mu           sync.Mutex
	delayedDescs map[string]map[string][]hmproto.DeviceDescription
	parked       map[string]map[string]struct{}
	// unreleased holds devices that ARE materialised — the wizard needs
	// them to be, or there would be no ise_id and no channels to
	// configure — but are withheld from the ecosystems until the
	// operator finishes. Absence means released, so every device on an
	// existing installation is released and nothing disappears from
	// Home Assistant or a Matter controller on upgrade.
	unreleased map[string]map[string]struct{}
	// baselined holds the interfaces whose inventory this process has
	// taken stock of: a pull of it succeeded, or an announcement built it
	// because no stock had been taken yet. A hold starts only on a
	// baselined interface. Before that the daemon cannot tell its own
	// fleet from a pairing — after a failed boot pull the fleet first
	// arrives as the system's re-announcement — and parking would present
	// the whole interface as waiting to be accepted. In memory only: every
	// process takes stock again, through its own bring-up.
	baselined map[string]struct{}

	// holdNew is the `delay_new_device_creation` setting. Atomic because a
	// config reload flips it while announcements are being admitted.
	holdNew atomic.Bool

	// pending persists the parked set. Nil leaves the queue in-memory
	// only, the shape of every test that does not care about durability.
	pending PendingDeviceSink

	// nameOverrideChecker is optional; when wired, RenameNewDeviceFromOverride
	// uses it to look up operator-configured device name overrides.
	nameOverrideChecker DeviceNameOverrideChecker

	// wg tracks background goroutines spawned by
	// [ScheduleParamsetConsistencyCheck] so [Stop] can wait for them to drain
	// during central shutdown instead of leaking a goroutine past the
	// coordinator's lifetime.
	wg sync.WaitGroup
}

// NewDeviceCoordinator wires the coordinator. model is the domain model the
// registries mirror; pass nil only when the caller has no model at all.
func NewDeviceCoordinator(
	centralName string,
	bus *events.Bus,
	devices *registry.DeviceRegistry,
	descs *registry.DeviceDescriptionRegistry,
	paramsets *registry.ParamsetRegistry,
	model DeviceModel,
	logger *slog.Logger,
) *DeviceCoordinator {
	if logger == nil {
		logger = slog.Default()
	}
	return &DeviceCoordinator{
		centralName:  centralName,
		bus:          bus,
		devices:      devices,
		descs:        descs,
		paramsets:    paramsets,
		model:        model,
		logger:       logger,
		recorder:     observability.NoopRecorder{},
		delayedDescs: make(map[string]map[string][]hmproto.DeviceDescription),
		parked:       make(map[string]map[string]struct{}),
		unreleased:   make(map[string]map[string]struct{}),
		baselined:    make(map[string]struct{}),
	}
}

// PendingDeviceSink persists the deferred-creation decision — which
// devices are held back from the model — so it outlives the process.
//
// It deliberately carries no descriptions: the CCU delivers a full set on
// every boot pull, so a stored copy would be a duplicate that can go
// stale, and would resurrect a device unpaired while the daemon was down.
// The sink answers "hold this address back"; the payload comes from the
// live pull.
//
// Implemented by adapter.pendingSink over the SQLite pending-device store,
// wired by the composition root. Every method is best-effort from the coordinator's
// point of view: a failing store must not stop a device from being
// parked in memory, because dropping the decision would materialise a
// device the operator has not accepted.
// loom:reachable:reason="port satisfied by adapter.pendingSink and passed to SetPendingDeviceSink from WirePendingDevices; an interface the analyzer resolves only through its concrete implementor, which lives in another package"
type PendingDeviceSink interface {
	// Load returns the held devices of this central, keyed by canonical
	// wire interface id, each with the onboarding phase it stands at.
	Load(ctx context.Context) (map[string][]HeldDevice, error)
	// Add records one address as held back.
	Add(ctx context.Context, interfaceID, address, model string) error
	// Remove drops one address — accepted, or gone from the CCU.
	Remove(ctx context.Context, interfaceID, address string) error
	// Clear drops every held-back address of this central.
	Clear(ctx context.Context) error
	// Advance moves one address to a later onboarding phase.
	Advance(ctx context.Context, interfaceID, address, phase string) error
}

// HeldDevice is one device the onboarding wizard still holds, and where
// it stands.
//
// loom:reachable:reason="element type of PendingDeviceSink.Load, which SetPendingDeviceSink consumes on every bring-up; a method-less data struct the analyzer's type heuristic cannot see used"
type HeldDevice struct {
	Address string
	// Phase is [PhasePending] or [PhaseUnreleased].
	Phase string
}

// Onboarding phases, mirroring the persisted vocabulary.
const (
	// PhasePending holds the device out of the model entirely.
	PhasePending = "pending"
	// PhaseUnreleased holds it out of the ecosystems only: it is
	// materialised and configurable, which the wizard needs, but MQTT,
	// Matter and the outbound webhook do not see it yet.
	PhaseUnreleased = "unreleased"
)

// SetPendingDeviceSink wires the durable half of the deferred-creation
// queue and seeds the in-memory parked set from it. Called by the
// composition root before the south-bound bring-up, so the boot pull can
// ask [DeviceCoordinator.IsParked] and hold back what an earlier run
// parked.
//
// A load failure is logged and degrades to an empty parked set: nothing
// is held back rather than everything, because the opposite failure mode
// — a database hiccup presenting the whole installation as pending — is
// the one an operator cannot tell from a real defect.
func (c *DeviceCoordinator) SetPendingDeviceSink(ctx context.Context, sink PendingDeviceSink) {
	c.mu.Lock()
	c.pending = sink
	c.mu.Unlock()
	if sink == nil {
		return
	}
	byIface, err := sink.Load(ctx)
	if err != nil {
		c.logger.Warn("device_coordinator.pending.load_failed",
			slog.String("central", c.centralName),
			slog.String("err", err.Error()),
			slog.String("detail", "nothing is held back this run; an unaccepted device will be materialised"))
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var parked, unreleased int
	for ifaceID, held := range byIface {
		for _, h := range held {
			// A device the wizard already advanced past 'pending' must
			// NOT be re-parked: it has been accepted, it is expected in
			// the model, and holding it out again would strand a
			// half-configured device on the inbox surface.
			target := c.parked
			if h.Phase == PhaseUnreleased {
				target = c.unreleased
				unreleased++
			} else {
				parked++
			}
			set, ok := target[ifaceID]
			if !ok {
				set = make(map[string]struct{})
				target[ifaceID] = set
			}
			set[h.Address] = struct{}{}
		}
	}
	c.logger.Info("device_coordinator.pending.restored",
		slog.String("central", c.centralName),
		slog.Int("awaiting_accept", parked),
		slog.Int("awaiting_release", unreleased))
}

// IsParked reports whether address is held back from the model.
//
// The boot pull consults this and only this: it honours the parked set,
// it never adds to it. A device enters the set through the newDevices
// callback alone, which is what a pairing actually is — deciding "unknown
// to me, therefore new" from a pull result would park an entire
// installation the first time a daemon starts with an empty cache.
func (c *DeviceCoordinator) IsParked(iface hmtypes.WireInterfaceID, address string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	set, ok := c.parked[string(iface)]
	if !ok {
		return false
	}
	_, parked := set[address]
	return parked
}

// InventoryBaselined reports whether this process has taken stock of the
// interface's inventory, the precondition for holding a device announced
// on it. See the baselined field.
func (c *DeviceCoordinator) InventoryBaselined(iface hmtypes.WireInterfaceID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.baselined[string(iface)]
	return ok
}

// MarkInventoryBaselined records that the interface's inventory has been
// taken stock of: from now on an unknown device announced on it is held
// while deferred creation is on.
func (c *DeviceCoordinator) MarkInventoryBaselined(iface hmtypes.WireInterfaceID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.baselined == nil {
		c.baselined = make(map[string]struct{})
	}
	c.baselined[string(iface)] = struct{}{}
}

// ForgetInventoryBaselines drops every interface's baseline. A re-init
// that clears the model calls it: the stock it recorded was taken of the
// model just cleared, and the CCU re-announces the whole fleet to a daemon
// that answers its listDevices with nothing — announcements the next
// ingest must build, not hold as pairings.
func (c *DeviceCoordinator) ForgetInventoryBaselines() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.baselined)
}

// SetHoldNewDevices switches the hold on new devices; [AdmitDevices] reads it
// on every call.
func (c *DeviceCoordinator) SetHoldNewDevices(hold bool) { c.holdNew.Store(hold) }

// HoldNewDevices reports whether new devices wait for an operator.
func (c *DeviceCoordinator) HoldNewDevices() bool { return c.holdNew.Load() }

// AdmitDevices decides which of the devices the CCU reports on a running
// interface are built, and queues the others for the operator. Every path
// that learns of devices outside the boot pull asks it, so none is a way
// around the hold.
//
// With the hold on, a device already waiting stays in the queue. An unknown
// one joins it once the interface's inventory has been taken; before that the
// list may be the fleet itself (see the baselined field). A device the model
// or the registry holds is never queued.
func (c *DeviceCoordinator) AdmitDevices(ctx context.Context, iface hmtypes.WireInterfaceID, descs []hmproto.DeviceDescription) (build, held []hmproto.DeviceDescription) {
	if !c.HoldNewDevices() {
		return descs, nil
	}
	build, held = c.SplitParked(iface, descs)
	if c.InventoryBaselined(iface) {
		candidates := build
		build = make([]hmproto.DeviceDescription, 0, len(candidates))
		for i := range candidates {
			root := candidates[i].Parent
			if root == "" {
				root = candidates[i].Address
			}
			if c.holdsDevice(iface, root) {
				build = append(build, candidates[i])
			} else {
				held = append(held, candidates[i])
			}
		}
	}
	if len(held) > 0 {
		c.StoreDelayedDeviceDescriptions(ctx, iface, held)
	}
	return build, held
}

// holdsDevice reports whether the registry or the model holds address.
func (c *DeviceCoordinator) holdsDevice(iface hmtypes.WireInterfaceID, address string) bool {
	return (c.devices != nil && c.devices.Has(iface, address)) || (c.model != nil && c.model.HasDevice(address))
}

// SplitParked separates the descriptions whose device root is parked from
// the rest. Channels follow their root, so a held device is never half
// built.
func (c *DeviceCoordinator) SplitParked(iface hmtypes.WireInterfaceID, descs []hmproto.DeviceDescription) (keep, held []hmproto.DeviceDescription) {
	c.mu.Lock()
	defer c.mu.Unlock()
	set := c.parked[string(iface)]
	keep = make([]hmproto.DeviceDescription, 0, len(descs))
	for i := range descs {
		root := descs[i].Parent
		if root == "" {
			root = descs[i].Address
		}
		if _, ok := set[root]; ok {
			held = append(held, descs[i])
			continue
		}
		keep = append(keep, descs[i])
	}
	return keep, held
}

// ParkedAddresses returns the held-back addresses of one interface.
func (c *DeviceCoordinator) ParkedAddresses(iface hmtypes.WireInterfaceID) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	set := c.parked[string(iface)]
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// ReleaseAllParked empties the queue, in memory and in the store, and
// reports how many devices it freed.
//
// This is the `delay_new_device_creation` off-switch. The toggle means
// "ask me about new devices", so turning it off means "stop asking" —
// leaving the queue behind would strand devices in a state whose only
// explanation is a setting that is no longer on, and that an operator
// could clear only through the database.
func (c *DeviceCoordinator) ReleaseAllParked(ctx context.Context) int {
	c.mu.Lock()
	freed := 0
	for _, set := range c.parked {
		freed += len(set)
	}
	for _, set := range c.unreleased {
		freed += len(set)
	}
	c.parked = make(map[string]map[string]struct{})
	c.unreleased = make(map[string]map[string]struct{})
	c.delayedDescs = make(map[string]map[string][]hmproto.DeviceDescription)
	sink := c.pending
	c.mu.Unlock()
	if sink != nil {
		if err := sink.Clear(ctx); err != nil {
			c.logger.Warn("device_coordinator.pending.clear_failed",
				slog.String("central", c.centralName),
				slog.String("err", err.Error()))
		}
	}
	return freed
}

// SweepParkedNotIn drops every held-back address of iface that is absent
// from present — the devices the CCU no longer reports.
//
// A parked row carries no descriptions, so a device unpaired while the
// daemon was down leaves an entry the pull can never fill: it would sit
// on the inbox surface forever, naming a device that does not exist, and
// an operator accepting it would get nothing. The pull is the only place
// that knows the current truth, so it is the place that collects them.
func (c *DeviceCoordinator) SweepParkedNotIn(ctx context.Context, iface hmtypes.WireInterfaceID, present map[string]struct{}) int {
	ifaceID := string(iface)
	c.mu.Lock()
	set := c.parked[ifaceID]
	var stale []string
	for a := range set {
		if _, ok := present[a]; !ok {
			stale = append(stale, a)
		}
	}
	for _, a := range stale {
		delete(set, a)
		if byAddress, ok := c.delayedDescs[ifaceID]; ok {
			delete(byAddress, a)
			if len(byAddress) == 0 {
				delete(c.delayedDescs, ifaceID)
			}
		}
	}
	if len(set) == 0 {
		delete(c.parked, ifaceID)
	}
	sink := c.pending
	c.mu.Unlock()
	if sink != nil {
		for _, a := range stale {
			if err := sink.Remove(ctx, ifaceID, a); err != nil {
				c.logger.Warn("device_coordinator.pending.remove_failed",
					slog.String("central", c.centralName),
					slog.String("address", a),
					slog.String("err", err.Error()))
			}
		}
	}
	return len(stale)
}

// DropPending forgets everything the deferred-creation queue holds for
// one address — the parked decision, the withheld descriptions, the
// awaiting-release hold and the persisted row — and reports whether any
// of it existed.
//
// [SweepParkedNotIn] does the same reconciliation for a whole interface,
// but it only runs inside the boot pull. A device the CCU deletes while
// the daemon is running never reaches that sweep, so without this the
// address stayed on the inbox surface until the next restart, naming a
// device that no longer exists.
func (c *DeviceCoordinator) DropPending(ctx context.Context, iface hmtypes.WireInterfaceID, address string) bool {
	ifaceID := string(iface)
	c.mu.Lock()
	dropped := false
	if set, ok := c.parked[ifaceID]; ok {
		if _, held := set[address]; held {
			dropped = true
			delete(set, address)
		}
		if len(set) == 0 {
			delete(c.parked, ifaceID)
		}
	}
	if set, ok := c.unreleased[ifaceID]; ok {
		if _, held := set[address]; held {
			dropped = true
			delete(set, address)
		}
		if len(set) == 0 {
			delete(c.unreleased, ifaceID)
		}
	}
	if byAddress, ok := c.delayedDescs[ifaceID]; ok {
		if _, held := byAddress[address]; held {
			dropped = true
			delete(byAddress, address)
		}
		if len(byAddress) == 0 {
			delete(c.delayedDescs, ifaceID)
		}
	}
	sink := c.pending
	c.mu.Unlock()
	if !dropped {
		return false
	}
	if sink != nil {
		if err := sink.Remove(ctx, ifaceID, address); err != nil {
			c.logger.Warn("device_coordinator.pending.remove_failed",
				slog.String("central", c.centralName),
				slog.String("address", address),
				slog.String("err", err.Error()))
		}
	}
	return true
}

// SetRecorder rewires the observability recorder. Returns the receiver
// for chaining.
func (c *DeviceCoordinator) SetRecorder(rec observability.Recorder) *DeviceCoordinator {
	if rec == nil {
		rec = observability.NoopRecorder{}
	}
	c.recorder = rec
	return c
}

// Stop waits for every in-flight background goroutine spawned by
// [ScheduleParamsetConsistencyCheck] to finish. Call it during central
// shutdown so a consistency-check run in progress never outlives the
// coordinator.
func (c *DeviceCoordinator) Stop() {
	c.wg.Wait()
}

// PullReport summarises one InitialPull or RefreshAfterPair run. The
// counts are independent — a device that gained a new channel registers
// as one Updated entry, not as Created + Removed.
type PullReport struct {
	Interface hmtypes.WireInterfaceID
	// Created counts top-level device entries that were not previously
	// known to the registry.
	Created int
	// Updated counts existing entries whose description changed (model, firmware
	// revision, child channel count).
	Updated int
	// Removed counts entries the snapshot omits — the CCU no longer
	// serves them.
	Removed int
}

// InitialPull walks the lister for iface, ingests every description as if it
// were a fresh DeviceCreatedEvent, and emits DeviceRemovedEvents for entries
// the snapshot omits.
//
// The pipeline is intentionally idempotent: re-running it after a successful
// pull is a no-op (Created/Updated/Removed all 0). That invariant is the unit
// of work the contract test pins.
func (c *DeviceCoordinator) InitialPull(ctx context.Context, lister DeviceLister, iface hmtypes.WireInterfaceID) (PullReport, error) {
	return observability.InstrumentValue(ctx, c.recorder, "device_coordinator.initial_pull", observability.ScopeCoordinator,
		func(ctx context.Context) (PullReport, error) {
			rep := PullReport{Interface: iface}
			if lister == nil {
				return rep, errors.New("device_coordinator: lister is nil")
			}
			snapshot, err := lister.ListDevices(ctx, iface)
			if err != nil {
				return rep, fmt.Errorf("device_coordinator: list devices: %w", err)
			}
			c.applyPull(iface, snapshot, &rep)
			return rep, nil
		})
}

// applyPull merges snapshot into the registry. Pre-existing entries
// missing from the snapshot are dropped + emitted as DeviceRemovedEvent
// so subscribers (MQTT discovery retraction, the value-cache eviction and
// the WebSocket device-lifecycle plane) can react. It is NOT an audit
// source: nothing in the audit domain subscribes to the bus, so a device
// unpaired at the CCU leaves no change-log row.
func (c *DeviceCoordinator) applyPull(iface hmtypes.WireInterfaceID, snapshot []hmproto.DeviceDescription, rep *PullReport) {
	seen := make(map[string]struct{}, len(snapshot))
	for i := range snapshot {
		desc := snapshot[i]
		seen[desc.Address] = struct{}{}
		prev, existed := c.descs.Get(iface, desc.Address)
		c.descs.Put(iface, desc)
		if !desc.IsDevice() {
			if existed && !sameDescription(prev, desc) {
				rep.Updated++
			}
			continue
		}
		entry := registry.DeviceEntry{
			Interface: iface,
			Address:   desc.Address,
			Model:     desc.Type,
		}
		c.devices.Put(entry)
		switch {
		case !existed:
			rep.Created++
			c.bus.Publish(hmevent.DeviceCreatedEvent{
				Base:        hmevent.NewBase(),
				CentralName: c.centralName,
				InterfaceID: string(iface),
				Address:     desc.Address,
				Model:       desc.Type,
				Source:      hmenum.SourceOfDeviceCreationNew,
			})
		case !sameDescription(prev, desc):
			rep.Updated++
		}
	}
	// Anything the registry has but the snapshot drops is gone on the
	// CCU side — propagate the deletion through the same path
	// HandleDeleteDevices uses.
	rep.Removed += c.dropAbsent(iface, seen)
}

// dropAbsent removes every description, paramset and device-registry row
// of iface whose address is missing from present, publishing one
// DeviceRemovedEvent per device-level entry it removes. Returns the
// number of devices removed (channels are dropped silently — they are
// part of their device's footprint, not entities of their own).
func (c *DeviceCoordinator) dropAbsent(iface hmtypes.WireInterfaceID, present map[string]struct{}) int {
	removed := 0
	allPrev := c.descs.All(iface)
	for i := range allPrev {
		addr := allPrev[i].Address
		if _, ok := present[addr]; ok {
			continue
		}
		c.paramsets.DeleteChannel(iface, addr)
		c.descs.Delete(iface, addr)
		if c.devices.Remove(iface, addr) {
			removed++
			c.bus.Publish(hmevent.DeviceRemovedEvent{
				Base:        hmevent.NewBase(),
				CentralName: c.centralName,
				InterfaceID: string(iface),
				Address:     addr,
			})
		}
	}
	return removed
}

// ReconcileAgainstSnapshot drops every cached description and registry
// row of iface that the live snapshot omits, and reports how many
// devices it removed.
//
// The boot pull is otherwise add-only, while the persisted description
// cache is restored in full before it runs. A device unpaired while the
// daemon was down therefore came back as a ghost: its rows were
// re-registered from the cache, and a re-pair at the same serial then
// read as an already-known device, so no DeviceCreatedEvent was
// published and no north-bound plane learned of it until the next
// restart. Reconciling the cache against what the CCU actually reports
// is the only place that knows the difference.
//
// present must list every address the pull returned, channels included,
// and must be taken before any parked device is withheld — a held-back
// device is still a device the CCU reports.
//
// An empty snapshot is ignored rather than treated as "everything is
// gone": a CCU that answers a pull with no devices at all is far more
// likely mid-boot than freshly wiped, and acting on it would discard the
// whole cache.
func (c *DeviceCoordinator) ReconcileAgainstSnapshot(
	iface hmtypes.WireInterfaceID, present map[string]struct{},
) int {
	if len(present) == 0 {
		return 0
	}
	return c.dropAbsent(iface, present)
}

// RefreshAfterPair re-pulls the snapshot after a fresh pair so the
// newly-added device's description and child channels land in the
// registry. The function is a thin wrapper over InitialPull: a full
// re-pull is cheaper than a targeted single-device pull on the CCU
// side and reuses the idempotent guarantee InitialPull already
// documents, so re-running it over devices that were already known
// is a safe no-op.
func (c *DeviceCoordinator) RefreshAfterPair(ctx context.Context, lister DeviceLister, iface hmtypes.WireInterfaceID) (PullReport, error) {
	return observability.InstrumentValue(ctx, c.recorder, "device_coordinator.refresh_after_pair", observability.ScopeCoordinator,
		func(ctx context.Context) (PullReport, error) {
			return c.InitialPull(ctx, lister, iface)
		})
}

// RefreshAfterUnpair drops the device + every channel under it and
// emits the matching removal event. Idempotent: dropping a missing
// address is a no-op (returns false).
func (c *DeviceCoordinator) RefreshAfterUnpair(ctx context.Context, iface hmtypes.WireInterfaceID, address string) bool {
	removed := false
	_ = observability.Instrument(ctx, c.recorder, "device_coordinator.refresh_after_unpair", observability.ScopeCoordinator,
		func(ctx context.Context) error {
			c.paramsets.DeleteChannel(iface, address)
			c.descs.Delete(iface, address)
			if c.devices.Remove(iface, address) {
				removed = true
				c.bus.Publish(hmevent.DeviceRemovedEvent{
					Base:        hmevent.NewBase(),
					CentralName: c.centralName,
					InterfaceID: string(iface),
					Address:     address,
				})
			}
			return nil
		})
	return removed
}

// sameDescription answers the "did this description change?" question
// the diff path needs. It is intentionally narrow — only the fields
// that drive downstream behaviour (model, firmware, parent, channel
// list) are compared. Addresses are equal by precondition.
func sameDescription(a, b hmproto.DeviceDescription) bool {
	if a.Type != b.Type {
		return false
	}
	if a.Firmware != b.Firmware {
		return false
	}
	if a.Parent != b.Parent {
		return false
	}
	if len(a.Children) != len(b.Children) {
		return false
	}
	for i := range a.Children {
		if a.Children[i] != b.Children[i] {
			return false
		}
	}
	return true
}

// HandleNewDevices ingests freshly-announced devices. It stores their
// normalised descriptions, registers every top-level device and emits a
// [hmevent.DeviceCreatedEvent] for those the device registry did not
// already hold. After all descriptions are processed it emits a
// [hmevent.DataFetchCompletedEvent], on which the cache coordinator marks
// its dirty bit.
//
// The announcement is not a creation. The daemon answers listDevices
// with an empty array, so the CCU re-announces its complete inventory
// after every reconnect and this method is called with the whole fleet
// each time. Announcing all of it as created would turn one reconnect into
// one event per device for every subscriber, the `device.*.lifecycle`
// subscribers of the WebSocket among them. Only an address the registry
// does not know yet is news; the rest is the CCU repeating itself.
//
// The source distinguishes the two kinds of news, decided BEFORE the
// registry is written (afterwards every address looks known):
//
//   - an address the device registry does not hold is a genuine
//     pairing — [hmenum.SourceOfDeviceCreationNew];
//   - a known device whose channel addresses the description cache has
//     never seen is a factory-reset re-pair, where the device kept its
//     identity but rebuilt its channels —
//     [hmenum.SourceOfDeviceCreationRefresh].
func (c *DeviceCoordinator) HandleNewDevices(_ context.Context, iface hmtypes.WireInterfaceID, descriptions []hmproto.DeviceDescription) {
	// Both lookups read registry state the ingest below mutates, so they
	// have to complete first: IdentifyMissingDeviceDescriptions against
	// the description cache, c.devices.Has against the device registry.
	missing := c.IdentifyMissingDeviceDescriptions(iface, descriptions)
	rePairedRoots := make(map[string]struct{}, len(missing))
	for i := range missing {
		// Only a missing CHANNEL marks a re-pair. A missing root address
		// is a device the registry cannot know either, and that case is
		// already the NEW branch below.
		root := missing[i].Parent
		if root == "" {
			addr, _, isChannel := strings.Cut(missing[i].Address, ":")
			if !isChannel {
				continue
			}
			root = addr
		}
		rePairedRoots[root] = struct{}{}
	}
	known := make(map[string]struct{}, len(descriptions))
	for i := range descriptions {
		if descriptions[i].IsDevice() && c.devices.Has(iface, descriptions[i].Address) {
			known[descriptions[i].Address] = struct{}{}
		}
	}
	c.ingestDescriptions(iface, descriptions, func(address string) (hmenum.SourceOfDeviceCreation, bool) {
		if _, isKnown := known[address]; !isKnown {
			return hmenum.SourceOfDeviceCreationNew, true
		}
		if _, rePaired := rePairedRoots[address]; rePaired {
			return hmenum.SourceOfDeviceCreationRefresh, true
		}
		return "", false
	})
}

// ingestDescriptions stores the descriptions, registers every top-level
// device and publishes one [hmevent.DeviceCreatedEvent] per device the
// caller elects to announce. It carries the shared body of
// [DeviceCoordinator.HandleNewDevices] and
// [DeviceCoordinator.HandleAcceptedDevices].
//
// sourceOf decides both halves per top-level address: the creation
// source, and whether the address is news at all. Returning false
// suppresses the event only — the description and registry writes still
// happen, because a re-announcement can carry an updated description for
// a device the registry already holds.
func (c *DeviceCoordinator) ingestDescriptions(
	iface hmtypes.WireInterfaceID,
	descriptions []hmproto.DeviceDescription,
	sourceOf func(address string) (hmenum.SourceOfDeviceCreation, bool),
) {
	deviceCount := 0
	for i := range descriptions {
		desc := descriptions[i]
		c.descs.Put(iface, desc)
		if desc.IsDevice() {
			entry := registry.DeviceEntry{
				Interface: iface,
				Address:   desc.Address,
				Model:     desc.Type,
			}
			c.devices.Put(entry)
			deviceCount++
			source, announce := sourceOf(desc.Address)
			if !announce {
				continue
			}
			c.bus.Publish(hmevent.DeviceCreatedEvent{
				Base:        hmevent.NewBase(),
				CentralName: c.centralName,
				InterfaceID: string(iface),
				Address:     desc.Address,
				Model:       desc.Type,
				Source:      source,
			})
		}
	}
	if len(descriptions) > 0 {
		c.bus.Publish(hmevent.DataFetchCompletedEvent{
			Base:        hmevent.NewBase(),
			CentralName: c.centralName,
			InterfaceID: string(iface),
			Operation:   "new_devices",
			Count:       deviceCount,
			Success:     true,
		})
	}
}

// IdentifyMissingDeviceDescriptions returns the subset of descs whose ADDRESS
// is not present in the local description cache for iface. This is useful for
// detecting factory-reset re-pair scenarios: a device with a known parent
// address may arrive with entirely new channel addresses that were never
// stored in the cache.
//
// Like CheckForNewDeviceAddresses, this method checks the description
// cache directly, so both device-level and channel-level addresses are
// covered.
func (c *DeviceCoordinator) IdentifyMissingDeviceDescriptions(iface hmtypes.WireInterfaceID, descs []hmproto.DeviceDescription) []hmproto.DeviceDescription {
	all := c.descs.All(iface)
	known := make(map[string]struct{}, len(all))
	for i := range all {
		known[all[i].Address] = struct{}{}
	}
	out := make([]hmproto.DeviceDescription, 0)
	for i := range descs {
		if _, ok := known[descs[i].Address]; !ok {
			out = append(out, descs[i])
		}
	}
	return out
}

// CheckForNewDeviceAddresses compares a fresh wire-side `listDevices`
// snapshot against the in-memory description cache and returns addresses that the CCU
// reports but the cache has not yet seen.
//
// The returned slice contains both top-level device addresses and child
// channel addresses. Order matches the wire snapshot.
func (c *DeviceCoordinator) CheckForNewDeviceAddresses(iface hmtypes.WireInterfaceID, snapshot []hmproto.DeviceDescription) []string {
	allKnown := c.descs.All(iface)
	known := make(map[string]struct{}, len(allKnown))
	for i := range allKnown {
		known[allKnown[i].Address] = struct{}{}
	}
	out := make([]string, 0)
	for i := range snapshot {
		if _, ok := known[snapshot[i].Address]; ok {
			continue
		}
		out = append(out, snapshot[i].Address)
	}
	return out
}

// VirtualRemoteEntry carries the address and child-channel list for one
// virtual-remote device, as [DeviceCoordinator.GetVirtualRemotes] returns
// them.
type VirtualRemoteEntry struct {
	// Address is the top-level device address (no channel suffix).
	Address string
	// DeviceType is the CCU device type (e.g. "HM-RCV-50").
	DeviceType string
	// ChannelAddresses contains the child channel addresses reported by
	// the CCU (e.g. ["VRT0001:1", "VRT0001:2"]).
	ChannelAddresses []string
}

// GetVirtualRemoteAddresses returns the top-level device addresses of
// all virtual-remote devices registered for iface. Returns nil when
// there are none. [GetVirtualRemotes] returns the type and channels with
// them; the daemon calls neither.
//
// Which device types count as virtual remotes is decided by
// [hmenum.IsVirtualRemoteModel] — one exact model per bus family (BidCos-RF,
// BidCos-Wired, HmIP-RF), so the result covers Wired-Bus and IP-RF
// interfaces alike.
func (c *DeviceCoordinator) GetVirtualRemoteAddresses(iface hmtypes.WireInterfaceID) []string {
	all := c.descs.All(iface)
	var out []string
	for i := range all {
		d := all[i]
		if !strings.Contains(d.Address, ":") && hmenum.IsVirtualRemoteModel(d.Type) {
			out = append(out, d.Address)
		}
	}
	return out
}

// GetVirtualRemotes returns enriched [VirtualRemoteEntry] values for every
// virtual-remote device registered for iface. Returns nil when there are
// none.
func (c *DeviceCoordinator) GetVirtualRemotes(iface hmtypes.WireInterfaceID) []VirtualRemoteEntry {
	all := c.descs.All(iface)
	var out []VirtualRemoteEntry
	for i := range all {
		d := all[i]
		if strings.Contains(d.Address, ":") || !hmenum.IsVirtualRemoteModel(d.Type) {
			continue
		}
		entry := VirtualRemoteEntry{
			Address:          d.Address,
			DeviceType:       d.Type,
			ChannelAddresses: append([]string(nil), d.Children...),
		}
		out = append(out, entry)
	}
	return out
}

// IdentifyChannel performs a simple substring-match lookup over all channel
// addresses for iface and returns the first address that contains text.
// Returns ("", false) when text is empty or no match is found.
func (c *DeviceCoordinator) IdentifyChannel(iface hmtypes.WireInterfaceID, text string) (string, bool) {
	if text == "" {
		return "", false
	}
	all := c.descs.All(iface)
	for i := range all {
		if strings.Contains(all[i].Address, text) {
			return all[i].Address, true
		}
	}
	return "", false
}

// DeleteDevice removes a single device and all its child channel addresses.
// The device is located by its top-level address; child channel addresses are
// derived from the description registry and combined into one
// HandleDeleteDevices call.
func (c *DeviceCoordinator) DeleteDevice(ctx context.Context, iface hmtypes.WireInterfaceID, deviceAddress string) {
	// Collect device address + all child channel addresses.
	allDescs := c.descs.All(iface)
	addresses := make([]string, 0, len(allDescs)+1)
	addresses = append(addresses, deviceAddress)
	for i := range allDescs {
		d := allDescs[i]
		if d.Parent == deviceAddress && strings.Contains(d.Address, ":") {
			addresses = append(addresses, d.Address)
		}
	}
	c.HandleDeleteDevices(ctx, iface, addresses)
}

// HandleDeleteDevices removes records for the given addresses.
func (c *DeviceCoordinator) HandleDeleteDevices(_ context.Context, iface hmtypes.WireInterfaceID, addresses []string) {
	for _, addr := range addresses {
		c.paramsets.DeleteChannel(iface, addr)
		c.descs.Delete(iface, addr)
		if c.devices.Remove(iface, addr) {
			c.bus.Publish(hmevent.DeviceRemovedEvent{
				Base:        hmevent.NewBase(),
				CentralName: c.centralName,
				InterfaceID: string(iface),
				Address:     addr,
			})
		}
	}
}

// CheckAndCreateDevicesFromCache registers devices from the persisted
// description cache. This is the cache-based restart path: after a reboot the
// descriptions are already in the DeviceDescriptionRegistry (loaded from
// store), so the device entries are recovered without issuing a new
// ListDevices pull to the CCU.
//
// It records registry entries only — the domain model is materialised by the
// ingest pipeline, which runs before this method. An address the pipeline did
// not materialise (a device unpaired while the daemon was down still has its
// cached descriptions) therefore gets its registry entry back but is NOT
// announced: a DeviceCreatedEvent is published only for addresses the model
// resolves.
//
// Concurrency: c.mu serialises this method against itself and the other
// c.mu holders on this coordinator. [HandleNewDevices] — the live
// `newDevices` entry point that also turns a known-but-not-yet-materialised
// address into a device-registry entry — takes no c.mu at all: the adapter's
// ingest pipeline serialises its own runs (including the call into this
// method) behind ingestMu, but the callback path invokes HandleNewDevices
// after releasing that lock, so the two entry points can overlap. c.mu also
// does NOT cover every device-mutation method on this coordinator:
// applyPull/[InitialPull]/[RefreshAfterPair],
// [HandleDeleteDevices], [RefreshDeviceDescriptionsAndCreateMissingDevices],
// [ReplaceDevice], [ReaddDevice] and [RefreshFirmwareData] all read/write the
// same [registry.DeviceRegistry] / [registry.DeviceDescriptionRegistry]
// without taking c.mu (see their own doc comments); the callback handlers
// run some of them on goroutines of their own, so they can overlap with this
// method. The registries
// themselves are internally thread-safe for individual Get/Put/Remove/Has
// calls, so no call ever corrupts state; the residual risk of a race between
// this method and one of the uncovered paths is a benign duplicate
// [hmevent.DeviceCreatedEvent] for the same address — subscribers must treat
// the event as at-least-once, not exactly-once.
//
// New-device events are collected while c.mu is held and published only
// after it is released, so a subscriber that calls back into the coordinator
// (e.g. [RenameNewDeviceFromOverride]) cannot deadlock against this method —
// [events.Bus.Publish] dispatches every handler synchronously on the calling
// goroutine.
func (c *DeviceCoordinator) CheckAndCreateDevicesFromCache(ctx context.Context) error {
	type newDeviceEntry struct {
		iface hmtypes.WireInterfaceID
		addr  string
		model string
	}
	var newlyCreated []newDeviceEntry

	c.mu.Lock()
	// Walk all interfaces tracked in the description registry.
	for _, iface := range c.descs.GetInterfaceIDs() {
		for _, addr := range c.descs.GetAddresses(iface) {
			// Already in the device registry? Skip.
			if c.devices.Has(iface, addr) {
				continue
			}
			desc, ok := c.descs.Get(iface, addr)
			if !ok {
				continue
			}
			// Only top-level devices. The test is the descriptor's PARENT
			// field, the same rule ingestDescriptions and applyPull apply, so
			// the cache-restart path cannot classify an address differently
			// from the live pull path. A colon in the address is the CCU's
			// convention for a channel, not the contract.
			if !desc.IsDevice() {
				continue
			}
			entry := registry.DeviceEntry{
				Interface: iface,
				Address:   addr,
				Model:     desc.Type,
			}
			c.devices.Put(entry)
			newlyCreated = append(newlyCreated, newDeviceEntry{iface: iface, addr: addr, model: desc.Type})
		}
	}
	c.mu.Unlock()

	for _, nd := range newlyCreated {
		if !c.materialised(nd.addr) {
			continue
		}
		c.bus.Publish(hmevent.DeviceCreatedEvent{
			Base:        hmevent.NewBase(),
			CentralName: c.centralName,
			InterfaceID: string(nd.iface),
			Address:     nd.addr,
			Model:       nd.model,
			Source:      hmenum.SourceOfDeviceCreationCache,
		})
	}
	return nil
}

// materialised reports whether address exists in the domain model, i.e.
// whether a DeviceCreatedEvent for it can be resolved by its subscribers.
//
// Announcing a device the model does not hold produces an entity that every
// north-bound surface disagrees about: the WebSocket device-lifecycle plane
// broadcasts the creation, the MQTT bridge finds nothing to publish, and a
// REST read of the device 404s. Without a wired model the coordinator cannot
// tell and keeps announcing — the composition root always wires one.
func (c *DeviceCoordinator) materialised(address string) bool {
	if c.model == nil {
		return true
	}
	return c.model.HasDevice(address)
}

// DeviceDescriptionFetcher is the south-bound contract the coordinator
// uses during RefreshDeviceDescriptionsAndCreateMissingDevices to pull
// fresh descriptions from the CCU.
type DeviceDescriptionFetcher interface {
	// ListDevices returns all device and channel descriptions for iface.
	ListDevices(ctx context.Context, iface hmtypes.WireInterfaceID) ([]hmproto.DeviceDescription, error)
}

// RefreshDeviceDescriptionsAndCreateMissingDevices re-pulls all descriptions
// from the CCU for iface, updates the description registry, and creates
// device-registry entries for any address that is now described but not yet
// registered.
//
// The CCU's updateDevice, replaceDevice and readdedDevice callbacks run it,
// and so do the operator's device reload, the firmware refresh and, on
// openccu-lite, a changed firmware state.
//
// Domain devices are materialised by the ingest pipeline, not here, so a
// DeviceCreatedEvent is published only for an address the model already
// resolves — announcing one for an address that exists nowhere but in these
// registries produces an entity no north-bound surface can serve.
func (c *DeviceCoordinator) RefreshDeviceDescriptionsAndCreateMissingDevices(
	ctx context.Context,
	fetcher DeviceDescriptionFetcher,
	iface hmtypes.WireInterfaceID,
) error {
	if fetcher == nil {
		return errors.New("device_coordinator: refresh_device_descriptions: fetcher is nil")
	}
	descs, err := fetcher.ListDevices(ctx, iface)
	if err != nil {
		return fmt.Errorf("device_coordinator: refresh_device_descriptions: list devices: %w", err)
	}
	// Store the refreshed descriptions.
	for i := range descs {
		c.descs.Put(iface, descs[i])
	}
	// Create Device entries for any newly-known top-level devices.
	for i := range descs {
		d := descs[i]
		if !d.IsDevice() {
			continue
		}
		if c.devices.Has(iface, d.Address) {
			continue
		}
		entry := registry.DeviceEntry{
			Interface: iface,
			Address:   d.Address,
			Model:     d.Type,
		}
		c.devices.Put(entry)
		if !c.materialised(d.Address) {
			continue
		}
		c.bus.Publish(hmevent.DeviceCreatedEvent{
			Base:        hmevent.NewBase(),
			CentralName: c.centralName,
			InterfaceID: string(iface),
			Address:     d.Address,
			Model:       d.Type,
			Source:      hmenum.SourceOfDeviceCreationRefresh,
		})
	}
	return nil
}

// ChannelParamsetFetcher is the south-bound contract used by
// [DeviceCoordinator.ReloadChannelConfig] to re-pull a single channel's
// paramset descriptions from the CCU.
type ChannelParamsetFetcher interface {
	// GetParamsetDescription reads the descriptor for one paramset on the
	// given channel (VALUES / MASTER / LINK).
	GetParamsetDescription(ctx context.Context, channelAddress string, key hmenum.ParamsetKey) (map[string]hmproto.ParameterData, error)
}

// channelReloadParamsetKeys lists the paramset descriptions re-pulled for a
// channel reload.
var channelReloadParamsetKeys = []hmenum.ParamsetKey{
	hmenum.ParamsetKeyValues,
	hmenum.ParamsetKeyMaster,
	hmenum.ParamsetKeyLink,
}

// ReloadChannelConfig re-pulls the paramset descriptions (VALUES, MASTER,
// LINK) for a single channel from the CCU, re-stores them in the paramset
// registry (applying device-type patches). It reads descriptions only, no
// MASTER values.
//
// deviceModel carries the device TYPE field so the paramset patches match
// (see [registry.ParamsetRegistry.Add]); pass "" when the model is unknown.
//
// A missing paramset on the channel (e.g. a channel without a LINK set) is
// logged and skipped, not treated as a fatal error — only a wholesale fetch
// failure aborts. MASTER values are not read here; the caller's data-point
// refresh path owns that.
func (c *DeviceCoordinator) ReloadChannelConfig(
	ctx context.Context,
	fetcher ChannelParamsetFetcher,
	iface hmtypes.WireInterfaceID,
	channelAddress string,
	deviceModel string,
) error {
	if fetcher == nil {
		return errors.New("device_coordinator: reload_channel_config: fetcher is nil")
	}
	if channelAddress == "" {
		return errors.New("device_coordinator: reload_channel_config: empty channel address")
	}

	var fetched int
	for _, key := range channelReloadParamsetKeys {
		desc, err := fetcher.GetParamsetDescription(ctx, channelAddress, key)
		if err != nil {
			c.logger.Debug("reload_channel_config: paramset description skipped",
				"channel", channelAddress,
				"paramset", string(key),
				"error", err)
			continue
		}
		ps := make(hmproto.Paramset, len(desc))
		for name := range desc {
			ps[name] = desc[name]
		}
		if c.paramsets != nil {
			c.paramsets.Add(iface, channelAddress, key, ps, deviceModel)
		}
		fetched++
	}
	if fetched == 0 {
		return fmt.Errorf("device_coordinator: reload_channel_config: no paramset descriptions for %s", channelAddress)
	}

	// No MASTER value read here: the coordinator has no channel model to
	// seed with the result, so a read would be a CCU round trip whose
	// answer nobody keeps. MASTER values reach the data points through
	// the master-refresh path the channel already owns.
	return nil
}

// ReloadDeviceParamsets re-pulls the paramset descriptions of a device's root
// address and every one of its channels, as currently listed in the
// description registry, via [DeviceCoordinator.ReloadChannelConfig].
//
// It is the second half of a device-description refresh that followed
// [DeviceCoordinator.InvalidateFirmwareCache] or a replacement: the refresh
// restores the descriptions from listDevices, but nothing else re-reads the
// paramset descriptions it dropped, and without them the device's values can
// no longer be typed until the daemon restarts. Call it after the description
// refresh so the channel list is the fresh one.
//
// The device TYPE for the paramset patches comes from the root description.
// A failing channel is logged and skipped; only a device whose every address
// failed — or that is not described at all — returns an error.
func (c *DeviceCoordinator) ReloadDeviceParamsets(
	ctx context.Context,
	fetcher ChannelParamsetFetcher,
	iface hmtypes.WireInterfaceID,
	deviceAddress string,
) error {
	if fetcher == nil {
		return errors.New("device_coordinator: reload_device_paramsets: fetcher is nil")
	}
	if deviceAddress == "" {
		return errors.New("device_coordinator: reload_device_paramsets: empty device address")
	}
	var (
		addresses   []string
		deviceModel string
	)
	allDescs := c.descs.All(iface)
	for i := range allDescs {
		d := allDescs[i]
		if d.Address == deviceAddress {
			deviceModel = d.Type
			addresses = append(addresses, d.Address)
			continue
		}
		if d.Parent == deviceAddress {
			addresses = append(addresses, d.Address)
		}
	}
	if len(addresses) == 0 {
		return fmt.Errorf("device_coordinator: reload_device_paramsets: no descriptions for %s on %s", deviceAddress, iface)
	}
	var errs []error
	for _, addr := range addresses {
		if err := c.ReloadChannelConfig(ctx, fetcher, iface, addr, deviceModel); err != nil {
			c.logger.Warn("device_coordinator.reload_device_paramsets.channel_failed",
				slog.String("interface", string(iface)),
				slog.String("address", addr),
				slog.String("err", err.Error()))
			errs = append(errs, err)
		}
	}
	if len(errs) == len(addresses) {
		return fmt.Errorf("device_coordinator: reload_device_paramsets: every address of %s failed: %w", deviceAddress, errors.Join(errs...))
	}
	return nil
}

// PendingDevice identifies one device parked in the deferred-creation
// queue: announced over a newDevices callback while
// `delay_new_device_creation` is enabled, waiting for an operator to
// accept it.
//
// loom:reachable:reason="element type of PendingDevices(), which PublishPendingDevices calls from the newDevices callback to populate the operator inbox surface; a method-less data struct the analyzer's type heuristic (reachable only via its methods) cannot see used"
type PendingDevice struct {
	// Interface is the canonical wire interface id the device was
	// announced on.
	Interface hmtypes.WireInterfaceID
	// Address is the top-level device address.
	Address string
	// Model is the device type the CCU reported.
	Model string
}

// PendingDevices returns a snapshot of the deferred-creation queue,
// sorted by interface and address, so the north-bound inbox surface can
// show what is waiting for an operator. Only top-level devices are
// listed; their channels stay in the queue and are materialised
// together with the device on accept.
func (c *DeviceCoordinator) PendingDevices() []PendingDevice {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []PendingDevice
	for ifaceID, byAddress := range c.delayedDescs {
		iface := hmtypes.WireInterfaceID(ifaceID)
		for address, descs := range byAddress {
			model := ""
			for i := range descs {
				if descs[i].Address == address && descs[i].IsDevice() {
					model = descs[i].Type
					break
				}
			}
			if model == "" && c.descs != nil {
				// A known device re-announcing new channels parks no
				// device-level description; the cached one carries the model.
				if cached, ok := c.descs.Get(iface, address); ok {
					model = cached.Type
				}
			}
			out = append(out, PendingDevice{Interface: iface, Address: address, Model: model})
		}
	}
	slices.SortFunc(out, func(a, b PendingDevice) int {
		if a.Interface != b.Interface {
			return strings.Compare(string(a.Interface), string(b.Interface))
		}
		return strings.Compare(a.Address, b.Address)
	})
	return out
}

// TakeDelayedDeviceDescriptions removes the parked descriptions of one
// device from the deferred-creation queue and returns them, so the
// caller can run the same materialisation the immediate path runs. A
// device that is not (or no longer) parked yields nil, which is how a
// caller tells "nothing to accept here" from "accepted".
//
// The descriptions are handed out, not registered: registration and the
// DeviceCreatedEvent happen in [DeviceCoordinator.HandleAcceptedDevices]
// after the device has been materialised, so a north-bound subscriber
// resolves the device in the model when the event fires.
func (c *DeviceCoordinator) TakeDelayedDeviceDescriptions(
	ctx context.Context, iface hmtypes.WireInterfaceID, address string,
) []hmproto.DeviceDescription {
	ifaceID := string(iface)
	c.mu.Lock()
	defer c.mu.Unlock()
	byAddress, ok := c.delayedDescs[ifaceID]
	if !ok {
		return nil
	}
	descs, found := byAddress[address]
	if !found {
		return nil
	}
	delete(byAddress, address)
	if len(byAddress) == 0 {
		delete(c.delayedDescs, ifaceID)
	}
	// Accepted is not released. The device stops being held out of the
	// model — the pull must materialise it now, or the wizard has no
	// ise_id and no channels to configure — and starts being held out of
	// the ecosystems instead. Advancing rather than deleting is what
	// keeps the second hold across a restart.
	//
	// A failed accept puts the descriptions back through
	// StoreDelayedDeviceDescriptions, which re-records the pending phase.
	if set, ok := c.parked[ifaceID]; ok {
		delete(set, address)
		if len(set) == 0 {
			delete(c.parked, ifaceID)
		}
	}
	set, ok := c.unreleased[ifaceID]
	if !ok {
		set = make(map[string]struct{})
		c.unreleased[ifaceID] = set
	}
	set[address] = struct{}{}
	if sink := c.pending; sink != nil {
		if err := sink.Advance(ctx, ifaceID, address, PhaseUnreleased); err != nil {
			c.logger.Warn("device_coordinator.pending.advance_failed",
				slog.String("central", c.centralName),
				slog.String("address", address),
				slog.String("err", err.Error()),
				slog.String("detail", "the device is withheld from the ecosystems this run but a restart will publish it"))
		}
	}
	return descs
}

// IsReleased reports whether a device may reach the ecosystems — MQTT /
// Home Assistant, Matter, the outbound webhook.
//
// Absence of a hold means released, deliberately: every device on an
// existing installation has no row, so an upgrade publishes exactly what
// was published before. Only a device that entered through the wizard is
// ever withheld.
func (c *DeviceCoordinator) IsReleased(iface hmtypes.WireInterfaceID, address string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	set, ok := c.unreleased[string(iface)]
	if !ok {
		return true
	}
	_, held := set[address]
	return !held
}

// UnreleasedAddresses returns the devices of one interface that are
// materialised but still withheld from the ecosystems.
func (c *DeviceCoordinator) UnreleasedAddresses(iface hmtypes.WireInterfaceID) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	set := c.unreleased[string(iface)]
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// ReleaseDevice ends the hold on one device and reports whether it was
// held. The caller publishes the event that tells the ecosystems to pick
// it up; this method owns the state alone.
func (c *DeviceCoordinator) ReleaseDevice(ctx context.Context, iface hmtypes.WireInterfaceID, address string) bool {
	ifaceID := string(iface)
	c.mu.Lock()
	set, ok := c.unreleased[ifaceID]
	if !ok {
		c.mu.Unlock()
		return false
	}
	if _, held := set[address]; !held {
		c.mu.Unlock()
		return false
	}
	delete(set, address)
	if len(set) == 0 {
		delete(c.unreleased, ifaceID)
	}
	sink := c.pending
	c.mu.Unlock()
	if sink != nil {
		if err := sink.Remove(ctx, ifaceID, address); err != nil {
			c.logger.Warn("device_coordinator.pending.remove_failed",
				slog.String("central", c.centralName),
				slog.String("address", address),
				slog.String("err", err.Error()),
				slog.String("detail", "the device is released this run but a restart will withhold it again"))
		}
	}
	return true
}

// HandleAcceptedDevices performs the registry bookkeeping and event
// publication for devices an operator accepted out of the
// deferred-creation queue. It is [DeviceCoordinator.HandleNewDevices]
// with the creation source pinned to MANUAL, which is what north-bound
// consumers use to tell an operator-driven accept from a hot-plug.
func (c *DeviceCoordinator) HandleAcceptedDevices(iface hmtypes.WireInterfaceID, descriptions []hmproto.DeviceDescription) {
	// Always announced: an accept is an operator action on a device that
	// was held out of the model until now, so the event is the only thing
	// that tells the north-bound surfaces the device exists.
	c.ingestDescriptions(iface, descriptions, func(string) (hmenum.SourceOfDeviceCreation, bool) {
		return hmenum.SourceOfDeviceCreationManual, true
	})
}

// maxDelayedDevicesPerInterface bounds the number of distinct devices the
// pending-accept inbox holds per interface. A CCU fleet is a few hundred
// devices in total, so the cap is far above any real installation; it exists
// because the callback listener accepts newDevices announcements without
// authentication, and every entry stays until an operator accepts it.
const maxDelayedDevicesPerInterface = 1024

// StoreDelayedDeviceDescriptions stores device descriptions that have been
// received via a newDevices callback but not yet manually accepted. The
// descriptions are keyed by device address so the accept flow can look
// them up later.
//
// The store is idempotent per description address: a re-announcement replaces
// the pending description instead of stacking a second copy on top of it.
// This matters because the daemon answers listDevices with an empty array, so
// the CCU re-announces its complete inventory after every reconnect — an
// append-only inbox grew by another full copy of the fleet each time and
// nothing but the manual-accept flow ever removed anything.
//
// A description that adds nothing — its device exists and the description
// itself is already cached — is skipped for the same reason: the
// re-announcement after a reconnect covers the whole fleet, and parking it
// would present every device in the installation to the operator as "waiting
// for approval". A known device announcing an address the cache has never
// seen (the factory-reset re-pair) is still parked: that one does need an
// operator decision.
func (c *DeviceCoordinator) StoreDelayedDeviceDescriptions(ctx context.Context, iface hmtypes.WireInterfaceID, descriptions []hmproto.DeviceDescription) {
	ifaceID := string(iface)
	var newlyParked []parkedEntry
	locked := true
	c.mu.Lock()
	defer func() {
		if locked {
			c.mu.Unlock()
		}
	}()
	if _, ok := c.delayedDescs[ifaceID]; !ok {
		c.delayedDescs[ifaceID] = make(map[string][]hmproto.DeviceDescription)
	}
	pending := c.delayedDescs[ifaceID]
	for i := range descriptions {
		d := descriptions[i]
		// Key by the top-level device address (PARENT or ADDRESS itself).
		key := d.Parent
		if key == "" {
			key = d.Address
		}
		if c.devices != nil && c.devices.Has(iface, key) && c.descs != nil {
			if _, cached := c.descs.Get(iface, d.Address); cached {
				continue
			}
		}
		entry, known := pending[key]
		if !known && len(pending) >= maxDelayedDevicesPerInterface {
			c.logger.Warn("StoreDelayedDeviceDescriptions: pending-accept inbox is full",
				"interface", ifaceID,
				"address", key,
				"pending", len(pending))
			continue
		}
		if idx := slices.IndexFunc(entry, func(e hmproto.DeviceDescription) bool {
			return e.Address == d.Address
		}); idx >= 0 {
			entry[idx] = d
			continue
		}
		pending[key] = append(entry, d)
		newlyParked = append(newlyParked, parkedEntry{address: key, model: d.Type})
	}
	if len(pending) == 0 {
		delete(c.delayedDescs, ifaceID)
	}
	// Record the decision beside the payload. The in-memory set is what
	// the boot pull consults; the sink is what carries it across a
	// restart, which is the difference between a gate and a notice.
	if len(newlyParked) > 0 {
		set, ok := c.parked[ifaceID]
		if !ok {
			set = make(map[string]struct{}, len(newlyParked))
			c.parked[ifaceID] = set
		}
		for _, p := range newlyParked {
			set[p.address] = struct{}{}
		}
	}
	sink := c.pending
	c.mu.Unlock()
	locked = false

	// Outside the lock: the sink talks to SQLite, and a wedged database
	// must not hold the callback goroutine that is parking the device.
	// Failing to persist is logged, never fatal — the device stays parked
	// in memory for this run, which is the safe direction.
	if sink != nil {
		for _, p := range newlyParked {
			if err := sink.Add(ctx, ifaceID, p.address, p.model); err != nil {
				c.logger.Warn("device_coordinator.pending.add_failed",
					slog.String("central", c.centralName),
					slog.String("address", p.address),
					slog.String("err", err.Error()),
					slog.String("detail", "the device is held back this run but a restart will materialise it"))
			}
		}
	}
}

// parkedEntry is one address the deferred-creation queue just took on,
// carried out of the locked section so the sink write happens without
// holding the coordinator mutex.
type parkedEntry struct {
	address string
	model   string
}

// ParamsetConsistencyChecker is the south-bound contract used by
// CheckParamsetConsistency to read live paramset values from the CCU.
type ParamsetConsistencyChecker interface {
	GetParamset(ctx context.Context, channelAddress string, key hmenum.ParamsetKey) (map[string]any, error)
}

// ParamsetInconsistency records a detected mismatch between the
// persisted paramset description and the live CCU values for a device.
type ParamsetInconsistency struct {
	// DeviceAddress is the top-level device address.
	DeviceAddress string
	// InterfaceID is the CCU interface this inconsistency was found on.
	InterfaceID string
	// MissingParameters is the list of "channelAddress:parameterName"
	// pairs that appear in the description but are absent from the live
	// CCU paramset.
	MissingParameters []string
}

// CheckParamsetConsistency verifies that the persisted MASTER paramset
// descriptions match the live values returned by the CCU for the given device
// addresses. Reports from users describe HmIP devices whose MASTER
// description, after a firmware update, names parameters the CCU no longer
// returns with the values
// (https://homematic-forum.de/forum/viewtopic.php?t=77531; unverified here).
// Detected inconsistencies are returned; the daemon logs them.
//
// Only MASTER paramsets are checked; VALUES are volatile. Only HmIP devices
// are checked because the reports name no other family; any other
// interface is rejected with [hmerr.ErrUnsupported] rather than yielding an
// empty result that reads like a clean bill of health.
//
// The comparison is driven entirely by the paramset registry: it supplies both
// the channels to visit and the description each is measured against. That
// keeps the check independent of when the device descriptions arrive, which is
// a different point in the boot for a first-ever start (CCU callback, after
// init) than for a restart with a populated store (hydration, before wiring).
//
// The two interface arguments live in different identifier spaces and both are
// required: iface is the BARE interface the CCU names, which decides whether
// this is the HmIP service at all, while ifaceKey is the canonical
// `<central>-<iface>` wire id the description and paramset registries are
// keyed by. Passing the bare interface for both made every registry lookup
// miss on a named central, so the check reported a clean bill of health for a
// device it never looked at.
func (c *DeviceCoordinator) CheckParamsetConsistency(
	ctx context.Context,
	iface hmenum.Interface,
	ifaceKey hmtypes.WireInterfaceID,
	deviceAddresses []string,
	checker ParamsetConsistencyChecker,
) ([]ParamsetInconsistency, error) {
	if checker == nil {
		return nil, errors.New("device_coordinator: check_paramset_consistency: nil checker")
	}

	// The reports name HmIP devices only. Both
	// HmIP-RF and HmIP-Wired devices share the HmIP-RF service on the CCU, so
	// a single interface check covers both flavours. Rejecting the interface
	// here rather than skipping every device inside the loop keeps the two
	// gates from drifting apart: a caller widened past HmIP-RF would
	// otherwise read the empty result as a clean bill of health for devices
	// that were never looked at.
	if iface != hmenum.InterfaceHmIPRF {
		return nil, fmt.Errorf("device_coordinator: check_paramset_consistency: %w: applies to %s only, got %s",
			hmerr.ErrUnsupported, hmenum.InterfaceHmIPRF, iface)
	}

	var result []ParamsetInconsistency
	ifaceID := string(ifaceKey)

	for _, deviceAddr := range deviceAddresses {
		// Collect the device's channels from the paramset registry rather
		// than from the device descriptions. The check is about the paramset
		// registry: a channel without a cached MASTER description is skipped
		// below anyway, so the set of channels that can produce a finding is
		// exactly the set that registry knows.
		var channelAddresses []string
		for _, chAddr := range c.paramsets.GetChannelAddressesByParamsetKey(ifaceKey, deviceAddr)[hmenum.ParamsetKeyMaster] {
			// Device-level paramsets (address without a channel suffix) stay
			// out of scope: the stale-files symptom is reported per channel.
			if strings.Contains(chAddr, ":") {
				channelAddresses = append(channelAddresses, chAddr)
			}
		}

		var missingForDevice []string
		for _, chAddr := range channelAddresses {
			// Get cached MASTER paramset description.
			masterDesc, ok := c.paramsets.Get(ifaceKey, chAddr, hmenum.ParamsetKeyMaster)
			if !ok || len(masterDesc) == 0 {
				continue
			}

			// Filter to parameters with operations > 0 (visible/writable) —
			// unless the whole descriptor reports OPERATIONS=0. The registry
			// stores the wire descriptor, and some CCU firmwares under-report
			// OPERATIONS=0 for every MASTER parameter of a channel; the
			// device hydration normalises exactly that case to READ|WRITE
			// before it builds data points. Applying the plain filter there
			// emptied the expectation set and reported the channel clean —
			// silencing the check on the firmware it exists for — while a
			// single zero among non-zero entries stays what it looks like: a
			// parameter the CCU does not serve.
			expectedParams := make(map[string]struct{})
			quirkedDescriptor := allOperationsNone(masterDesc)
			for name := range masterDesc {
				if quirkedDescriptor || masterDesc[name].Operations > 0 {
					expectedParams[name] = struct{}{}
				}
			}
			if len(expectedParams) == 0 {
				continue
			}

			// Fetch live paramset — skip channel on any transport error.
			actualValues, err := checker.GetParamset(ctx, chAddr, hmenum.ParamsetKeyMaster)
			if err != nil {
				c.logger.Debug("CheckParamsetConsistency: skipping channel on fetch error",
					"channel", chAddr, "error", err)
				continue
			}

			// Detect missing parameters.
			for param := range expectedParams {
				if _, exists := actualValues[param]; !exists {
					missingForDevice = append(missingForDevice, chAddr+":"+param)
				}
			}
		}

		if len(missingForDevice) > 0 {
			c.logger.Warn("CheckParamsetConsistency: stale paramset detected",
				"device", deviceAddr, "interface", ifaceID,
				"missing_count", len(missingForDevice))
			result = append(result, ParamsetInconsistency{
				DeviceAddress:     deviceAddr,
				InterfaceID:       ifaceID,
				MissingParameters: missingForDevice,
			})
		}
	}
	return result, nil
}

// allOperationsNone reports whether every parameter of ps carries
// OPERATIONS=0, the signature of a firmware that under-reports the field for
// a whole paramset rather than hiding one parameter. Empty paramsets are not
// treated as quirked — there is nothing to expect from them.
func allOperationsNone(ps hmproto.Paramset) bool {
	if len(ps) == 0 {
		return false
	}
	for name := range ps {
		if ps[name].Operations != hmenum.OperationsNone {
			return false
		}
	}
	return true
}

// ReaddDevice handles re-pairing of a known device that was put into
// learn-mode while installation mode was active. The device may have changed
// parameters, so for each address:
//
//  1. The existing description/paramset cache entries are removed.
//  2. The device is dropped from the registry (DeviceRemovedEvent fires).
//  3. RefreshDeviceDescriptionsAndCreateMissingDevices recreates the device
//     with up-to-date descriptions.
//
// Nothing in the daemon calls it: the readdedDevice callback handler
// refreshes the descriptions without removing the device.
//
// Non-fatal errors (fetch failure for one address) are logged and skipped.
func (c *DeviceCoordinator) ReaddDevice(
	ctx context.Context,
	fetcher DeviceDescriptionFetcher,
	iface hmtypes.WireInterfaceID,
	deviceAddresses []string,
) error {
	if fetcher == nil {
		return errors.New("device_coordinator: readd_device: fetcher is nil")
	}
	for _, addr := range deviceAddresses {
		// Evict caches for this device.
		allDescs := c.descs.All(iface)
		for i := range allDescs {
			if allDescs[i].Address == addr || allDescs[i].Parent == addr {
				c.paramsets.DeleteChannel(iface, allDescs[i].Address)
				c.descs.Delete(iface, allDescs[i].Address)
			}
		}
		// Remove device from registry — DeviceRemovedEvent fires so the
		// cache coordinator evicts value-cache entries.
		if c.devices.Remove(iface, addr) {
			c.bus.Publish(hmevent.DeviceRemovedEvent{
				Base:        hmevent.NewBase(),
				CentralName: c.centralName,
				InterfaceID: string(iface),
				Address:     addr,
			})
		}
	}
	// Recreate devices from fresh descriptions.
	if err := c.RefreshDeviceDescriptionsAndCreateMissingDevices(ctx, fetcher, iface); err != nil {
		return fmt.Errorf("device_coordinator: readd_device: refresh: %w", err)
	}
	return nil
}

// LinkPeerFetcher is the south-bound contract used by
// RefreshDeviceLinkPeers to re-fetch link peer addresses from the CCU
// for each channel of a device.
//
// Production wires it through the adapter's backendLinkPeerFetcher
// (central/adapter/device_reloader.go), which adapts a backend's GetLinkPeers.
type LinkPeerFetcher interface {
	// GetLinkPeers returns the peer channel addresses linked to
	// channelAddress on the given interface. Returns an empty slice
	// (not an error) when no peers are configured.
	GetLinkPeers(ctx context.Context, iface hmtypes.WireInterfaceID, channelAddress string) ([]string, error)
}

// RefreshDeviceLinkPeers re-fetches the link peer addresses for every channel
// of the given device and publishes a [hmevent.LinkPeerChangedEvent] for each
// channel that has at least one peer. It is called from the device
// reload path (central/adapter/device_reloader.go).
//
// Non-fatal errors (CCU unreachable for one channel) are logged and skipped
// so a single bad channel does not abort the whole refresh.
func (c *DeviceCoordinator) RefreshDeviceLinkPeers(
	ctx context.Context,
	fetcher LinkPeerFetcher,
	iface hmtypes.WireInterfaceID,
	deviceAddress string,
) {
	if fetcher == nil {
		c.logger.Debug("RefreshDeviceLinkPeers: nil fetcher, skipping",
			"interface", string(iface), "device", deviceAddress)
		return
	}
	if !c.devices.Has(iface, deviceAddress) {
		c.logger.Debug("RefreshDeviceLinkPeers: device not in registry",
			"interface", string(iface), "device", deviceAddress)
		return
	}

	// Walk all channel descriptions for this device. We use All + filter
	// by Parent so the result does not depend on the Children list being
	// populated on the device description (it may be absent when the
	// description came from the cache).
	allDescs := c.descs.All(iface)
	for i := range allDescs {
		if allDescs[i].Parent != deviceAddress {
			continue
		}
		channelAddr := allDescs[i].Address
		peers, err := fetcher.GetLinkPeers(ctx, iface, channelAddr)
		if err != nil {
			c.logger.Debug("RefreshDeviceLinkPeers: GetLinkPeers error",
				"interface", string(iface),
				"channel", channelAddr,
				"error", err)
			continue
		}
		if len(peers) == 0 {
			continue
		}
		c.bus.Publish(hmevent.LinkPeerChangedEvent{
			Base:        hmevent.NewBase(),
			CentralName: c.centralName,
			Address:     channelAddr,
			Peers:       peers,
		})
	}
}

// FirmwareStateReader is the south-bound contract used by
// RefreshFirmwareDataByState to query the current firmware-update state
// for all devices on an interface.
//
// The adapter layer implements this by reading from the domain model
// registry.
type FirmwareStateReader interface {
	// DeviceFirmwareStates returns a map of device address →
	// DeviceFirmwareState for all devices on iface. Addresses missing
	// from the map are treated as DeviceFirmwareStateUnknown.
	DeviceFirmwareStates(iface hmtypes.WireInterfaceID) map[string]hmenum.DeviceFirmwareState
}

// RefreshFirmwareDataByState filters all known devices on iface to
// those whose firmware-update state is in the given set, then calls
// RefreshDeviceDescriptionsAndCreateMissingDevices once, on the first
// matching device. That call re-pulls the descriptions of the whole
// interface, so a single refresh covers every matching device. No match
// means no refresh.
//
// This is called by the scheduler jobs for the
// DELIVER_FIRMWARE_IMAGE and PERFORMING_UPDATE state groups.
//
// A refresh failure is logged and not returned.
func (c *DeviceCoordinator) RefreshFirmwareDataByState(
	ctx context.Context,
	fetcher DeviceDescriptionFetcher,
	stateReader FirmwareStateReader,
	iface hmtypes.WireInterfaceID,
	states []hmenum.DeviceFirmwareState,
) error {
	if fetcher == nil {
		return errors.New("device_coordinator: refresh_firmware_data_by_state: nil fetcher")
	}
	if stateReader == nil || len(states) == 0 {
		return nil
	}

	stateSet := make(map[hmenum.DeviceFirmwareState]struct{}, len(states))
	for _, s := range states {
		stateSet[s] = struct{}{}
	}

	deviceStates := stateReader.DeviceFirmwareStates(iface)
	for addr, state := range deviceStates {
		if _, match := stateSet[state]; !match {
			continue
		}
		if err := c.RefreshDeviceDescriptionsAndCreateMissingDevices(ctx, fetcher, iface); err != nil {
			c.logger.Warn("RefreshFirmwareDataByState: refresh failed",
				"interface", string(iface),
				"device", addr,
				"state", string(state),
				"error", err)
		}
		// One call per iface is sufficient — the description pull covers
		// all devices. Break after the first match.
		break
	}
	return nil
}

// RefreshFirmwareData re-pulls device descriptions for all known interfaces
// so that firmware-version fields in the description registry reflect the
// current CCU state. Unlike [RefreshFirmwareDataByState], no state filter is
// applied — every interface is refreshed unconditionally.
//
// Non-fatal per-interface errors are logged and skipped so a single
// unreachable interface does not abort the sweep.
func (c *DeviceCoordinator) RefreshFirmwareData(ctx context.Context, fetcher DeviceDescriptionFetcher) error {
	if fetcher == nil {
		return errors.New("device_coordinator: refresh_firmware_data: nil fetcher")
	}
	for _, iface := range c.descs.GetInterfaceIDs() {
		if err := c.RefreshDeviceDescriptionsAndCreateMissingDevices(ctx, fetcher, iface); err != nil {
			c.logger.Warn("RefreshFirmwareData: refresh failed",
				"interface", string(iface),
				"error", err)
		}
	}
	return nil
}

// ReplaceDevice handles a CCU device-replacement event: the old device is
// evicted from every registry layer and from the domain model, a
// DeviceRemovedEvent is emitted, then the replacement device's descriptions
// are fetched and stored.
//
// Substitution constraint: both devices are on the same interface. The
// CCU owns the type-compatibility check (rfd:
// OpenCCU-Base/src/rfd/RFManager.cpp:1488-1535, hs485d:
// OpenCCU-Base/src/hs485d/HS485Device.cpp:1034-1043) and legitimately
// approves compatible cross-type swaps, so a differing model string is
// logged and proceeds rather than aborting — refusing here would strand
// the model after the CCU has already performed the swap. If the old
// device is unknown the method returns a descriptive error without
// modifying any state.
func (c *DeviceCoordinator) ReplaceDevice(
	ctx context.Context,
	fetcher DeviceDescriptionFetcher,
	iface hmtypes.WireInterfaceID,
	oldAddr, newAddr string,
) error {
	if fetcher == nil {
		return errors.New("device_coordinator: replace_device: nil fetcher")
	}

	// Validate old device exists.
	oldEntry, ok := c.devices.Get(iface, oldAddr)
	if !ok {
		return fmt.Errorf("device_coordinator: replace_device: old device %q not found on interface %s", oldAddr, iface)
	}

	// A cross-type but CCU-approved replacement is legitimate; note it
	// and proceed rather than reject a swap the CCU already made.
	if newDesc, ok := c.descs.Get(iface, newAddr); ok && newDesc.Type != "" && newDesc.Type != oldEntry.Model {
		c.logger.Info("device_coordinator.replace_device.cross_type",
			slog.String("interface", string(iface)),
			slog.String("old", oldAddr),
			slog.String("old_model", oldEntry.Model),
			slog.String("new", newAddr),
			slog.String("new_model", newDesc.Type))
	}

	// Evict old device: remove all channel descriptions + paramsets, then the device entry.
	allDescs := c.descs.All(iface)
	for i := range allDescs {
		if allDescs[i].Address == oldAddr || allDescs[i].Parent == oldAddr {
			c.paramsets.DeleteChannel(iface, allDescs[i].Address)
			c.descs.Delete(iface, allDescs[i].Address)
		}
	}
	// The domain model has to lose the device too, or REST / WebSocket keep
	// serving the replaced device — with all its data points — until the
	// daemon restarts. The model's own removal tears the channels down and
	// publishes the removal event, so the registry eviction below only
	// announces the drop when the model had nothing to announce.
	removedFromModel := false
	if c.model != nil {
		removedFromModel = c.model.RemoveDevice(oldAddr)
	}
	if c.devices.Remove(iface, oldAddr) && !removedFromModel {
		c.bus.Publish(hmevent.DeviceRemovedEvent{
			Base:        hmevent.NewBase(),
			CentralName: c.centralName,
			InterfaceID: string(iface),
			Address:     oldAddr,
		})
	}

	// Ingest replacement device via the standard refresh pipeline.
	if err := c.RefreshDeviceDescriptionsAndCreateMissingDevices(ctx, fetcher, iface); err != nil {
		return fmt.Errorf("device_coordinator: replace_device: refresh: %w", err)
	}
	// The removal and the creation announced themselves; this joins them.
	newModel := ""
	if d, ok := c.descs.Get(iface, newAddr); ok {
		newModel = d.Type
	}
	c.bus.Publish(hmevent.DeviceReplacedEvent{
		Base:        hmevent.NewBase(),
		CentralName: c.centralName,
		InterfaceID: string(iface),
		OldAddress:  oldAddr,
		NewAddress:  newAddr,
		OldModel:    oldEntry.Model,
		NewModel:    newModel,
	})
	return nil
}

// InvalidateFirmwareCache evicts all cached descriptions and paramset data
// for deviceAddress, so stale pre-update metadata is not served.
//
// Its callers are the updateDevice (hint=0) and readdedDevice callback
// handlers in the adapter layer. Eviction alone leaves the device without
// metadata: those handlers follow it with
// [DeviceCoordinator.RefreshDeviceDescriptionsAndCreateMissingDevices] and
// [DeviceCoordinator.ReloadDeviceParamsets] to re-pull both halves.
func (c *DeviceCoordinator) InvalidateFirmwareCache(iface hmtypes.WireInterfaceID, deviceAddress string) {
	allDescs := c.descs.All(iface)
	for i := range allDescs {
		d := allDescs[i]
		if d.Address == deviceAddress || d.Parent == deviceAddress {
			c.paramsets.DeleteChannel(iface, d.Address)
			c.descs.Delete(iface, d.Address)
		}
	}
}

// RefreshDeviceDescriptions re-pulls device descriptions for iface from the
// CCU. When refreshOnlyExisting is true, only devices already present in the
// description registry are updated (descriptions for unknown addresses are
// skipped); when false, all descriptions returned by the CCU are applied.
//
// This is the parameterised variant of
// [RefreshDeviceDescriptionsAndCreateMissingDevices]; the boolean flag avoids
// a full re-apply when the operator only wants to refresh known state.
func (c *DeviceCoordinator) RefreshDeviceDescriptions(
	ctx context.Context,
	fetcher DeviceDescriptionFetcher,
	iface hmtypes.WireInterfaceID,
	refreshOnlyExisting bool,
) error {
	if fetcher == nil {
		return errors.New("device_coordinator: refresh_device_descriptions: nil fetcher")
	}
	descs, err := fetcher.ListDevices(ctx, iface)
	if err != nil {
		return fmt.Errorf("device_coordinator: refresh_device_descriptions: %w", err)
	}
	for i := range descs {
		if refreshOnlyExisting {
			if _, ok := c.descs.Get(iface, descs[i].Address); !ok {
				continue
			}
		}
		c.descs.Put(iface, descs[i])
	}
	return nil
}

// IdentifyDevicesMissingParamsets scans the description registry for iface
// and returns the channel addresses that still need a paramset-description
// fetch: channels whose own description declares MASTER or VALUES in its
// PARAMSETS list while the paramset registry holds neither. These are
// channels created from cache or a partial pull, or whose descriptions were
// evicted and never re-pulled.
//
// A channel that declares neither MASTER nor VALUES is never reported: no
// fetch can produce an entry for it, so reporting it would make every
// periodic caller refetch it forever. Root (device) addresses are not
// considered.
func (c *DeviceCoordinator) IdentifyDevicesMissingParamsets(iface hmtypes.WireInterfaceID) []string {
	allDescs := c.descs.All(iface)
	var missing []string
	for i := range allDescs {
		d := allDescs[i]
		// Only check channel addresses (colon-separated), not top-level devices.
		if !strings.Contains(d.Address, ":") {
			continue
		}
		if !slices.Contains(d.Paramsets, string(hmenum.ParamsetKeyMaster)) &&
			!slices.Contains(d.Paramsets, string(hmenum.ParamsetKeyValues)) {
			continue
		}
		_, hasMaster := c.paramsets.Get(iface, d.Address, hmenum.ParamsetKeyMaster)
		_, hasValues := c.paramsets.Get(iface, d.Address, hmenum.ParamsetKeyValues)
		if !hasMaster && !hasValues {
			missing = append(missing, d.Address)
		}
	}
	return missing
}

// DeviceNameOverrideChecker is the optional hook called by
// [RenameNewDeviceFromOverride] to look up an operator-configured name
// override for a device address. Wire it via
// [DeviceCoordinator.SetDeviceNameOverrideChecker].
type DeviceNameOverrideChecker interface {
	// GetNameOverride returns (name, true) when an override exists for
	// deviceAddress, ("", false) when no override is configured.
	GetNameOverride(deviceAddress string) (string, bool)
}

// SetDeviceNameOverrideChecker wires the override-lookup hook. Nil disables
// the feature (RenameNewDeviceFromOverride becomes a no-op). Returns the
// receiver for chaining.
func (c *DeviceCoordinator) SetDeviceNameOverrideChecker(ch DeviceNameOverrideChecker) *DeviceCoordinator {
	c.mu.Lock()
	c.nameOverrideChecker = ch
	c.mu.Unlock()
	return c
}

// RenameNewDeviceFromOverride checks whether deviceAddress has an
// operator-configured name override (via the wired [DeviceNameOverrideChecker])
// and, if so, invokes the rename callback so the operator-assigned name is
// applied immediately when the device first appears.
//
// It has no production caller yet: the operator name-override feature is
// not wired (see the ratchet entry in
// tests/contract/wiring_setter_callers_test.go and the corresponding
// notes/parity/by_design.md row).
// A future device-lifecycle subscriber would invoke it when a
// [hmevent.DeviceCreatedEvent] arrives and hand it the adapter layer's
// rename callback.
func (c *DeviceCoordinator) RenameNewDeviceFromOverride(iface hmtypes.WireInterfaceID, deviceAddress string, renameCallback func(address, name string)) {
	c.mu.Lock()
	ch := c.nameOverrideChecker
	c.mu.Unlock()
	if ch == nil || renameCallback == nil {
		return
	}
	name, ok := ch.GetNameOverride(deviceAddress)
	if !ok || name == "" {
		return
	}
	renameCallback(deviceAddress, name)
	c.logger.Debug(
		"RenameNewDeviceFromOverride: applied override name",
		"address", deviceAddress,
		"interface", string(iface),
		"name", name,
	)
}

// ScheduleParamsetConsistencyCheck launches a background goroutine that runs
// CheckParamsetConsistency for the given device addresses. The check runs
// asynchronously so it does not delay device creation for the caller.
//
// The goroutine is tracked in c.wg so [Stop] can wait for it to drain during
// shutdown, and recovers from a panic in the checker or onResult callback so
// a single misbehaving implementation cannot take down the daemon.
//
// iface / ifaceKey carry the same split as [CheckParamsetConsistency]: the
// bare interface gates the HmIP-only check, the wire id keys the registries.
func (c *DeviceCoordinator) ScheduleParamsetConsistencyCheck(
	ctx context.Context,
	iface hmenum.Interface,
	ifaceKey hmtypes.WireInterfaceID,
	deviceAddresses []string,
	checker ParamsetConsistencyChecker,
	onResult func([]ParamsetInconsistency),
) {
	if checker == nil || len(deviceAddresses) == 0 {
		return
	}
	c.wg.Go(func() {
		defer func() {
			if r := recover(); r != nil {
				c.logger.Error("ScheduleParamsetConsistencyCheck: goroutine panicked",
					"interface", string(iface),
					"panic", r,
					"stack", string(debug.Stack()))
			}
		}()
		inconsistencies, err := c.CheckParamsetConsistency(ctx, iface, ifaceKey, deviceAddresses, checker)
		if err != nil {
			c.logger.Warn("ScheduleParamsetConsistencyCheck: check failed",
				"interface", string(iface), "error", err)
			return
		}
		if onResult != nil && len(inconsistencies) > 0 {
			onResult(inconsistencies)
		}
	})
}
