// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	matterstore "thingfabric.dev/go-fabric/store"

	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// writeProbeDB creates a WAL-mode database at path holding one row with
// value v, and keeps a connection open so the row stays in the -wal file
// until the returned closer runs: the state a running daemon leaves.
func writeProbeDB(t *testing.T, path, v string) func() {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open(sqlite.DriverName, sqlite.FileDSN(path))
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	for _, q := range []string{
		`PRAGMA wal_autocheckpoint = 0`,
		`CREATE TABLE probe (v TEXT)`,
		`INSERT INTO probe (v) VALUES ('` + v + `')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return func() { _ = db.Close() }
}

// readProbe returns the probe row of the database at path.
func readProbe(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open(sqlite.DriverName, sqlite.FileDSN(path))
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = db.Close() }()
	var v string
	if err := db.QueryRowContext(context.Background(), `SELECT v FROM probe`).Scan(&v); err != nil {
		t.Fatalf("read probe of %s: %v", path, err)
	}
	return v
}

func writeDataDirConfig(t *testing.T, dataDir string) string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg, []byte("data_dir: "+dataDir+"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return cfg
}

// TestBackupSnapshotCopiesTheLiveDatabaseWhileItIsOpen pins the
// backup_pre hook: with the database open and its rows still in the
// -wal file, `backup snapshot` writes a copy that holds them on its own,
// and --remove deletes it again.
func TestBackupSnapshotCopiesTheLiveDatabaseWhileItIsOpen(t *testing.T) {
	useBackupTestKey(t)
	dataDir := t.TempDir()
	live := filepath.Join(dataDir, "openccu-loom.db")
	closeLive := writeProbeDB(t, live, "committed")
	defer closeLive()
	if fi, err := os.Stat(live + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("the probe row is not in a -wal file (stat err %v); the test cannot tell a consistent copy from a file copy", err)
	}
	cfg := writeDataDirConfig(t, dataDir)

	var out bytes.Buffer
	if err := run([]string{"backup", "snapshot", "--config", cfg}, &out, &out); err != nil {
		t.Fatalf("backup snapshot: %v\n%s", err, out.String())
	}
	snap := filepath.Join(dataDir, hotBackupSnapshotName)
	if !strings.Contains(out.String(), "wrote "+snap) {
		t.Errorf("output = %q, want it to name %s", out.String(), snap)
	}
	for _, sidecar := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(snap + sidecar); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the snapshot has a %s sidecar (stat err %v); it must be a single file", sidecar, err)
		}
	}
	// Read the copy from a directory of its own, so nothing beside the
	// live database can serve the row.
	alone := filepath.Join(t.TempDir(), "alone.db")
	b, err := os.ReadFile(snap) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if err := os.WriteFile(alone, b, 0o600); err != nil {
		t.Fatalf("copy snapshot: %v", err)
	}
	if got := readProbe(t, alone); got != "committed" {
		t.Errorf("snapshot probe = %q, want %q", got, "committed")
	}

	out.Reset()
	if err := run([]string{"backup", "snapshot", "--remove", "--config", cfg}, &out, &out); err != nil {
		t.Fatalf("backup snapshot --remove: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(snap); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("snapshot still there after --remove: stat err = %v", err)
	}
	if got := readProbe(t, live); got != "committed" {
		t.Errorf("live probe after the cycle = %q, want it untouched", got)
	}
}

// TestBackupSnapshotWithoutDatabaseSucceeds pins that both hooks succeed
// on a data directory without a database (a first start that never got
// that far): a failing hook would fail the whole Home Assistant backup.
func TestBackupSnapshotWithoutDatabaseSucceeds(t *testing.T) {
	useBackupTestKey(t)
	dataDir := t.TempDir()
	cfg := writeDataDirConfig(t, dataDir)
	var out bytes.Buffer
	for _, args := range [][]string{
		{"backup", "snapshot", "--config", cfg},
		{"backup", "snapshot", "--remove", "--config", cfg},
	} {
		if err := run(args, &out, &out); err != nil {
			t.Errorf("%v: %v\n%s", args, err, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(dataDir, "openccu-loom.db")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("backup snapshot created a database: stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, hotBackupSnapshotName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("backup snapshot wrote a snapshot of nothing: stat err = %v", err)
	}
}

// TestSnapshotDatabaseRefusesTheLiveFiles pins that the snapshot can never
// be pointed at the database it copies or its sidecars.
func TestSnapshotDatabaseRefusesTheLiveFiles(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "openccu-loom.db")
	defer writeProbeDB(t, live, "x")()
	for _, dest := range []string{live, live + "-wal", live + "-shm"} {
		if err := snapshotDatabase(context.Background(), live, dest); !errors.Is(err, matterstore.ErrSnapshotTarget) {
			t.Errorf("snapshotDatabase(%s) err = %v, want ErrSnapshotTarget", filepath.Base(dest), err)
		}
	}
	if got := readProbe(t, live); got != "x" {
		t.Errorf("live probe = %q after the refused snapshots", got)
	}
}

// TestAdoptHotBackupSnapshot pins the start-up half: the restored snapshot
// becomes the database when none lies beside it, orphaned sidecars are
// deleted, and a leftover beside a live database is deleted.
func TestAdoptHotBackupSnapshot(t *testing.T) {
	t.Parallel()
	snapshotOf := func(t *testing.T, dir, v string) {
		t.Helper()
		src := filepath.Join(t.TempDir(), "src.db")
		defer writeProbeDB(t, src, v)()
		if err := snapshotDatabase(context.Background(), src, filepath.Join(dir, hotBackupSnapshotName)); err != nil {
			t.Fatalf("snapshot: %v", err)
		}
	}

	t.Run("restored snapshot becomes the database", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		snapshotOf(t, dir, "restored")
		execDB(t, filepath.Join(dir, hotBackupSnapshotName),
			`CREATE TABLE auth_sessions (id TEXT)`, `INSERT INTO auth_sessions VALUES ('old')`)
		// A sidecar of no database at all, and a crashed snapshot's temp.
		if err := os.WriteFile(filepath.Join(dir, "openccu-loom.db-wal"), []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
		leftover := filepath.Join(dir, hotBackupSnapshotName+snapshotTempInfix+"123")
		if err := os.WriteFile(leftover, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
		var log bytes.Buffer
		if err := adoptHotBackupSnapshot(dir, &log); err != nil {
			t.Fatalf("adopt: %v", err)
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() != "openccu-loom.db" {
				t.Errorf("%s left in the data directory after adoption; only the database belongs there", e.Name())
			}
		}
		if got := readProbe(t, filepath.Join(dir, "openccu-loom.db")); got != "restored" {
			t.Errorf("database probe = %q, want the snapshot's", got)
		}
		// It fails on a duplicate as long as the old session is there.
		execDB(t, filepath.Join(dir, "openccu-loom.db"),
			`CREATE UNIQUE INDEX one_session ON auth_sessions (id)`, `INSERT INTO auth_sessions VALUES ('old')`)
		for _, gone := range []string{hotBackupSnapshotName, filepath.Base(leftover)} {
			if _, err := os.Stat(filepath.Join(dir, gone)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s still there after adoption: stat err = %v", gone, err)
			}
		}
		if !strings.Contains(log.String(), "adopted") || !strings.Contains(log.String(), "removed the orphaned") {
			t.Errorf("log = %q, want the adoption and the removed sidecar named", log.String())
		}
	})

	t.Run("leftover beside a live database is deleted", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		live := filepath.Join(dir, "openccu-loom.db")
		closeLive := writeProbeDB(t, live, "live")
		closeLive()
		snapshotOf(t, dir, "older")
		var log bytes.Buffer
		if err := adoptHotBackupSnapshot(dir, &log); err != nil {
			t.Fatalf("adopt: %v", err)
		}
		if got := readProbe(t, live); got != "live" {
			t.Errorf("database probe = %q, want the live database kept", got)
		}
		if _, err := os.Stat(filepath.Join(dir, hotBackupSnapshotName)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("leftover snapshot not deleted: stat err = %v", err)
		}
	})

	t.Run("nothing to adopt", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		var log bytes.Buffer
		if err := adoptHotBackupSnapshot(dir, &log); err != nil {
			t.Fatalf("adopt: %v", err)
		}
		if log.Len() != 0 {
			t.Errorf("log = %q on an empty data directory, want nothing", log.String())
		}
	})
}

// TestIsSnapshotLeftover pins which names count as a snapshot's
// temporary file: base, the infix, digits; nothing else.
func TestIsSnapshotLeftover(t *testing.T) {
	t.Parallel()
	base := hotBackupSnapshotName
	for name, want := range map[string]bool{
		base + ".tmp-1":          true,
		base + ".tmp-0123456789": true,
		base + ".tmp-":           false,
		base + ".tmp-12a":        false,
		base:                     false,
		"openccu-loom.db.tmp-1":  false,
	} {
		if got := isSnapshotLeftover(base, name); got != want {
			t.Errorf("isSnapshotLeftover(%q) = %v, want %v", name, got, want)
		}
	}
}

func execDB(t *testing.T, path string, statements ...string) {
	t.Helper()
	db, err := sql.Open(sqlite.DriverName, sqlite.FileURI(path)+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, s := range statements {
		if _, err := db.ExecContext(t.Context(), s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
}
