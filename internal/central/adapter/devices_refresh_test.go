// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"errors"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// refreshBackend answers listDevices with a fixed inventory.
type refreshBackend struct {
	paramsetFakeOps
	descs []hmproto.DeviceDescription
	err   error
}

func (b *refreshBackend) ListDevices(context.Context) ([]hmproto.DeviceDescription, error) {
	return b.descs, b.err
}

// TestRefreshDevicesBringsMissingDevicesIn drives a refresh over two
// interfaces, one of which has no device in the model yet and one of which
// fails: a device the daemon missed reaches the model, one held back for the
// operator does not, and the failure is reported without stopping the rest.
func TestRefreshDevicesBringsMissingDevicesIn(t *testing.T) {
	t.Parallel()
	const name = "ccu-refresh"
	hmip := WireInterfaceID(name, hmenum.InterfaceHmIPRF)
	bidcos := WireInterfaceID(name, hmenum.InterfaceBidCosRF)

	c, err := central.New(central.Config{Name: name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("Register: %v", err)
	}
	for id, iface := range map[string]hmenum.Interface{hmip: hmenum.InterfaceHmIPRF, bidcos: hmenum.InterfaceBidCosRF} {
		if err := c.Clients.Register(&coordinators.ClientEntry{InterfaceID: id, Interface: iface}); err != nil {
			t.Fatalf("Register %s: %v", id, err)
		}
	}

	held := hmproto.DeviceDescription{Address: "HELD000001", Type: "HmIP-PS"}
	missed := hmproto.DeviceDescription{Address: "MISSED0001", Type: "HmIP-PS"}
	c.Devices.StoreDelayedDeviceDescriptions(t.Context(), hmtypes.ParseWireInterfaceID(hmip), []hmproto.DeviceDescription{held})
	c.SetDeviceIngestFn(func(_ context.Context, interfaceID string, descs []hmproto.DeviceDescription) error {
		for i := range descs {
			c.ModelRegistry.Put(device.New(device.Config{
				InterfaceID: interfaceID, Interface: hmenum.InterfaceHmIPRF, Address: descs[i].Address, Model: descs[i].Type,
			}))
		}
		return nil
	})

	down := errors.New("interface down")
	w := client.NewValueWriter()
	w.Register(name, hmtypes.ParseWireInterfaceID(hmip), &refreshBackend{descs: []hmproto.DeviceDescription{held, missed}})
	w.Register(name, hmtypes.ParseWireInterfaceID(bidcos), &refreshBackend{err: down})

	if err := NewDevicesAdapter(reg).WithWriter(w).RefreshDevices(t.Context()); !errors.Is(err, down) {
		t.Errorf("RefreshDevices = %v, want the failing interface reported", err)
	}
	if _, ok := c.ModelRegistry.Get(missed.Address); !ok {
		t.Error("the device missing from the model was not brought in")
	}
	if _, ok := c.ModelRegistry.Get(held.Address); ok {
		t.Error("a device waiting for the operator's acceptance was brought in")
	}
}
