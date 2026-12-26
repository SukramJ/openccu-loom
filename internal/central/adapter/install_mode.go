// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	clientpkg "github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// installModeNormal is the mode number for ordinary teach-in, as rfd counts the
// modes (../OpenCCU-Base/src/rfd/RFManager.h:29-33). It governs the
// address-less broadcast below. The per-device path sends an address instead,
// and rfd then admits only the device with that serial and takes no mode number
// (../OpenCCU-Base/src/rfd/XmlRpcMethods.cpp:636-638).
//
// Mode 2 is deliberately not exposed. It teaches a device in by overwriting its
// configuration with the defaults, and it removes the links the device already
// has (../OpenCCU-Base/src/rfd/RFDevice.cpp:385-405), so it must not be offered
// as a harmless way to prepare a device for pairing.
const installModeNormal = 1

// installModeWriter resolves the per-interface backend at call time and
// issues the CCU setInstallMode against it. It satisfies
// [hub.InstallModeWriter] (broadcast pairing on a radio) and
// [hub.DeviceInstallModeWriter] (pairing scoped to a single device).
//
// Resolution is lazy — the backend is looked up per call via the
// [clientpkg.ValueWriter], mirroring [DeviceAdminDomain.resolve]. That
// avoids any ordering dependency on interface-client registration at
// wiring time.
type installModeWriter struct {
	unit   *central.Unit
	writer *clientpkg.ValueWriter
}

// backend resolves the interface's backend from the ValueWriter
// registry. The registry is keyed by the canonical central-prefixed
// wire ID (the writer.Register call in ccu_wiring.go uses
// [WireInterfaceID]), while the install-mode DPs carry the bare
// interface type for the operator surfaces — translate here, or every
// install-mode write misses the registry and fails.
func (w *installModeWriter) backend(interfaceID string) (backends.Operations, error) {
	wireID := hmtypes.NewWireInterfaceID(w.unit.Name(), hmenum.Interface(interfaceID))
	b, ok := w.writer.Backend(w.unit.Name(), wireID)
	if !ok {
		return nil, fmt.Errorf("install-mode: no backend for %s/%s", w.unit.Name(), wireID)
	}
	return b, nil
}

// SetInstallMode opens (enabled) or closes install mode on interfaceID by
// broadcasting to the interface's backend (no device filter).
func (w *installModeWriter) SetInstallMode(ctx context.Context, interfaceID string, enabled bool, duration time.Duration) error {
	b, err := w.backend(interfaceID)
	if err != nil {
		return err
	}
	return b.SetInstallMode(ctx, enabled, int(duration.Seconds()), installModeNormal, "")
}

// SetInstallModeForDevice opens install mode on interfaceID scoped to a
// single device address (targeted teach-in / re-pairing by serial).
func (w *installModeWriter) SetInstallModeForDevice(ctx context.Context, interfaceID string, duration time.Duration, deviceAddress string) error {
	b, err := w.backend(interfaceID)
	if err != nil {
		return err
	}
	return b.SetInstallMode(ctx, true, int(duration.Seconds()), installModeNormal, deviceAddress)
}

// SetInstallModeLocal opens the keyserver-less HmIP LOCAL pairing
// window (SGTIN + device-key whitelist) on interfaceID's backend.
// Backends without the capability answer [backends.ErrUnsupported].
func (w *installModeWriter) SetInstallModeLocal(ctx context.Context, interfaceID string, duration time.Duration, sgtin, keyHex string) error {
	b, err := w.backend(interfaceID)
	if err != nil {
		return err
	}
	return b.SetInstallModeLocal(ctx, int(duration.Seconds()), sgtin, keyHex)
}

// WireInstallModeDPs registers one install-mode data point per
// pairing-capable radio interface on unit's hub model. install mode on the
// CCU is always per-interface (there is no CCU-wide toggle), so each
// pairing-capable interface gets its own data point; the SPA and REST
// surface them via GET/POST /install-mode/interfaces.
//
// Call this after the bring-up has registered the interface clients, for
// the same late-binding reason as [WireSysvarCreator]: the writer resolves
// each backend lazily, but the interface set is read from the registered
// clients here. Nil arguments are safe (no-op).
func WireInstallModeDPs(unit *central.Unit, writer *clientpkg.ValueWriter) {
	if unit == nil || unit.HubModel == nil || unit.Clients == nil || writer == nil {
		return
	}
	w := &installModeWriter{unit: unit, writer: writer}
	for _, entry := range unit.Clients.List() {
		if entry.Client == nil {
			continue
		}
		iface := entry.Client.Interface()
		if !iface.SupportsInstallMode() {
			continue
		}
		unit.HubModel.PutInstallMode(hub.NewInstallMode(string(iface), w))
	}
}
