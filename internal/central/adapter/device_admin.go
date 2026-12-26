// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// DeviceAdminDomain is the live implementation of handlers.DeviceAdmin.
// It walks the central registry, locates the device's owning central
// and dispatches the operation. Most calls go to the interface's backend;
// the renaming path persists through the central's rename hook installed via
// SetRenameDeviceFn (on a CCU: JSON-RPC Device.setName / Channel.setName).
type DeviceAdminDomain struct {
	registry *central.Registry
	writer   *client.ValueWriter
	audit    audit.Recorder
}

// NewDeviceAdminDomain wires the live adapter.
func NewDeviceAdminDomain(r *central.Registry, w *client.ValueWriter) *DeviceAdminDomain {
	return &DeviceAdminDomain{registry: r, writer: w}
}

// SetAuditRecorder wires the audit sink. Every change this domain makes on a
// system is recorded here, after it succeeded, so REST, WebSocket and MCP
// callers all leave the same single entry. Returns the receiver so call
// sites can chain.
func (a *DeviceAdminDomain) SetAuditRecorder(rec audit.Recorder) *DeviceAdminDomain {
	a.audit = rec
	return a
}

// record writes one entry for a change that reached the central called
// centralName. address is the device or channel the change was made on.
func (a *DeviceAdminDomain) record(ctx context.Context, centralName string, action audit.Action, address, note string) {
	audit.RecordFrom(ctx, a.audit, audit.Entry{
		Action: action, Central: centralName, DeviceAddress: address,
		Note: audit.SourceNote(ctx, note),
	})
}

// ErrNoDeviceBackend bubbles when the CCU backend cannot be resolved: the
// domain has no registry or writer wired, or the device's interface has no
// backend registered. A device no central's model holds is a different
// answer — [interfaces.ErrDeviceNotFound] — because nothing upstream was
// even attempted.
var ErrNoDeviceBackend = errors.New("device-admin: no backend for device")

// resolve walks the centrals ctx may consult (see [requestUnits]) and finds
// the owning device + backend.
// Returns the backend so callers can issue XML-RPC operations
// against the device's interface.
func (a *DeviceAdminDomain) resolve(ctx context.Context, deviceAddress string) (backends.Operations, error) {
	backend, _, _, err := a.resolveWithDevice(ctx, deviceAddress)
	return backend, err
}

// resolveWithDevice is [DeviceAdminDomain.resolve] plus the model device the
// backend was resolved for, so an operation can consult the interface's own
// capability set before it puts a call on the wire, and the central that
// owns it.
//
//nolint:gocritic // unnamedResult: the four distinct types say what they are
func (a *DeviceAdminDomain) resolveWithDevice(ctx context.Context, deviceAddress string) (backends.Operations, *device.Device, *central.Unit, error) {
	if a.registry == nil || a.writer == nil {
		return nil, nil, nil, ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(deviceAddress)
		if !ok {
			continue
		}
		backend, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
		if !ok {
			return nil, nil, nil, fmt.Errorf("%w: %s/%s", ErrNoDeviceBackend, u.Name(), dev.InterfaceID)
		}
		return backend, dev, u, nil
	}
	return nil, nil, nil, fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, deviceAddress)
}

// UnpairDevice asks the CCU to unpair the device. Maps to the CCU's
// XML-RPC `deleteDevice(address, flags)` call via the backend's
// [backends.Operations.DeleteDevice]. reset factory-resets the device as
// part of the removal ([backends.DeleteFlagReset]); force removes an
// unreachable device even when the CCU cannot complete the handshake
// ([backends.DeleteFlagForce]).
//
// On success the in-memory caches (paramset, description, model
// registry) drop the device so the SPA does not see a stale entry
// while the CCU's `deleteDevices` callback catches up. CUxD does not
// expose unpair and answers ErrUnsupported, which the handler maps to 422.
func (a *DeviceAdminDomain) UnpairDevice(ctx context.Context, address string, reset, force bool) error {
	if a.registry == nil || a.writer == nil {
		return ErrNoDeviceBackend
	}
	flags := 0
	if reset {
		flags |= backends.DeleteFlagReset
	}
	if force {
		flags |= backends.DeleteFlagForce
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		backend, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
		if !ok {
			return fmt.Errorf("%w: %s/%s", ErrNoDeviceBackend, u.Name(), dev.InterfaceID)
		}
		if err := backend.DeleteDevice(ctx, address, flags); err != nil {
			return err
		}
		// Drop the local caches. The CCU's `deleteDevices` callback
		// will re-publish the deletion event; doing it eagerly here
		// keeps the SPA snappy.
		//
		// The description and paramset registries are keyed by the canonical
		// wire id (`<central>-<iface>`) and carry one entry per CHANNEL, not
		// one per device: deleting the device address under the bare interface
		// matched nothing, so every channel's descriptions survived the unpair
		// and the persistence sink was never asked to drop the SQLite rows —
		// which the next boot then rehydrated into a device the CCU no longer
		// reports. Snapshot the channels before RemoveDevice tears them down.
		iface := hmtypes.ParseWireInterfaceID(dev.InterfaceID)
		channels := dev.Channels()
		u.RemoveDevice(address)
		u.DeviceRegistry.Remove(iface, address)
		u.DescRegistry.Delete(iface, address)
		u.ParamsetReg.DeleteChannel(iface, address)
		for _, ch := range channels {
			u.DescRegistry.Delete(iface, ch.Address)
			u.ParamsetReg.DeleteChannel(iface, ch.Address)
		}
		a.record(ctx, u.Name(), audit.ActionDeviceDelete, address, fmt.Sprintf("reset=%t force=%t", reset, force))
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}

// RenameDevice updates the device name and persists it to the CCU via
// the central's rename hook (on a CCU JSON-RPC `Device.setName`). When
// includeChannels is true every channel is renamed along with the
// "<name>:<channelNo>" pattern. The persistent call's error is
// propagated — a failed CCU rename is not silently swallowed.
func (a *DeviceAdminDomain) RenameDevice(ctx context.Context, address, name string, includeChannels bool) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		if _, ok := u.ModelRegistry.Get(address); !ok {
			continue
		}
		if err := u.RenameDeviceWithChannels(ctx, address, name, includeChannels); err != nil {
			return err
		}
		a.record(ctx, u.Name(), audit.ActionDeviceRename, address, fmt.Sprintf("name=%q include_channels=%t", name, includeChannels))
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}

// RenameChannel updates a single channel name and persists it to the
// CCU via the central's rename hook (on a CCU JSON-RPC `Channel.setName`). The
// channel address is resolved as deviceAddr + ":" + channelNo. The
// persistent call's error is propagated.
func (a *DeviceAdminDomain) RenameChannel(ctx context.Context, deviceAddr string, channelNo int, name string) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	channelAddress := deviceAddr + ":" + strconv.Itoa(channelNo)
	for _, u := range a.registry.Scoped(ctx) {
		if _, ok := u.ModelRegistry.Get(deviceAddr); !ok {
			continue
		}
		if err := u.RenameChannel(ctx, channelAddress, name); err != nil {
			return err
		}
		a.record(ctx, u.Name(), audit.ActionDeviceRename, channelAddress, fmt.Sprintf("name=%q", name))
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, deviceAddr)
}

// AcceptInboxDevice promotes a pending device into the running
// registry. Two things can hold a device back and the operator sees
// both as one inbox entry, so the accept handles both:
//
//   - The CCU's own inbox: the Rega script flips the device's
//     `ReadyConfig` flag. For a device the model already holds,
//     ListDevices is called once afterwards; its answer is not used.
//   - The daemon's deferred-creation queue (`delay_new_device_creation`):
//     the announced descriptions are parked until this call materialises
//     them. Accepting only on the CCU left such a device without a
//     single data point until the next daemon restart.
//
// opts carries optional first-time configuration (name, rooms,
// functions) applied best-effort against the accepting central right
// after the promotion, and before the deferred materialisation so the
// new device is built with its final name. Those follow-up steps run
// only once the accept itself succeeded; if any of them fails the
// returned error wraps [interfaces.ErrAcceptConfigIncomplete] so the
// caller can tell the device WAS accepted and only the configuration
// needs to be re-applied.
func (a *DeviceAdminDomain) AcceptInboxDevice(
	ctx context.Context, address string, opts interfaces.AcceptInboxOptions,
) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	var notInInbox bool
	for _, u := range a.registry.Scoped(ctx) {
		if u.HubModel == nil {
			continue
		}
		_, deferred := pendingInterfaceOf(u, address)
		if err := u.HubModel.AcceptInboxDeviceRemote(ctx, address); err != nil {
			if errors.Is(err, interfaces.ErrInboxDeviceNotFound) {
				if deferred {
					// The CCU has already configured the device; only this
					// daemon is still holding it back. That is a complete
					// accept, not a stale entry.
					return a.finishAccept(ctx, u, address, opts)
				}
				// This central no longer has the device in its inbox (it
				// settled or was removed on the CCU). Drop the stale entry so
				// the SPA updates immediately, and remember it in case no
				// other central holds the device either.
				u.HubModel.Inbox.Remove(address)
				notInInbox = true
			}
			if deferred {
				if errors.Is(err, hub.ErrNoInboxAccepter) {
					// This central has no CCU-side inbox at all (a backend
					// without the pairing concept). Only the deferred queue
					// holds the device, so accepting it here is the whole job.
					return a.finishAccept(ctx, u, address, opts)
				}
				// The CCU-side accept failed on the very central that parked
				// the device. Materialising it now would hide that failure,
				// so surface it and leave the entry pending.
				return fmt.Errorf("accept inbox device %s: %w", address, err)
			}
			// Try the next central — the inbox may live on another CCU.
			continue
		}
		// Best-effort: neither the answer nor an error of this read is
		// used.
		if a.writer != nil {
			if dev, ok := u.ModelRegistry.Get(address); ok {
				if backend, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID)); ok {
					_, _ = backend.ListDevices(ctx)
				}
			}
		}
		return a.finishAccept(ctx, u, address, opts)
	}
	if notInInbox {
		// At least one central reported the device gone and none accepted it:
		// the inbox entry is stale. That is a different answer from "no
		// backend could be reached", so it gets its own sentinel — the two
		// are told apart by the REST layer, which owns the status mapping
		// (internal/north/rest/handlers/device_admin.go).
		return fmt.Errorf("%w: device %s", interfaces.ErrInboxDeviceNotFound, address)
	}
	return fmt.Errorf("%w: device %s", ErrNoDeviceBackend, address)
}

// ReleaseDevice finishes onboarding on whichever central withholds the
// address, publishing it to the ecosystems.
//
// Walking the centrals ctx may consult mirrors AcceptInboxDevice: an address
// is unique per CCU, so an unbound request tries each central in name order,
// while a request bound to one central (see [requestUnits]) tries only that
// one.
func (a *DeviceAdminDomain) ReleaseDevice(ctx context.Context, address string) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		if ReleaseDevice(ctx, u, address) {
			a.record(ctx, u.Name(), audit.ActionDeviceRelease, address, "")
			return nil
		}
	}
	return fmt.Errorf("%w: device %s is not withheld", interfaces.ErrInboxDeviceNotFound, address)
}

// finishAccept runs the two steps that follow a successful promotion on
// the accepting central: the materialisation of a deferred device and
// the optional first-time configuration.
//
// The materialisation goes first because the configuration reads the
// model. [central.Unit.RenameDeviceWithChannels] renames the channels off
// the model device and returns before its channel loop when the registry
// does not hold the address, so configuring a device that was still
// parked renamed the device on the CCU and left every channel with its
// old name — the operator ticked "rename channels too" and no channel
// was renamed at all.
//
// The configuration is attempted even when the materialisation failed:
// the CCU accepted the device either way, and the rename and the
// rooms / functions writes address it on the CCU directly. A
// materialisation failure is the error that surfaces, because the device
// stays parked and retryable; a configuration failure alone is wrapped
// so the caller can tell the device WAS accepted — and it is recorded as
// accepted, the entry naming the configuration that did not land.
func (a *DeviceAdminDomain) finishAccept(
	ctx context.Context, u *central.Unit, address string, opts interfaces.AcceptInboxOptions,
) error {
	_, acceptErr := AcceptPendingDevice(ctx, u, address)
	configErr := applyInitialConfig(ctx, u, address, opts)
	if acceptErr != nil {
		return acceptErr
	}
	note := acceptNote(opts)
	if configErr != nil {
		note += " (partial: the initial configuration did not fully apply)"
	}
	a.record(ctx, u.Name(), audit.ActionDeviceAccept, address, strings.TrimSpace(note))
	if configErr != nil {
		return fmt.Errorf("%w: %w", interfaces.ErrAcceptConfigIncomplete, configErr)
	}
	return nil
}

// acceptNote names the first-time configuration an accept carried.
func acceptNote(opts interfaces.AcceptInboxOptions) string {
	var parts []string
	if opts.Name != "" {
		parts = append(parts, fmt.Sprintf("name=%q", opts.Name))
	}
	if opts.Rooms != nil {
		parts = append(parts, fmt.Sprintf("rooms=%v", opts.Rooms))
	}
	if opts.Functions != nil {
		parts = append(parts, fmt.Sprintf("functions=%v", opts.Functions))
	}
	return strings.Join(parts, " ")
}

// applyInitialConfig runs the optional first-time configuration steps
// (rename, rooms, functions) against the central that just accepted an
// inbox device. Every requested step is attempted even when an earlier
// one fails, and every error is joined into the return value so a
// partial failure is neither hidden nor short-circuits the remaining
// steps. The rooms / functions writes go straight to the hub remotes
// (Rega `set_device_rooms` / `set_device_functions`) rather than the
// [DeviceAdminDomain.SetRooms] wrapper: the CCU owns those assignments,
// and addressing the device there keeps them working even when the
// materialisation this runs after did not build a model device.
func applyInitialConfig(
	ctx context.Context, u *central.Unit, address string, opts interfaces.AcceptInboxOptions,
) error {
	var errs []error
	if opts.Name != "" {
		if err := u.RenameDeviceWithChannels(ctx, address, opts.Name, opts.IncludeChannels); err != nil {
			errs = append(errs, fmt.Errorf("rename: %w", err))
		}
	}
	// The hub remotes write to the CCU alone, and the materialisation this
	// runs after read the CCU before those writes landed — so the model is
	// stamped here too. Without it a freshly accepted device renders
	// without its room and its function until the periodic device-details
	// restamp catches up, up to five minutes later.
	var dev *device.Device
	if u.ModelRegistry != nil {
		if d, ok := u.ModelRegistry.Get(address); ok && d != nil {
			dev = d
		}
	}
	var stamped bool
	if opts.Rooms != nil && u.HubModel != nil {
		switch err := u.HubModel.SetDeviceRoomsRemote(ctx, address, opts.Rooms); {
		case err != nil:
			errs = append(errs, fmt.Errorf("rooms: %w", err))
		case dev != nil:
			dev.SetRooms(opts.Rooms)
			stamped = true
		}
	}
	if opts.Functions != nil && u.HubModel != nil {
		switch err := u.HubModel.SetDeviceFunctionsRemote(ctx, address, opts.Functions); {
		case err != nil:
			errs = append(errs, fmt.Errorf("functions: %w", err))
		case dev != nil:
			dev.SetFunctions(opts.Functions)
			stamped = true
		}
	}
	// One event for both assignments: it makes every north-bound adapter
	// re-materialise the device's whole footprint, so a second one would
	// only republish what the first already carried.
	if stamped {
		u.PublishDeviceMetadataChanged(dev)
	}
	return errors.Join(errs...)
}

// UpdateFirmware triggers a device firmware update. On a CCU the backend
// calls the interface process's XML-RPC `installFirmware` and falls back to
// `updateFirmware` when that answers with a fault.
//
// Interfaces outside [hmenum.InterfacesSupportingFirmwareUpdates] answer
// [backends.ErrUnsupported] before a wire call is made, as every sibling admin
// op does — a VirtualDevices device otherwise reached the CCU's XML-RPC
// updateFirmware for an aggregated group with no radio behind it.
func (a *DeviceAdminDomain) UpdateFirmware(ctx context.Context, address string) error {
	backend, dev, u, err := a.resolveWithDevice(ctx, address)
	if err != nil {
		return err
	}
	if !dev.Interface.SupportsFirmwareUpdates() {
		return fmt.Errorf("update firmware: interface %s: %w", dev.Interface, backends.ErrUnsupported)
	}
	if err := backend.UpdateFirmware(ctx, address); err != nil {
		return err
	}
	a.record(ctx, u.Name(), audit.ActionDeviceFirmwareUpdate, address, "")
	return nil
}

// RestoreDeviceConfig re-transmits the centrally stored configuration
// (MASTER paramsets of every channel plus link peerings) to the device
// via `restoreConfigToDevice` (XML-RPC). It is offered on BidCos-RF only
// ([hmenum.Interface.SupportsConfigRestore] gives the reasons); devices on
// any other interface answer [backends.ErrUnsupported] before a wire call is
// made. The CCU runs the transfer asynchronously (CONFIG_PENDING).
func (a *DeviceAdminDomain) RestoreDeviceConfig(ctx context.Context, address string) error {
	if a.registry == nil || a.writer == nil {
		return ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		if !dev.Interface.SupportsConfigRestore() {
			return fmt.Errorf("restore config: interface %s: %w", dev.Interface, backends.ErrUnsupported)
		}
		backend, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
		if !ok {
			return fmt.Errorf("%w: %s/%s", ErrNoDeviceBackend, u.Name(), dev.InterfaceID)
		}
		if err := backend.RestoreConfigToDevice(ctx, address); err != nil {
			return err
		}
		a.record(ctx, u.Name(), audit.ActionDeviceConfigRestore, address, "restore stored config to device")
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}

// ClearConfigCache asks the device's interface process to discard the
// configuration it holds for the device via `clearConfigCache` (XML-RPC;
// OpenCCU-Base src/rfd/XmlRpcMethods.cpp:524, src/hs485d/XmlRpcMethods.cpp:430).
// Only rfd (BidCos-RF) and
// hs485d (BidCos-Wired) expose the method; devices on any other interface
// answer [backends.ErrUnsupported] before a wire call is made.
func (a *DeviceAdminDomain) ClearConfigCache(ctx context.Context, address string) error {
	if a.registry == nil || a.writer == nil {
		return ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		if !dev.Interface.SupportsConfigCacheClear() {
			return fmt.Errorf("clear config cache: interface %s: %w", dev.Interface, backends.ErrUnsupported)
		}
		backend, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
		if !ok {
			return fmt.Errorf("%w: %s/%s", ErrNoDeviceBackend, u.Name(), dev.InterfaceID)
		}
		if err := backend.ClearConfigCache(ctx, address); err != nil {
			return err
		}
		a.record(ctx, u.Name(), audit.ActionDeviceConfigCacheClear, address, "")
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}

// AssignRFInterface pins a BidCos-RF device to the RF gateway with serial
// interfaceAddress via `setBidcosInterface` (XML-RPC), or — with roaming
// true — lets the BidCos-RF daemon re-assign the device by signal strength
// on its own. Gateway assignment exists only on BidCos-RF: HmIP routes
// through its access points without a per-device assignment, and the wired
// buses have no radio gateways, so devices on any other interface answer
// [backends.ErrUnsupported] before a wire call is made.
func (a *DeviceAdminDomain) AssignRFInterface(ctx context.Context, address, interfaceAddress string, roaming bool) error {
	if a.registry == nil || a.writer == nil {
		return ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		if dev.Interface != hmenum.InterfaceBidCosRF {
			return fmt.Errorf("assign rf interface: interface %s: %w", dev.Interface, backends.ErrUnsupported)
		}
		backend, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
		if !ok {
			return fmt.Errorf("%w: %s/%s", ErrNoDeviceBackend, u.Name(), dev.InterfaceID)
		}
		if err := backend.SetBidcosInterface(ctx, address, interfaceAddress, roaming); err != nil {
			return err
		}
		a.record(ctx, u.Name(), audit.ActionDeviceRFInterfaceAssign, address,
			"interface "+interfaceAddress+", roaming "+strconv.FormatBool(roaming))
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}

// InterfaceDutyCycle returns the transmit duty cycle in percent (0..100)
// of the radio interface the device is paired to, read from the owning
// central's per-interface BidCos utilisation cache (populated by the
// periodic listBidcosInterfaces poll). The bool is false when the device
// is unknown, the central has no hub coordinator, the interface carries
// no BidCos gateway (HmIP), or the poll has not run yet. It performs no
// CCU round trip so the firmware-update handler can gate on it inline.
func (a *DeviceAdminDomain) InterfaceDutyCycle(ctx context.Context, address string) (int, bool) {
	if a.registry == nil {
		return 0, false
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		if u.Hub == nil {
			return 0, false
		}
		info, ok := u.Hub.BidcosInterface(dev.InterfaceID)
		if !ok || info.DutyCycle < 0 {
			return 0, false
		}
		return info.DutyCycle, true
	}
	return 0, false
}

// SetInstallMode opens a per-device pairing window via the backend's
// XML-RPC `setInstallMode` call, with the flavour taken from
// [installModeNormal] so this path and the broadcast path in
// install_mode.go cannot drift apart as written.
//
// The flavour does not reach the wire here. With an address the backend
// sends three arguments and the third is a string, which rfd reads as a
// whitelist serial and answers with INSTALL_DEVICE_WHITELIST; an integer
// third argument is accepted only in 0..2 and cannot name that mode at
// all (OpenCCU-Base src/rfd/XmlRpcMethods.cpp:618-650). So
// the constant keeps the two call sites aligned in the source, and
// TestBothInstallModePathsSendTheSameFlavour pins that alignment at the
// argument — not at the wire, where only the broadcast path carries it.
//
// Interfaces outside [hmenum.InterfacesSupportingInstallMode] answer
// [backends.ErrUnsupported] before a wire call is made — the same gate
// [WireInstallModeDPs] applies when it decides which interfaces get an
// install-mode data point at all. hmenum documents the set as a property of
// the backend setInstallMode call itself, so the per-device path is in scope
// for it: VirtualDevices aggregates groups and has no radio, and CUxD's
// backend answers ErrUnsupported after a pointless round trip. For a wired
// device the error also carries [hub.ErrPairingBySearch], which names the
// bus search.
func (a *DeviceAdminDomain) SetInstallMode(ctx context.Context, address string, durationSecs int) error {
	backend, dev, u, err := a.resolveWithDevice(ctx, address)
	if err != nil {
		return err
	}
	if err := hub.RequirePairingWindow(string(dev.Interface)); err != nil {
		return fmt.Errorf("%w: %w", err, backends.ErrUnsupported)
	}
	if !dev.Interface.SupportsInstallMode() {
		return fmt.Errorf("set install mode: interface %s: %w", dev.Interface, backends.ErrUnsupported)
	}
	if err := backend.SetInstallMode(ctx, true, durationSecs, installModeNormal, address); err != nil {
		return err
	}
	a.record(ctx, u.Name(), audit.ActionDeviceInstallMode, address, "targeted pairing window")
	return nil
}

// SetRooms replaces the device's room assignments via the central's
// hub-writer (Rega `set_device_rooms`).
func (a *DeviceAdminDomain) SetRooms(
	ctx context.Context, address string, rooms []string,
) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		if u.HubModel == nil {
			return fmt.Errorf("%w: hub not wired for %s", ErrNoDeviceBackend, u.Name())
		}
		if err := u.HubModel.SetDeviceRoomsRemote(ctx, address, rooms); err != nil {
			return err
		}
		dev.SetRooms(rooms)
		u.PublishDeviceMetadataChanged(dev)
		a.record(ctx, u.Name(), audit.ActionDeviceAssignment, address, fmt.Sprintf("rooms=%v", rooms))
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}

// SetFunctions replaces the device's function (Gewerk) assignments
// via the central's hub-writer (Rega `set_device_functions`).
func (a *DeviceAdminDomain) SetFunctions(
	ctx context.Context, address string, functions []string,
) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		if u.HubModel == nil {
			return fmt.Errorf("%w: hub not wired for %s", ErrNoDeviceBackend, u.Name())
		}
		if err := u.HubModel.SetDeviceFunctionsRemote(ctx, address, functions); err != nil {
			return err
		}
		dev.SetFunctions(functions)
		u.PublishDeviceMetadataChanged(dev)
		a.record(ctx, u.Name(), audit.ActionDeviceAssignment, address, fmt.Sprintf("functions=%v", functions))
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}

// SetChannelRooms replaces a single channel's room assignments via the
// central's hub-writer. The Rega script resolves channel addresses the
// same way it resolves device addresses, so the write reuses the
// device-level set_device_rooms path with the channel address. The live
// model is stamped eagerly: the channel gets the new set verbatim and
// the parent device's Rooms are recomputed as the union over all
// channels; device-direct assignments reappear with the next periodic
// assignment refresh.
func (a *DeviceAdminDomain) SetChannelRooms(
	ctx context.Context, deviceAddr string, channelNo int, rooms []string,
) error {
	return a.setChannelAssignment(ctx, deviceAddr, channelNo, fmt.Sprintf("rooms=%v", rooms),
		func(ctx context.Context, u *central.Unit, channelAddress string) error {
			return u.HubModel.SetDeviceRoomsRemote(ctx, channelAddress, rooms)
		},
		func(dev *device.Device, ch *device.Channel) {
			ch.SetRooms(rooms)
			dev.SetRooms(unionChannelAssignments(dev, func(c *device.Channel) []string { return c.Rooms() }))
		})
}

// SetChannelFunctions replaces a single channel's function (Gewerk)
// assignments, mirroring [DeviceAdminDomain.SetChannelRooms].
func (a *DeviceAdminDomain) SetChannelFunctions(
	ctx context.Context, deviceAddr string, channelNo int, functions []string,
) error {
	return a.setChannelAssignment(ctx, deviceAddr, channelNo, fmt.Sprintf("functions=%v", functions),
		func(ctx context.Context, u *central.Unit, channelAddress string) error {
			return u.HubModel.SetDeviceFunctionsRemote(ctx, channelAddress, functions)
		},
		func(dev *device.Device, ch *device.Channel) {
			ch.SetFunctions(functions)
			dev.SetFunctions(unionChannelAssignments(dev, func(c *device.Channel) []string { return c.Functions() }))
		})
}

// setChannelAssignment locates the owning central + channel, dispatches
// the CCU write and, on success, stamps the live model so reads stay
// coherent until the next periodic assignment refresh reconciles with
// the CCU. note is what the audit entry says was assigned.
func (a *DeviceAdminDomain) setChannelAssignment(
	ctx context.Context, deviceAddr string, channelNo int, note string,
	write func(ctx context.Context, u *central.Unit, channelAddress string) error,
	stamp func(dev *device.Device, ch *device.Channel),
) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	channelAddress := deviceAddr + ":" + strconv.Itoa(channelNo)
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(deviceAddr)
		if !ok {
			continue
		}
		ch := dev.Channel(channelAddress)
		if ch == nil {
			return fmt.Errorf("%w: %s", interfaces.ErrChannelNotFound, channelAddress)
		}
		if u.HubModel == nil {
			return fmt.Errorf("%w: hub not wired for %s", ErrNoDeviceBackend, u.Name())
		}
		if err := write(ctx, u, channelAddress); err != nil {
			return err
		}
		stamp(dev, ch)
		u.PublishDeviceMetadataChanged(dev)
		a.record(ctx, u.Name(), audit.ActionDeviceAssignment, channelAddress, note)
		return nil
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, deviceAddr)
}

// unionChannelAssignments collects the sorted union of a per-channel
// assignment slice across every channel of the device.
func unionChannelAssignments(dev *device.Device, pick func(*device.Channel) []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, ch := range dev.Channels() {
		for _, name := range pick(ch) {
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// SetTaxonomyPaths replaces the nodes of enum an address — a device or a
// "<device>:<no>" channel — is directly assigned to with the nodes at
// paths (full references, "room/eg/kueche"). Unlike an assignment by name
// it can name one of two nodes that share a name. A system that assigns by
// reference (openccu-lite) takes the references as they are; on a flat
// system (a CCU) every name is unique, so the references resolve to names
// and take the name path, model stamp included.
func (a *DeviceAdminDomain) SetTaxonomyPaths(ctx context.Context, address, enum string, paths []string) error {
	if a.registry == nil {
		return ErrNoDeviceBackend
	}
	e := taxonomy.EnumID(enum)
	if e != taxonomy.EnumRoom && e != taxonomy.EnumFunction {
		return fmt.Errorf("%w: assignment by path supports rooms and functions, not %q", hmerr.ErrValidation, enum)
	}
	refs := make([]taxonomy.Ref, 0, len(paths))
	for _, p := range paths {
		r, err := taxonomy.ParseRef(p)
		if err != nil || r.Enum != e {
			return fmt.Errorf("%w: %q is not a %s path", hmerr.ErrValidation, p, enum)
		}
		refs = append(refs, r)
	}
	devAddr := hmtypes.DeviceAddress(address)
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(devAddr)
		if !ok {
			continue
		}
		if u.HubModel == nil {
			return fmt.Errorf("%w: hub not wired for %s", ErrNoDeviceBackend, u.Name())
		}
		if handled, err := u.HubModel.SetTaxonomyRefsRemote(ctx, address, e, refs); handled {
			if err != nil {
				return err
			}
			a.record(ctx, u.Name(), audit.ActionDeviceAssignment, address, fmt.Sprintf("%ss=%v", enum, paths))
			return nil
		}
		// The name path below records the assignment.
		names, err := flatNames(u, refs)
		if err != nil {
			return err
		}
		if address == devAddr {
			if e == taxonomy.EnumRoom {
				return a.SetRooms(ctx, address, names)
			}
			return a.SetFunctions(ctx, address, names)
		}
		ch := dev.Channel(address)
		if ch == nil {
			return fmt.Errorf("%w: %s", interfaces.ErrChannelNotFound, address)
		}
		if e == taxonomy.EnumRoom {
			return a.SetChannelRooms(ctx, devAddr, ch.Number, names)
		}
		return a.SetChannelFunctions(ctx, devAddr, ch.Number, names)
	}
	return fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, devAddr)
}

// flatNames resolves references to the display names a flat system's
// assignment scripts are keyed by.
func flatNames(u *central.Unit, refs []taxonomy.Ref) ([]string, error) {
	var tax *taxonomy.Taxonomy
	if u.DeviceDetails != nil {
		tax = u.DeviceDetails.Taxonomy()
	}
	names := make([]string, 0, len(refs))
	for _, r := range refs {
		n, ok := tax.Node(r)
		if !ok {
			return nil, fmt.Errorf("%w: no node %s", hmerr.ErrValidation, r)
		}
		names = append(names, n.Name)
	}
	return names, nil
}
