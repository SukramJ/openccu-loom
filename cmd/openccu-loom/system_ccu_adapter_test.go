// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestSystemCCUAdapterList_PopulatesReadinessFromUnit verifies that List
// stamps entry.Readiness from the registered unit's Readiness() view plus
// IsSouthboundReady, not from the config resolver — the readiness fields
// reflect live bring-up state, which the static config never carries.
func TestSystemCCUAdapterList_PopulatesReadinessFromUnit(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-alpha"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}

	unit.SetReadiness(hmenum.ReadinessLoadingDevices, 2, 4)

	a := newSystemCCUAdapter(reg, nil)
	entries := a.List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}

	got := entries[0].Readiness
	if got.Phase != string(hmenum.ReadinessLoadingDevices) {
		t.Errorf("Readiness.Phase = %q, want %q", got.Phase, hmenum.ReadinessLoadingDevices)
	}
	if got.Ready {
		t.Error("Readiness.Ready = true while phase is loading_devices, want false")
	}
	if got.InterfacesLoaded != 2 {
		t.Errorf("Readiness.InterfacesLoaded = %d, want 2", got.InterfacesLoaded)
	}
	if got.InterfacesTotal != 4 {
		t.Errorf("Readiness.InterfacesTotal = %d, want 4", got.InterfacesTotal)
	}
}

// TestSystemCCUAdapterList_ReadyMatchesSouthboundLatch verifies that once
// MarkSouthboundReady has latched the central ready, entry.Readiness.Ready
// reflects that latch even if the caller never explicitly stamped the
// "ready" phase via SetReadiness — Ready is sourced from
// IsSouthboundReady(), not from Readiness().Phase.
func TestSystemCCUAdapterList_ReadyMatchesSouthboundLatch(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-beta"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}

	unit.MarkSouthboundReady()

	a := newSystemCCUAdapter(reg, nil)
	entries := a.List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}
	if !entries[0].Readiness.Ready {
		t.Error("Readiness.Ready = false after MarkSouthboundReady, want true")
	}
}

// TestSystemCCUAdapterList_UnknownPhaseOnFreshUnit verifies that a freshly
// registered unit (no SetReadiness call yet) reports the normalized
// "unknown" phase rather than an empty string, so the SPA never has to
// special-case the zero value.
func TestSystemCCUAdapterList_UnknownPhaseOnFreshUnit(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-gamma"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}

	a := newSystemCCUAdapter(reg, nil)
	entries := a.List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}
	if got := entries[0].Readiness.Phase; got != string(hmenum.ReadinessUnknown) {
		t.Errorf("Readiness.Phase on a fresh unit = %q, want %q", got, hmenum.ReadinessUnknown)
	}
	if entries[0].Readiness.Ready {
		t.Error("Readiness.Ready = true on a fresh unit, want false")
	}
}

// TestSystemCCUAdapterList_NilRegistryReturnsNil verifies the documented
// nil-registry guard remains intact alongside the new readiness field.
func TestSystemCCUAdapterList_NilRegistryReturnsNil(t *testing.T) {
	t.Parallel()

	a := newSystemCCUAdapter(nil, nil)
	if got := a.List(context.Background()); got != nil {
		t.Errorf("List() with nil registry = %v, want nil", got)
	}
}

// TestSystemCCUAdapterList_ResolverStillPopulatesConfigFields verifies that,
// alongside the new readiness field, the pre-existing config-resolved fields
// (host, configured interfaces) still populate from the resolver.
func TestSystemCCUAdapterList_ResolverStillPopulatesConfigFields(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-delta"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}

	resolve := func(_ context.Context, name string) (config.CentralConfig, bool) {
		if name != "ccu-delta" {
			return config.CentralConfig{}, false
		}
		return config.CentralConfig{
			Name: name,
			Host: "10.0.0.5",
			Interfaces: []config.InterfaceSpec{
				{Name: "HmIP-RF"},
				{Name: "BidCos-RF"},
			},
		}, true
	}

	a := newSystemCCUAdapter(reg, resolve)
	entries := a.List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}
	got := entries[0]
	if got.Host != "10.0.0.5" {
		t.Errorf("Host = %q, want %q", got.Host, "10.0.0.5")
	}
	want := []string{"HmIP-RF", "BidCos-RF"}
	if len(got.ConfiguredInterfaces) != len(want) {
		t.Fatalf("ConfiguredInterfaces = %v, want %v", got.ConfiguredInterfaces, want)
	}
	for i, v := range want {
		if got.ConfiguredInterfaces[i] != v {
			t.Errorf("ConfiguredInterfaces[%d] = %q, want %q", i, got.ConfiguredInterfaces[i], v)
		}
	}
}

// TestSystemCCUAdapterList_MapsCCUReportedFacts verifies that List carries
// the CCU's own view northbound: the two security flags from SystemInfo and
// the interface list the CCU reports for itself. The CCU-reported list is
// independent of ConfiguredInterfaces — an interface present in one and not
// the other is exactly the mismatch the fleet view highlights.
func TestSystemCCUAdapterList_MapsCCUReportedFacts(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-echo"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}
	unit.SetSystemInformation(central.SystemInfo{
		Model:                "HmIP-CCU3",
		AuthEnabled:          true,
		HTTPSRedirectEnabled: true,
	})
	unit.SetCCUInterfaces([]central.CCUInterface{
		{Type: "HmIP-RF", Address: "HmIP-RF", Port: 2010, URL: "http://127.0.0.1:2010"},
		// Reported by the CCU but absent from the configured list below.
		{Type: "CUxD", Address: "CUxD", Port: 8701},
	})

	resolve := func(_ context.Context, name string) (config.CentralConfig, bool) {
		return config.CentralConfig{
			Name:       name,
			Host:       "10.0.0.9",
			Interfaces: []config.InterfaceSpec{{Name: "HmIP-RF"}},
		}, true
	}

	entries := newSystemCCUAdapter(reg, resolve).List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}
	got := entries[0]
	if !got.AuthEnabled {
		t.Error("AuthEnabled = false, want true")
	}
	if !got.HTTPSRedirectEnabled {
		t.Error("HTTPSRedirectEnabled = false, want true")
	}
	if len(got.CCUInterfaces) != 2 {
		t.Fatalf("CCUInterfaces = %+v, want 2 entries", got.CCUInterfaces)
	}
	if got.CCUInterfaces[0].Address != "HmIP-RF" || got.CCUInterfaces[0].Port != 2010 {
		t.Errorf("CCUInterfaces[0] = %+v", got.CCUInterfaces[0])
	}
	if got.CCUInterfaces[0].URL != "http://127.0.0.1:2010" {
		t.Errorf("CCUInterfaces[0].URL = %q", got.CCUInterfaces[0].URL)
	}
	if got.CCUInterfaces[1].Address != "CUxD" {
		t.Errorf("CCUInterfaces[1] = %+v, want the CUxD entry", got.CCUInterfaces[1])
	}
	// The configured list stays the daemon's own view — the CCU-reported
	// CUxD entry must not leak into it.
	if len(got.ConfiguredInterfaces) != 1 || got.ConfiguredInterfaces[0] != "HmIP-RF" {
		t.Errorf("ConfiguredInterfaces = %v, want [HmIP-RF]", got.ConfiguredInterfaces)
	}
}

// TestSystemCCUAdapterList_PositionPointersNilAtOrigin verifies that List
// leaves Longitude/Latitude nil — and the JSON encoding omits both keys —
// when SystemInfo holds the exact zero position. 0/0 is the zero value of
// an unresolved read, not a real place; reporting it as a coordinate would
// tell the operator their CCU sits off the coast of Africa.
func TestSystemCCUAdapterList_PositionPointersNilAtOrigin(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-golf"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}
	unit.SetSystemInformation(central.SystemInfo{Hostname: "ccu-golf.local"})

	entries := newSystemCCUAdapter(reg, nil).List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}
	got := entries[0]
	if got.Longitude != nil || got.Latitude != nil {
		t.Errorf("Longitude/Latitude = %v/%v, want both nil at 0/0", got.Longitude, got.Latitude)
	}

	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(raw), `"longitude"`) || strings.Contains(string(raw), `"latitude"`) {
		t.Errorf("JSON should omit longitude/latitude at 0/0, got %s", raw)
	}
}

// TestSystemCCUAdapterList_PositionPointersSetForRealCoordinate verifies
// that a genuine coordinate — including a negative one, so the sign is not
// mistaken for "unset" anywhere along the path — round-trips through both
// the pointer fields and the JSON encoding.
func TestSystemCCUAdapterList_PositionPointersSetForRealCoordinate(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-hotel"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}
	unit.SetSystemInformation(central.SystemInfo{Longitude: -70.5, Latitude: -33.25})

	entries := newSystemCCUAdapter(reg, nil).List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}
	got := entries[0]
	if got.Longitude == nil || *got.Longitude != -70.5 {
		t.Errorf("Longitude = %v, want -70.5", got.Longitude)
	}
	if got.Latitude == nil || *got.Latitude != -33.25 {
		t.Errorf("Latitude = %v, want -33.25", got.Latitude)
	}

	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"longitude":-70.5`) || !strings.Contains(string(raw), `"latitude":-33.25`) {
		t.Errorf("JSON should carry the real coordinates, got %s", raw)
	}
}

// TestSystemCCUAdapterList_OmitsCCUInterfacesBeforeFirstConnect pins that a
// central which has not completed a connect round emits no ccu_interfaces
// key at all (nil, not an empty array), so the SPA can tell "not discovered
// yet" from "the CCU reports no interfaces".
func TestSystemCCUAdapterList_OmitsCCUInterfacesBeforeFirstConnect(t *testing.T) {
	t.Parallel()

	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-foxtrot"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}

	entries := newSystemCCUAdapter(reg, nil).List(context.Background())
	if len(entries) != 1 {
		t.Fatalf("List() returned %d entries, want 1", len(entries))
	}
	if entries[0].CCUInterfaces != nil {
		t.Errorf("CCUInterfaces = %+v, want nil before the first connect", entries[0].CCUInterfaces)
	}
	if entries[0].AuthEnabled || entries[0].HTTPSRedirectEnabled {
		t.Error("security flags default to true, want false before the first connect")
	}
}

// TestSystemCCUReportsFeatures pins that /system/ccu carries the central's
// live feature set — every key, with the reason for an absent one — and
// derives recovery_mode_supported from it rather than from its own product
// heuristic.
func TestSystemCCUReportsFeatures(t *testing.T) {
	t.Parallel()
	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: "ccu-feat"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Register: %v", err)
	}
	a := newSystemCCUAdapter(reg, nil)

	// Before the first bring-up: every key present, none available.
	before := a.List(context.Background())[0]
	if len(before.Features) != len(hmenum.AllFeatures()) {
		t.Fatalf("features carries %d keys, want %d", len(before.Features), len(hmenum.AllFeatures()))
	}
	if s := before.Features[string(hmenum.FeatureHubSysvars)]; s.Available || s.Reason != string(hmenum.FeatureReasonNotReady) {
		t.Errorf("hub.sysvars before bring-up = %+v, want not_ready", s)
	}
	if before.RecoveryModeSupported || before.SystemType != "" {
		t.Errorf("before bring-up: recovery=%v system_type=%q, want false/empty", before.RecoveryModeSupported, before.SystemType)
	}

	unit.SetFeatures(central.NewFeatures(hmenum.SystemTypeOpenCCULite, hmenum.SystemVariantOpenCCULite, map[hmenum.Feature]central.FeatureState{
		hmenum.FeatureSystemRecoveryMode: {Available: true},
		hmenum.FeatureSystemReboot:       {Reason: hmenum.FeatureReasonMissingScope, Scope: "power"},
	}))
	after := a.List(context.Background())[0]
	if after.SystemType != "openccu-lite" {
		t.Errorf("system_type = %q, want openccu-lite", after.SystemType)
	}
	if !after.RecoveryModeSupported {
		t.Error("recovery_mode_supported does not follow the system.recovery_mode feature")
	}
	if s := after.Features[string(hmenum.FeatureSystemReboot)]; s.Available || s.Reason != "missing_scope" || s.Scope != "power" {
		t.Errorf("system.reboot = %+v, want missing_scope/power", s)
	}
	raw, err := json.Marshal(after)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"system.reboot":{"available":false,"reason":"missing_scope","scope":"power","delivery":"on_demand","unlock":[{"kind":"scope","value":"power"}]}`) {
		t.Errorf("wire shape of a refused feature is wrong: %s", raw)
	}
}

// TestFeatureStatesCarryTheReasonDetail pins that GET /system/ccu renders
// the detail of a reason: the missing scope, and the add-on that does
// not run.
func TestFeatureStatesCarryTheReasonDetail(t *testing.T) {
	t.Parallel()
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	unit.SetFeatures(central.NewFeatures(hmenum.SystemTypeOpenCCULite, hmenum.SystemVariantOpenCCULite, map[hmenum.Feature]central.FeatureState{
		hmenum.FeatureHubPrograms:  {Reason: hmenum.FeatureReasonAddonNotRunning, Addon: "Logic"},
		hmenum.FeatureSystemReboot: {Reason: hmenum.FeatureReasonMissingScope, Scope: "power"},
	}))
	_, reports := unit.FeatureReports()
	states := handlers.CentralFeatureStates(reports)
	if got := states[string(hmenum.FeatureHubPrograms)]; got.Reason != "addon_not_running" || got.Addon != "Logic" {
		t.Errorf("hub.programs = %+v, want addon_not_running with addon Logic", got)
	}
	if got := states[string(hmenum.FeatureSystemReboot)]; got.Reason != "missing_scope" || got.Scope != "power" {
		t.Errorf("system.reboot = %+v, want missing_scope power", got)
	}
}
