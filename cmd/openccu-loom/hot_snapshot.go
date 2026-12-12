// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

// A supervisor that backs up the data directory while the daemon runs (the
// Home Assistant add-on's hot backup) copies files, not databases: it would
// read openccu-loom.db and its -wal/-shm at different instants, the
// mismatched trio [liveDatabases] describes. The add-on therefore excludes
// the live trio from its backup and lets the supervisor carry a consistent
// copy instead:
//
//   - before the backup, `backup snapshot` writes hotSnapshotName beside
//     the live database through [snapshotDatabase] (store.Snapshot over a
//     bare read-only handle, so the running daemon's database is never
//     migrated or written);
//   - after it, `backup snapshot-remove` deletes the copy again;
//   - at boot, [adoptHotSnapshot] renames the copy to the live name when the
//     live database is missing — the state right after a supervisor restore
//     — and deletes it as a leftover otherwise.
const (
	// loomDBName is the daemon's shared database in the data directory.
	loomDBName = "openccu-loom.db"
	// hotSnapshotName is the consistent copy of loomDBName that a
	// supervisor's hot backup carries in its place: the store's file name
	// with ".snapshot" appended, the family's one rule for a hot backup's
	// snapshot (go-fabric-server's bridge.db.snapshot, go-ha2fabric's
	// ha2fabric.db.snapshot).
	hotSnapshotName = loomDBName + ".snapshot"
)

// backupSnapshot is `openccu-loom backup snapshot`: the pre-backup hook. It
// writes a consistent copy of the live database to hotSnapshotName in the
// data directory, replacing a copy an earlier run left behind.
func backupSnapshot(args []string, stdout, stderr io.Writer) error {
	dataDir, err := hotSnapshotDataDir("backup snapshot", args, stderr)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dest := filepath.Join(dataDir, hotSnapshotName)
	if err := snapshotDatabase(ctx, filepath.Join(dataDir, loomDBName), dest); err != nil {
		return fmt.Errorf("backup snapshot: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "snapshot written: %s\n", dest)
	return nil
}

// backupSnapshotRemove is `openccu-loom backup snapshot-remove`: the
// post-backup hook. It deletes the copy backupSnapshot wrote; a copy that
// is not there is no error, so the hook also succeeds after a pre hook that
// failed.
func backupSnapshotRemove(args []string, stdout, stderr io.Writer) error {
	dataDir, err := hotSnapshotDataDir("backup snapshot-remove", args, stderr)
	if err != nil {
		return err
	}
	dest := filepath.Join(dataDir, hotSnapshotName)
	if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("backup snapshot-remove: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "snapshot removed: %s\n", dest)
	return nil
}

// hotSnapshotDataDir parses the hooks' flags and resolves the data
// directory the way `backup create` does.
func hotSnapshotDataDir(name string, args []string, stderr io.Writer) (string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to config.yaml")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	bc, err := loadBootstrapForCLI(*configPath, stderr)
	if err != nil {
		return "", err
	}
	return bc.DataDir, nil
}

// adoptHotSnapshot settles a hot-backup snapshot in dataDir before the
// daemon opens its database. Without a live database the snapshot is the
// restored one: it takes the live name, and -wal/-shm/-journal files of the
// live name, which belong to no database then, are removed first so SQLite
// cannot replay a foreign WAL onto it. Beside a live database the snapshot
// is a leftover of a post hook that did not run and is deleted, never
// adopted — it also must not outlive a factory reset's erase. The temporary
// files a crashed snapshot left (store.Snapshot names them after the target,
// ".tmp-" and a decimal suffix) go with it.
func adoptHotSnapshot(dataDir string, logger *slog.Logger) {
	snapshot := filepath.Join(dataDir, hotSnapshotName)
	live := filepath.Join(dataDir, loomDBName)
	removeSnapshotTemporaries(dataDir, logger)
	if _, err := os.Stat(snapshot); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.Warn("loom_db.hot_snapshot_unreadable", slog.String("path", snapshot), slog.String("err", err.Error()))
		}
		return
	}
	_, err := os.Stat(live)
	switch {
	case err == nil:
		if err := os.Remove(snapshot); err != nil {
			logger.Warn("loom_db.hot_snapshot_leftover_not_removed", slog.String("path", snapshot), slog.String("err", err.Error()))
			return
		}
		logger.Info("loom_db.hot_snapshot_leftover_removed", slog.String("path", snapshot))
	case errors.Is(err, os.ErrNotExist):
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if err := os.Remove(live + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				logger.Warn("loom_db.hot_snapshot_not_adopted", slog.String("path", live+suffix), slog.String("err", err.Error()))
				return
			}
		}
		if err := os.Rename(snapshot, live); err != nil {
			logger.Warn("loom_db.hot_snapshot_not_adopted", slog.String("path", snapshot), slog.String("err", err.Error()))
			return
		}
		logger.Info("loom_db.hot_snapshot_adopted", slog.String("path", live))
	default:
		logger.Warn("loom_db.hot_snapshot_not_adopted", slog.String("path", live), slog.String("err", err.Error()))
	}
}

// removeSnapshotTemporaries removes the temporary files of hotSnapshotName
// that a snapshot left behind when its process died.
func removeSnapshotTemporaries(dataDir string, logger *slog.Logger) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return
	}
	prefix := hotSnapshotName + ".tmp-"
	for _, e := range entries {
		name := e.Name()
		suffix, ok := strings.CutPrefix(name, prefix)
		if !ok || suffix == "" || strings.Trim(suffix, "0123456789") != "" || e.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(dataDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Warn("loom_db.hot_snapshot_leftover_not_removed", slog.String("path", name), slog.String("err", err.Error()))
		}
	}
}
