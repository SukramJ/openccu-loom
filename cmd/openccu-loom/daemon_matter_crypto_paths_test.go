// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/store/visibility"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestApplyVisibilityUnIgnore_WithDevices_TouchesDevices exercises the
// device-mark loop of applyVisibilityUnIgnore by putting a
// device into the central's ModelRegistry before calling applyVisibilityUnIgnore.
func TestApplyVisibilityUnIgnore_WithDevices_TouchesDevices(t *testing.T) {
	t.Parallel()
	store := buildVisibilityStore(t)
	visReg := visibility.NewRegistry()
	reg := buildTestRegistry(t, "ccu-01")
	logger := slog.New(slog.DiscardHandler)
	cfg := config.Default()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-01"}}

	// Put a device in the ModelRegistry.
	cu, ok := reg.Get("ccu-01")
	if !ok {
		t.Fatal("ccu-01 not registered")
	}
	dev := device.New(device.Config{
		Address:     "APPLYDEV001",
		InterfaceID: "HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
		Model:       "HmIP-PSM",
	})
	cu.ModelRegistry.Put(dev)

	ctx := context.Background()
	if err := store.Replace(ctx, "ccu-01", []string{"ACTIVE"}, "test"); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	n := applyVisibilityUnIgnore(ctx, cfg, reg, store, visReg, logger)
	if n != 1 {
		t.Errorf("expected 1 central with patterns, got %d", n)
	}
}

// TestVisibilityAdapter_UnIgnoreCandidates_KnownCentral_ZeroIfNoDevices
// exercises the query-facade path of visibilityAdapter.UnIgnoreCandidates —
// "ccu-01" exists and QueryFacade is non-nil, but there are no devices
// so GetUnIgnoreCandidates returns an empty slice.
func TestVisibilityAdapter_UnIgnoreCandidates_KnownCentral_ZeroIfNoDevices(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-01")
	a := newVisibilityAdapter(visibility.NewRegistry(), nil, reg)
	candidates := a.UnIgnoreCandidates("ccu-01", hmenum.ParamsetKeyMaster)
	if len(candidates) != 0 {
		t.Errorf("candidates = %v, want none without devices", candidates)
	}
}
