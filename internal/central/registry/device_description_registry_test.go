// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package registry

import (
	"sync"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

func TestDeviceDescriptionRegistryPutGet(t *testing.T) {
	r := NewDeviceDescriptionRegistry()
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "ABC"})
	d, ok := r.Get(wireHmIPRF, "ABC")
	if !ok || d.Address != "ABC" {
		t.Fatalf("Get returned %+v ok=%v", d, ok)
	}
	if !r.Delete(wireHmIPRF, "ABC") {
		t.Fatal("Delete should report true for existing entry")
	}
	if r.Delete(wireHmIPRF, "ABC") {
		t.Fatal("Delete should report false for missing entry")
	}
}

func TestDeviceDescriptionRegistryAllFiltersByInterface(t *testing.T) {
	r := NewDeviceDescriptionRegistry()
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "X"})
	r.Put(wireBidCosRF, hmproto.DeviceDescription{Address: "Y"})
	all := r.All(wireHmIPRF)
	if len(all) != 1 || all[0].Address != "X" {
		t.Fatalf("All=%+v", all)
	}
}

func TestDeviceDescriptionRegistryLen(t *testing.T) {
	r := NewDeviceDescriptionRegistry()
	if r.Len() != 0 {
		t.Fatalf("expected Len=0, got %d", r.Len())
	}
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "D1"})
	r.Put(wireBidCosRF, hmproto.DeviceDescription{Address: "D2"})
	if r.Len() != 2 {
		t.Fatalf("expected Len=2, got %d", r.Len())
	}
}

func TestDeviceDescriptionRegistryGetMiss(t *testing.T) {
	r := NewDeviceDescriptionRegistry()
	_, ok := r.Get(wireHmIPRF, "NOPE")
	if ok {
		t.Fatal("expected Get to return ok=false for unknown address")
	}
}

func TestDeviceDescriptionRegistryAllEmpty(t *testing.T) {
	r := NewDeviceDescriptionRegistry()
	r.Put(wireBidCosRF, hmproto.DeviceDescription{Address: "Z"})
	all := r.All(wireHmIPRF) // different interface
	if len(all) != 0 {
		t.Fatalf("expected empty slice for non-matching interface, got %v", all)
	}
}

func TestDeviceDescriptionRegistryConcurrent(t *testing.T) {
	r := NewDeviceDescriptionRegistry()
	var wg sync.WaitGroup
	const n = 20
	for range n {
		wg.Go(func() {
			r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "shared"})
			_, _ = r.Get(wireHmIPRF, "shared")
			_ = r.All(wireHmIPRF)
			_ = r.Len()
		})
	}
	wg.Wait()
}

func TestDeviceDescriptionRegistryGetAddresses(t *testing.T) {
	t.Parallel()
	r := NewDeviceDescriptionRegistry()
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "A"})
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "B"})
	r.Put(wireBidCosRF, hmproto.DeviceDescription{Address: "C"})

	addrs := r.GetAddresses(wireHmIPRF)
	if len(addrs) != 2 {
		t.Fatalf("GetAddresses(HmIP-RF) len=%d want 2", len(addrs))
	}
	// all interfaces
	all := r.GetAddresses("")
	if len(all) != 3 {
		t.Fatalf("GetAddresses(\"\") len=%d want 3", len(all))
	}
}

func TestDeviceDescriptionRegistryGetDeviceWithChannels(t *testing.T) {
	t.Parallel()
	r := NewDeviceDescriptionRegistry()
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "DEV", Children: []string{"DEV:1", "DEV:2"}})
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "DEV:1", Parent: "DEV"})
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "DEV:2", Parent: "DEV"})

	m := r.GetDeviceWithChannels(wireHmIPRF, "DEV")
	if len(m) != 3 {
		t.Fatalf("GetDeviceWithChannels len=%d want 3 (device + 2 channels)", len(m))
	}
	if _, ok := m["DEV"]; !ok {
		t.Error("device entry must be in result")
	}
	if _, ok := m["DEV:1"]; !ok {
		t.Error("channel DEV:1 must be in result")
	}

	// unknown device
	m2 := r.GetDeviceWithChannels(wireHmIPRF, "UNKNOWN")
	if len(m2) != 0 {
		t.Fatal("unknown device must return empty map")
	}
}

func TestDeviceDescriptionRegistryGetInterfaceIDs(t *testing.T) {
	t.Parallel()
	r := NewDeviceDescriptionRegistry()
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "X"})
	r.Put(wireBidCosRF, hmproto.DeviceDescription{Address: "Y"})

	ids := r.GetInterfaceIDs()
	if len(ids) != 2 {
		t.Fatalf("GetInterfaceIDs len=%d want 2", len(ids))
	}
	seen := make(map[hmtypes.WireInterfaceID]bool)
	for _, id := range ids {
		seen[id] = true
	}
	if !seen[wireHmIPRF] || !seen[wireBidCosRF] {
		t.Error("expected both interfaces to be returned")
	}
}

func TestDeviceDescriptionRegistryGetModel(t *testing.T) {
	t.Parallel()
	r := NewDeviceDescriptionRegistry()
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "VCU001", Type: "HM-CC-RT-DN"})
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "VCU001:1", Parent: "VCU001", Type: "HM-CC-RT-DN"})

	model := r.GetModel("VCU001")
	if model != "HM-CC-RT-DN" {
		t.Fatalf("GetModel=%q want HM-CC-RT-DN", model)
	}
	// channel address must not be returned as model
	chModel := r.GetModel("VCU001:1")
	if chModel != "" {
		t.Fatalf("GetModel for channel=%q want empty string", chModel)
	}
	// unknown
	if r.GetModel("NONE") != "" {
		t.Fatal("GetModel for unknown address must return empty string")
	}
}

func TestDeviceDescriptionRegistryHasDeviceDescriptions(t *testing.T) {
	t.Parallel()
	r := NewDeviceDescriptionRegistry()
	if r.HasDeviceDescriptions(wireHmIPRF) {
		t.Fatal("HasDeviceDescriptions must return false for empty registry")
	}
	r.Put(wireHmIPRF, hmproto.DeviceDescription{Address: "Z"})
	if !r.HasDeviceDescriptions(wireHmIPRF) {
		t.Fatal("HasDeviceDescriptions must return true after Put")
	}
	if r.HasDeviceDescriptions(wireBidCosRF) {
		t.Fatal("HasDeviceDescriptions must return false for interface with no entries")
	}
}
