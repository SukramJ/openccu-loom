// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	matterstore "thingfabric.dev/go-fabric/store"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/store/visibility"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
)

// TestDaemonServeWithReload_NonExistentConfig_ReturnsError exercises the
// `return err` path in daemonServeWithReload when NewWatcher fails because
// the config file does not exist.
func TestDaemonServeWithReload_NonExistentConfig_ReturnsError(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	// A non-existent YAML file → NewWatcher calls LoadWithEnv which calls Load
	// which fails → daemonServeWithReload returns error immediately.
	err := daemonServeWithReload(
		context.Background(),
		cfg,
		"/tmp/openccu-loom_no_such_file_999.yaml",
		io.Discard,
		io.Discard,
	)
	if err == nil {
		t.Fatal("expected error from daemonServeWithReload with missing config, got nil")
	}
}

// TestVisibilityAdapter_LoadUnIgnore_ClosedDB_PatternsError exercises the
// `return 0, nil, fmt.Errorf("read patterns for %s: %w", name, err)` path
// of visibilityAdapter.LoadUnIgnore. We close the underlying DB after
// building the store so the Patterns call fails.
func TestVisibilityAdapter_LoadUnIgnore_ClosedDB_PatternsError(t *testing.T) {
	t.Parallel()
	db := openMigratedTestDB(t, "vis_closed.db")
	store := sqlitestore.NewVisibilityUnIgnoreStore(db)
	// Close the DB so subsequent Patterns calls fail.
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}

	visReg := visibility.NewRegistry()
	reg := buildTestRegistry(t, "ccu-01")
	a := newVisibilityAdapter(visReg, store, reg)

	_, _, loadErr := a.LoadUnIgnore("ccu-01", nil)
	if loadErr == nil {
		t.Fatal("expected error from LoadUnIgnore with closed DB, got nil")
	}
}

// TestWireVisibilityUnIgnoreStore_FileAsDataDir_ReturnsNil uses a regular file
// as the DataDir so filepath.Join(dataDir, "openccu-loom.db") fails to open.
func TestWireVisibilityUnIgnoreStore_FileAsDataDir_ReturnsNil(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	fileAsDir := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(fileAsDir, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cfg := config.Default()
	cfg.DataDir = fileAsDir // file, not directory → DB open fails

	logger := slog.New(slog.DiscardHandler)
	gooseMigrateMu.Lock()
	got := wireVisibilityUnIgnoreStore(cfg, logger)
	gooseMigrateMu.Unlock()
	// Expected nil — wireVisibilityUnIgnoreStore logs a warning and goes on without a store.
	if got != nil {
		t.Errorf("expected nil store when DataDir is a regular file, got %v", got)
	}
}

// TestApplyVisibilityUnIgnore_ClosedDB_SeedAndPatternsErrors exercises the
// `logger.Warn("visibility.unignore.seed_failed")` and
// `logger.Warn("visibility.unignore.read_failed")` paths in applyVisibilityUnIgnore
// by closing the DB before calling.
func TestApplyVisibilityUnIgnore_ClosedDB_SeedAndPatternsErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openMigratedTestDB(t, "vis_apply_closed.db")
	store := sqlitestore.NewVisibilityUnIgnoreStore(db)
	// Close the DB so seed + patterns fail.
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}

	visReg := visibility.NewRegistry()
	reg := buildTestRegistry(t, "ccu-01")
	logger := slog.New(slog.DiscardHandler)
	cfg := config.Default()
	// Central has un_ignore patterns → SeedIfEmpty call will fail (closed DB).
	cfg.Centrals = []config.CentralConfig{{
		Name: "ccu-01",
		Visibility: config.VisibilityConfig{
			UnIgnore: []string{"ACTIVE"},
		},
	}}
	// Must not panic — warn paths exercised.
	n := applyVisibilityUnIgnore(ctx, cfg, reg, store, visReg, logger)
	// With closed DB: Patterns fails → 0 centrals with patterns applied.
	if n != 0 {
		t.Errorf("expected 0 centrals with patterns on closed DB, got %d", n)
	}
}

// TestMatterStatusReaderAdapter_WindowNonNil_SetsWindowOpenFalse exercises the
// open-window branch of matterStatusReaderAdapter.MatterStatus.
// We need a non-nil bridge to reach that branch.  Use a started matter bridge
// so the status adapter has a real bridge reference; the window is fresh/closed
// so WindowOpen remains false but the window-nil check IS covered.
func TestMatterStatusReaderAdapter_WindowNonNil_SetsWindowOpenFalse(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = ":0"
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-status", Host: "127.0.0.1"}}

	reg := buildTestRegistry(t, "ccu-status")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	db := openTestLoomDB(t)
	bundle, _ := startMatterBridge(ctx, cfg, reg, db, nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Skip("bridge did not start")
	}
	t.Cleanup(bundle.stop)

	// An uncommissioned node opens its own window at Start: close it.
	if err := bundle.Node().CloseWindow(context.Background()); err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	r := &matterStatusReaderAdapter{
		enabled: true,
		node:    bundle.Node,
	}
	status := r.MatterStatus(context.Background())
	if status.WindowOpen {
		t.Error("expected WindowOpen=false for closed window")
	}
}

// TestRevokeFabricBumpsOperationalCredentialsDataVersion is the regression
// guard for a REST fabric revoke skipping the OperationalCredentials
// DataVersion bump the wire RemoveFabric command performs inline
// (handleRemoveFabric). Without it, a controller that cached
// CurrentFabricIndex / Fabrics behind a DataVersionFilter keeps reading
// "unchanged" and never learns the fabric it revoked through the SPA (or a
// factory reset, which loops the same RevokeFabric) is actually gone.
func TestRevokeFabricBumpsOperationalCredentialsDataVersion(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = ":0"
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-status", Host: "127.0.0.1"}}

	reg := buildTestRegistry(t, "ccu-status")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	db := openTestLoomDB(t)
	bundle, _ := startMatterBridge(ctx, cfg, reg, db, nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Skip("bridge did not start")
	}
	t.Cleanup(bundle.stop)
	if bundle.Node().Root().OperationalCredentials == nil {
		t.Fatal("startMatterBridge produced a nil OperationalCredentials cluster")
	}

	idx, err := bundle.store.AddFabric(ctx, matterstore.FabricRecord{
		FabricID:      0x1122,
		NodeID:        0x3344,
		RootPublicKey: make([]byte, 65),
		CompressedID:  [8]byte{9, 8, 7, 6, 5, 4, 3, 2},
	})
	if err != nil {
		t.Fatalf("AddFabric: %v", err)
	}

	before := bundle.Node().Root().OperationalCredentials.MatterDataVersion()

	if err := bundle.Node().RemoveFabric(ctx, idx); err != nil {
		t.Fatalf("RemoveFabric: %v", err)
	}

	after := bundle.Node().Root().OperationalCredentials.MatterDataVersion()
	if after == before {
		t.Errorf("DataVersion did not change after RevokeFabric: before=%d after=%d", before, after)
	}
}

// TestMatterStatusReaderAdapter_WindowOpen_ReportsRequestedDuration is the
// regression guard for GET /api/v1/matter/status never emitting
// commissioning_window_duration_seconds: with a genuinely open window, the
// response must carry the duration it was opened with so the SPA pairing
// panel's countdown survives a page reload (assets/ui/src/lib/stores/
// matter.svelte.ts hydrateCommissioning).
func TestMatterStatusReaderAdapter_WindowOpen_ReportsRequestedDuration(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = ":0"
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-status", Host: "127.0.0.1"}}

	reg := buildTestRegistry(t, "ccu-status")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	db := openTestLoomDB(t)
	bundle, _ := startMatterBridge(ctx, cfg, reg, db, nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Skip("bridge did not start")
	}
	t.Cleanup(bundle.stop)

	if err := bundle.Node().OpenOwnWindow(context.Background(), 600*time.Second); err != nil {
		t.Fatalf("OpenOwnWindow: unexpected error: %v", err)
	}
	r := &matterStatusReaderAdapter{
		enabled: true,
		node:    bundle.Node,
	}
	status := r.MatterStatus(context.Background())
	if !status.WindowOpen {
		t.Fatal("expected WindowOpen=true for an opened window")
	}
	if status.WindowDuration != 600 {
		t.Errorf("WindowDuration = %d, want 600", status.WindowDuration)
	}
}

// TestLoadTranslations_InvalidGzip_LogsWarnFallsBack exercises the warn path
// of loadTranslations when the supplied path exists but is not
// a valid translations archive (corrupt/empty file).
func TestLoadTranslations_InvalidGzip_LogsWarnFallsBack(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	badPath := filepath.Join(tmp, "bad_translations.json.gz")
	if err := os.WriteFile(badPath, []byte("not a valid gzip"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := config.Default()
	cfg.CCUData.TranslationsPath = badPath

	tr := loadTranslations(cfg, slog.New(slog.DiscardHandler))
	// Falls back to embedded translations after warn → non-nil result.
	if tr == nil {
		t.Error("expected non-nil translations after fallback from bad file")
	}
}

// TestApplyVisibilityUnIgnore_WithPatternsAndDevices_SetsMarks exercises
// the full success path of applyVisibilityUnIgnore including the device-mark
// loop.
func TestApplyVisibilityUnIgnore_WithPatternsAndDevices_SetsMarks(t *testing.T) {
	t.Parallel()
	store := buildVisibilityStore(t)
	visReg := visibility.NewRegistry()
	reg := buildTestRegistry(t, "ccu-01")
	logger := slog.New(slog.DiscardHandler)
	cfg := config.Default()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-01"}}

	ctx := context.Background()
	if err := store.Replace(ctx, "ccu-01", []string{"ACTIVE"}, "test"); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	n := applyVisibilityUnIgnore(ctx, cfg, reg, store, visReg, logger)
	if n != 1 {
		t.Errorf("expected 1 central with patterns, got %d", n)
	}
}
