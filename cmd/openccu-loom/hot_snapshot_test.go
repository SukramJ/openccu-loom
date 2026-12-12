// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	matterstore "thingfabric.dev/go-fabric/store"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// TestSnapshotDatabaseRefusesTheLiveFile pins that the snapshot never
// writes over the database it copies or one of its companions: a mistyped
// target would otherwise replace the live file (or its WAL) under a running
// daemon.
func TestSnapshotDatabaseRefusesTheLiveFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, loomDBName)
	seedDB(t, src)
	before, err := os.ReadFile(src) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{src, src + "-wal", src + "-shm", src + "-journal"} {
		err := snapshotDatabase(context.Background(), src, dest)
		if !errors.Is(err, matterstore.ErrSnapshotTarget) {
			t.Errorf("snapshot onto %s: err = %v, want store.ErrSnapshotTarget", filepath.Base(dest), err)
		}
	}
	after, err := os.ReadFile(src) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("the live database changed under a refused snapshot")
	}
}

// TestHotSnapshotCarriesUncheckpointedRows pins the pre-backup hook against
// the case it exists for: a running daemon whose committed rows still sit in
// the WAL. The snapshot, restored alone without -wal/-shm, holds every
// committed row; the live main file copied alone — what a supervisor's file
// copy restores when it reads the trio at different instants — does not,
// which is what makes the first assertion mean something.
func TestHotSnapshotCarriesUncheckpointedRows(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	live := filepath.Join(dataDir, loomDBName)
	ctx := context.Background()

	writer, err := sql.Open(sqlite.DriverName, sqlite.FileDSN(live))
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	writer.SetMaxOpenConns(1) // one connection, so the pragma below holds for every write
	const rows = 200
	for _, stmt := range []string{
		`PRAGMA wal_autocheckpoint=0`,
		`CREATE TABLE probe (id INTEGER PRIMARY KEY, v TEXT NOT NULL)`,
	} {
		if _, err := writer.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for i := range rows {
		if _, err := writer.ExecContext(ctx, `INSERT INTO probe (id, v) VALUES (?, 'committed')`, i); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	if fi, err := os.Stat(live + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("the writer left no WAL (stat err %v): the rows are checkpointed and the test measures nothing", err)
	}

	configFile := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configFile, []byte("data_dir: "+dataDir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := runBackup([]string{"snapshot", "--config", configFile}, &stdout, &stderr); err != nil {
		t.Fatalf("backup snapshot: %v (stderr %s)", err, stderr.String())
	}

	if got := countProbeRowsAlone(t, filepath.Join(dataDir, hotSnapshotName)); got != rows {
		t.Errorf("restored snapshot holds %d rows, want %d", got, rows)
	}
	if got := countProbeRowsAlone(t, live); got >= rows {
		t.Errorf("the live main file alone holds %d of %d rows: nothing was left in the WAL, so the snapshot check proves nothing", got, rows)
	}

	if err := runBackup([]string{"snapshot-remove", "--config", configFile}, &stdout, &stderr); err != nil {
		t.Fatalf("backup snapshot-remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, hotSnapshotName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("snapshot after snapshot-remove: stat err = %v, want not-exist", err)
	}
	if err := runBackup([]string{"snapshot-remove", "--config", configFile}, &stdout, &stderr); err != nil {
		t.Errorf("snapshot-remove without a snapshot: %v, want success", err)
	}
}

// countProbeRowsAlone copies the file at path into a directory of its own,
// as the live database's name and without any -wal/-shm, and counts the
// probe rows a fresh open of it sees. A file without the table counts 0.
func countProbeRowsAlone(t *testing.T, path string) int {
	t.Helper()
	restored := filepath.Join(t.TempDir(), loomDBName)
	copyFile(t, path, restored)
	db, err := sql.Open(sqlite.DriverName, sqlite.FileDSN(restored))
	if err != nil {
		t.Fatalf("open restored: %v", err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(context.Background(), `SELECT count(*) FROM probe`).Scan(&n); err != nil {
		return 0
	}
	return n
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("open %s: %v", src, err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("create %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatalf("copy %s: %v", src, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("close %s: %v", dst, err)
	}
}

// TestAdoptHotSnapshotAfterARestore pins the boot half: without a live
// database the snapshot takes the live name, and a WAL of the live name —
// one that belongs to no database then — is removed so it cannot be
// replayed onto the adopted copy.
func TestAdoptHotSnapshotAfterARestore(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	snapshot := filepath.Join(dataDir, hotSnapshotName)
	live := filepath.Join(dataDir, loomDBName)
	writeFile(t, snapshot, "SNAPSHOT")
	writeFile(t, live+"-wal", "FOREIGN-WAL")
	writeFile(t, live+"-shm", "FOREIGN-SHM")
	writeFile(t, snapshot+".tmp-123456", "CRASHED-COPY")

	adoptHotSnapshot(dataDir, slog.New(slog.DiscardHandler))

	if got := readFile(t, live); got != "SNAPSHOT" {
		t.Errorf("live database = %q, want the adopted snapshot", got)
	}
	for _, gone := range []string{snapshot, live + "-wal", live + "-shm", snapshot + ".tmp-123456"} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s after adoption: stat err = %v, want not-exist", filepath.Base(gone), err)
		}
	}
}

// TestAdoptHotSnapshotDeletesALeftover pins that a snapshot beside a live
// database is a leftover of a post hook that did not run: it is deleted,
// never adopted, and the live database and its WAL stay as they are.
func TestAdoptHotSnapshotDeletesALeftover(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	snapshot := filepath.Join(dataDir, hotSnapshotName)
	live := filepath.Join(dataDir, loomDBName)
	writeFile(t, snapshot, "SNAPSHOT")
	writeFile(t, live, "LIVE")
	writeFile(t, live+"-wal", "LIVE-WAL")
	writeFile(t, snapshot+".tmpx", "NOT-OURS")

	adoptHotSnapshot(dataDir, slog.New(slog.DiscardHandler))

	if _, err := os.Stat(snapshot); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("leftover snapshot: stat err = %v, want not-exist", err)
	}
	if got := readFile(t, live); got != "LIVE" {
		t.Errorf("live database = %q, want it untouched", got)
	}
	if got := readFile(t, live+"-wal"); got != "LIVE-WAL" {
		t.Errorf("live WAL = %q, want it untouched", got)
	}
	if got := readFile(t, snapshot+".tmpx"); got != "NOT-OURS" {
		t.Errorf("a file outside the temporary pattern = %q, want it untouched", got)
	}
}

// TestBackupCreateLeavesOutTheHotSnapshot pins that `backup create` does not
// archive a hot-backup snapshot left in the data directory: it is a second
// copy of the database the archive already carries consistently.
func TestBackupCreateLeavesOutTheHotSnapshot(t *testing.T) {
	if !isSkippedDBArtefact(hotSnapshotName) {
		t.Errorf("isSkippedDBArtefact(%q) = false, want the archive walk to skip it", hotSnapshotName)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// TestOpenLoomDBAdoptsARestoredHotSnapshot pins the adoption through the
// boot's one open of the shared database, not at the helper: a data
// directory a supervisor restored holds only the snapshot, and the daemon
// opens it as its database instead of creating an empty one beside it.
func TestOpenLoomDBAdoptsARestoredHotSnapshot(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	snapshotSrc := filepath.Join(t.TempDir(), loomDBName)
	seed, err := sql.Open(sqlite.DriverName, sqlite.FileDSN(snapshotSrc))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.ExecContext(context.Background(), `CREATE TABLE restored_marker (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if err := snapshotDatabase(context.Background(), snapshotSrc, filepath.Join(dataDir, hotSnapshotName)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	_ = seed.Close()

	cfg := config.Default()
	cfg.DataDir = dataDir
	gooseMigrateMu.Lock()
	db, err := openLoomDB(cfg, slog.New(slog.DiscardHandler))
	gooseMigrateMu.Unlock()
	if db == nil {
		t.Fatalf("openLoomDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var n int
	if err := db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM sqlite_schema WHERE name = 'restored_marker'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Error("the daemon opened a database without the restored snapshot's table: the snapshot was not adopted")
	}
}
