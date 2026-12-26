// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// ReplaceCandidates lists the already-paired devices the new (inbox)
// device at newAddress may replace. It queries every replace-capable
// interface of the resolved central via `listReplaceableDevices`,
// tolerating per-interface faults (a wrong-interface serial faults on
// the interfaces that do not own it), keeps only device rows the daemon
// already models, and flags whether each candidate's model matches the
// new device's (an exact swap vs. a compatible cross-type one).
func (a *DeviceAdminDomain) ReplaceCandidates(ctx context.Context, centralName, newAddress string) ([]hmapi.ReplaceCandidate, error) {
	unit, err := a.resolveReplaceCentral(ctx, centralName)
	if err != nil {
		return nil, err
	}
	newModel := a.inboxModelOf(unit, newAddress)

	var out []hmapi.ReplaceCandidate
	for _, entry := range a.replaceInterfaces(unit) {
		// The ValueWriter registry is keyed by the canonical wire id
		// (`<central>-<iface>`); the bare interface only ever reaches the
		// operator-facing DTO. Resolving with the bare form misses every
		// entry and silently yields an empty candidate list.
		backend, ok := a.writer.Backend(unit.Name(), hmtypes.ParseWireInterfaceID(entry.InterfaceID))
		if !ok {
			slog.Default().Debug("device_replace.no_backend",
				slog.String("central", unit.Name()),
				slog.String("interface", entry.InterfaceID))
			continue
		}
		descs, listErr := backend.ListReplaceableDevices(ctx, newAddress)
		if listErr != nil {
			// A serial belonging to another interface faults here; the
			// other interfaces still contribute their candidates.
			continue
		}
		for i := range descs {
			d := &descs[i]
			if !d.IsDevice() {
				continue
			}
			dev, known := unit.ModelRegistry.Get(d.Address)
			if !known {
				// Only surface devices the daemon already models. The CCU
				// WebUI filters by its own ready-config mark at this point
				// (OpenCCU-Base/src/webui, ic_seldevice.cgi:631-632); being in
				// the model stands in for it here.
				continue
			}
			out = append(out, hmapi.ReplaceCandidate{
				Address:      d.Address,
				Name:         dev.Name(),
				Model:        d.Type,
				Interface:    string(entry.Client.Interface()),
				Central:      unit.Name(),
				ModelMatches: newModel != "" && d.Type == newModel,
			})
		}
	}
	return out, nil
}

// ReplaceDevice swaps the paired oldAddress for the new device at
// newAddress. Carrying links, teams, names and programs over to the new
// device is the CCU's part; this method does not check it, and that ReGa
// keeps the object's ise-ID is unverified. The old device's model
// caches are then evicted and the replacement re-ingested eagerly so
// the SPA updates without waiting for the CCU's replaceDevice callback
// (which dedups when it arrives).
func (a *DeviceAdminDomain) ReplaceDevice(ctx context.Context, centralName, oldAddress, newAddress string) error {
	unit, err := a.resolveReplaceCentral(ctx, centralName)
	if err != nil {
		return err
	}
	dev, ok := unit.ModelRegistry.Get(oldAddress)
	if !ok {
		return fmt.Errorf("%w: old device %s", interfaces.ErrDeviceNotFound, oldAddress)
	}
	if !dev.Interface.SupportsReplace() {
		return fmt.Errorf("replace device: interface %s: %w", dev.Interface, backends.ErrUnsupported)
	}
	backend, ok := a.writer.Backend(unit.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
	if !ok {
		return fmt.Errorf("%w: %s/%s", ErrNoDeviceBackend, unit.Name(), dev.InterfaceID)
	}
	if err := backend.ReplaceDevice(ctx, oldAddress, newAddress); err != nil {
		return err
	}
	if unit.Devices != nil {
		fetcher := &callbackDescFetcher{ops: backend}
		// The coordinator resolves the old device and its descriptions from
		// the registries, which are keyed by the canonical wire id — the bare
		// interface finds nothing and turns the eager refresh into a
		// permanent "old device not found".
		if rerr := unit.Devices.ReplaceDevice(ctx, fetcher, hmtypes.ParseWireInterfaceID(dev.InterfaceID), oldAddress, newAddress); rerr != nil {
			// The CCU swap already happened and is irreversible; the eager
			// model refresh is best-effort. The CCU's own replaceDevice
			// callback reconciles the model authoritatively (and treats the
			// same error as non-fatal — see CallbackHandlers.ReplaceDevice),
			// and it can even win the race and evict the old device before
			// this runs, so a "old device not found" or a transient
			// post-swap ListDevices error here must NOT surface the
			// already-committed swap as a failure. Log and report success.
			slog.Default().Warn("device_replace.eager_refresh_failed",
				slog.String("central", unit.Name()),
				slog.String("interface", string(dev.Interface)),
				slog.String("old", oldAddress),
				slog.String("new", newAddress),
				slog.String("err", rerr.Error()))
		}
	}
	a.record(ctx, unit.Name(), audit.ActionDeviceReplace, oldAddress, "replaced by "+newAddress)
	return nil
}

// resolveReplaceCentral resolves the owning central: an explicit name,
// else the sole central the request may consult (see [requestUnits]), else an
// ambiguity error.
func (a *DeviceAdminDomain) resolveReplaceCentral(ctx context.Context, centralName string) (*central.Unit, error) {
	if a.registry == nil || a.writer == nil {
		return nil, ErrNoDeviceBackend
	}
	if centralName != "" {
		u, ok := a.registry.Get(centralName)
		if !ok {
			return nil, fmt.Errorf("%w: %s", hmerr.ErrUnknownCentral, centralName)
		}
		return u, nil
	}
	units := requestUnits(ctx, a.registry)
	if len(units) == 1 {
		return units[0], nil
	}
	return nil, fmt.Errorf("%w: central name required (%d configured)", hmerr.ErrUnknownCentral, len(units))
}

// replaceInterfaces returns the client entries of the replace-capable
// interfaces the unit has a client for (rfd / hs485d). The whole entry is
// returned rather than the bare interface so the caller never has to
// reconstruct the wire id: [coordinators.ClientEntry] carries both
// identifier spaces (`InterfaceID` = wire, `Interface` = bare), and
// conflating them is what silently empties the candidate list.
func (a *DeviceAdminDomain) replaceInterfaces(unit *central.Unit) []*coordinators.ClientEntry {
	if unit.Clients == nil {
		return nil
	}
	var out []*coordinators.ClientEntry
	for _, entry := range unit.Clients.List() {
		if entry.Client == nil {
			continue
		}
		if entry.Client.Interface().SupportsReplace() {
			out = append(out, entry)
		}
	}
	return out
}

// inboxModelOf returns the model string of the new device as seen in the
// hub inbox, or "" when it is not (yet) in the inbox. Used only to flag
// exact-model candidates.
func (a *DeviceAdminDomain) inboxModelOf(unit *central.Unit, newAddress string) string {
	if unit.HubModel == nil || unit.HubModel.Inbox == nil {
		return ""
	}
	inbox := unit.HubModel.Inbox.List()
	for i := range inbox {
		if inbox[i].Address == newAddress {
			return inbox[i].Model
		}
	}
	return ""
}
