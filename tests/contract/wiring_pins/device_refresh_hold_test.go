// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"strings"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestDeviceReloadKeepsTheNewDeviceHold pins, on a central brought up by
// WireCentrals with the default behaviour, that the hold on new devices also
// governs the reload of the device list. A device whose announcement got lost
// is in neither the model nor the queue; the reload must ask about it, not
// build it.
func TestDeviceReloadKeepsTheNewDeviceHold(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	writer := client.NewValueWriter()
	unit, stop := startLiteCentralDeps(t, fake, litefake.DefaultToken, config.CentralBehavior{}, adapter.WireDeps{Writer: writer})
	t.Cleanup(stop)
	waitLiteReady(t, unit)
	fleet := len(unit.ModelRegistry.List())

	if err := fake.V().InterfaceRPC("HmIP-RF").AddDevices(t.Context(), []string{"HmIP-PS"}); err != nil {
		t.Fatalf("AddDevices: %v", err)
	}
	waitFor(t, 20*time.Second, "the new device in the queue", func() bool { return len(unit.Devices.PendingDevices()) == 1 })
	lost := unit.Devices.PendingDevices()[0]
	if len(unit.Devices.TakeDelayedDeviceDescriptions(t.Context(), lost.Interface, lost.Address)) == 0 {
		t.Fatal("the queue entry carried no descriptions")
	}

	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := adapter.NewDevicesAdapter(reg).WithWriter(writer).RefreshDevices(t.Context()); err != nil {
		t.Fatalf("RefreshDevices: %v", err)
	}
	if pending := unit.Devices.PendingDevices(); len(pending) != 1 || !strings.EqualFold(pending[0].Address, lost.Address) {
		t.Errorf("queue after the reload = %+v, want %s alone", pending, lost.Address)
	}
	if got := len(unit.ModelRegistry.List()); got != fleet {
		t.Errorf("the model holds %d devices after the reload, want %d", got, fleet)
	}
}
