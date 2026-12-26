// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/registry"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// listingOps is a backend whose device listing is the only call a
// reconnect prune makes; every other method would panic on the nil
// embedded interface, which keeps the test honest about what it reaches.
type listingOps struct {
	backends.Operations
	descs []hmproto.DeviceDescription
}

func (l listingOps) ListDevices(context.Context) ([]hmproto.DeviceDescription, error) {
	return l.descs, nil
}

// pruneFixture builds a generation whose registries hold the given device
// addresses on HmIP-RF, the way an ingest leaves them, and an interface
// whose backend lists listed.
func pruneFixture(t *testing.T, held []string, listed []hmproto.DeviceDescription) (*ccuGeneration, *ccuInterface, *bytes.Buffer) {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	wireID := WireInterfaceID("ccu-01", hmenum.InterfaceHmIPRF)
	iface := hmtypes.ParseWireInterfaceID(wireID)
	for _, addr := range held {
		dev := device.New(device.Config{
			InterfaceID: wireID,
			Interface:   hmenum.InterfaceHmIPRF,
			Address:     addr,
			Model:       "HmIP-STH",
		})
		c.ModelRegistry.Put(dev)
		c.DeviceRegistry.Put(registry.DeviceEntry{Interface: iface, Address: addr, Model: "HmIP-STH"})
		c.DescRegistry.Put(iface, hmproto.DeviceDescription{Address: addr, Type: "HmIP-STH"})
	}
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	g := &ccuGeneration{
		cc:       config.CentralConfig{Name: "ccu-01"},
		unit:     c,
		handlers: NewCallbackHandlers(c, nil),
		logger:   logger,
	}
	ci := &ccuInterface{iface: hmenum.InterfaceHmIPRF, wireID: wireID, backend: listingOps{descs: listed}}
	return g, ci, logs
}

// TestPruneUnlistedDeletesWhatTheSystemNoLongerLists pins the read-back
// after a reconnect: a device this process holds that the interface's
// listing no longer carries is deleted from the model and the registries,
// and a device the listing still carries stays.
func TestPruneUnlistedDeletesWhatTheSystemNoLongerLists(t *testing.T) {
	t.Parallel()
	g, ci, _ := pruneFixture(t, []string{"DEVKEEP0001", "DEVGONE0001"}, []hmproto.DeviceDescription{
		{Address: "DEVKEEP0001", Type: "HmIP-STH", Children: []string{"DEVKEEP0001:1"}},
		{Address: "DEVKEEP0001:1", Parent: "DEVKEEP0001", Type: "WEATHER_TRANSMITTER"},
	})

	if err := g.pruneUnlisted(t.Context(), ci); err != nil {
		t.Fatalf("pruneUnlisted: %v", err)
	}

	wire := hmtypes.ParseWireInterfaceID(ci.wireID)
	held := g.unit.DeviceRegistry.Addresses(wire)
	if len(held) != 1 || held[0] != "DEVKEEP0001" {
		t.Errorf("device registry = %v, want only DEVKEEP0001: the unlisted device was not deleted", held)
	}
	if _, ok := g.unit.ModelRegistry.Get("DEVGONE0001"); ok {
		t.Error("DEVGONE0001 is still in the model after the system stopped listing it")
	}
	if _, ok := g.unit.ModelRegistry.Get("DEVKEEP0001"); !ok {
		t.Error("DEVKEEP0001 left the model although the system still lists it")
	}
}

// TestPruneUnlistedKeepsEverythingOnAnEmptyListing pins the guard against
// a half-loaded system: an interface that lists nothing while this process
// holds devices is taken as not loaded yet, so nothing is deleted and the
// operator is told why.
func TestPruneUnlistedKeepsEverythingOnAnEmptyListing(t *testing.T) {
	t.Parallel()
	g, ci, logs := pruneFixture(t, []string{"DEVKEEP0001"}, nil)

	if err := g.pruneUnlisted(t.Context(), ci); err != nil {
		t.Fatalf("pruneUnlisted: %v", err)
	}

	wire := hmtypes.ParseWireInterfaceID(ci.wireID)
	if held := g.unit.DeviceRegistry.Addresses(wire); len(held) != 1 {
		t.Errorf("device registry = %v, want DEVKEEP0001 kept on an empty listing", held)
	}
	if _, ok := g.unit.ModelRegistry.Get("DEVKEEP0001"); !ok {
		t.Error("DEVKEEP0001 left the model on an empty listing")
	}
	if !strings.Contains(logs.String(), "wire.reconnect.empty_listing") {
		t.Errorf("no wire.reconnect.empty_listing warning logged; log = %s", logs.String())
	}
}
