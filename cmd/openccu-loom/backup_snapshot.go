// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// hotBackupSnapshotName is the consistent copy of the live database that
// `backup snapshot` writes beside it for a backup taken while the daemon
// runs. A file-level backup of the data directory copies the live database
// and its -wal/-shm sidecars at different instants, which can lose
// committed rows on restore (see liveDatabases); it takes this file in
// their place, and the daemon adopts it on the next start when it lies
// there without a live database (adoptHotBackupSnapshot).
//
// The Home Assistant add-on wires it as its Supervisor hooks
// (packaging/ha-addon/openccu-loom/config.yaml): backup_pre writes the
// copy, backup_exclude leaves the live files out, backup_post deletes the
// copy again.
const hotBackupSnapshotName = "openccu-loom.snapshot.db"

// snapshotTempInfix joins a snapshot's base name and the random suffix of
// the temporary file go-fabric's store.Snapshot writes beside it before
// the rename.
const snapshotTempInfix = ".tmp-"

// backupSnapshot is `openccu-loom backup snapshot`: it writes the
// consistent copy of the live database to hotBackupSnapshotName in the
// data directory, or with --remove deletes it. It reads the live database
// only and takes no data-directory lock, so it runs beside the daemon.
//
// A data directory without a database is no error: there is nothing a
// backup would miss, and a failing pre-backup hook would fail the whole
// backup.
func backupSnapshot(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("backup snapshot", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", "", "path to config.yaml")
	remove := flags.Bool("remove", false, "delete the snapshot instead of writing it")
	if err := flags.Parse(args); err != nil {
		return err
	}
	bc, err := loadBootstrapForCLI(*configPath, stderr)
	if err != nil {
		return err
	}
	snap := filepath.Join(bc.DataDir, hotBackupSnapshotName)
	if *remove {
		removed, err := removeHotBackupSnapshot(snap)
		if err != nil {
			return fmt.Errorf("backup snapshot: %w", err)
		}
		if removed {
			_, _ = fmt.Fprintf(stdout, "removed %s\n", snap)
		}
		return nil
	}
	live := filepath.Join(bc.DataDir, liveDatabases[0])
	if _, err := os.Stat(live); errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintf(stdout, "no database at %s, nothing to snapshot\n", live)
		return nil
	}
	if err := snapshotDatabase(context.Background(), live, snap); err != nil {
		return fmt.Errorf("backup snapshot: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "wrote %s\n", snap)
	return nil
}

// removeHotBackupSnapshot deletes the snapshot at snap and the temporary
// files a crashed snapshot left beside it. It reports whether the snapshot
// itself was there.
func removeHotBackupSnapshot(snap string) (bool, error) {
	removeSnapshotLeftovers(snap)
	err := os.Remove(snap)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("remove %s: %w", snap, err)
	}
	return true, nil
}

// removeSnapshotLeftovers deletes the temporary files of the snapshot at
// snap: its base name, snapshotTempInfix and a decimal suffix, the names
// store.Snapshot gives them.
func removeSnapshotLeftovers(snap string) {
	matches, _ := filepath.Glob(snap + snapshotTempInfix + "*")
	for _, m := range matches {
		if isSnapshotLeftover(filepath.Base(snap), filepath.Base(m)) {
			_ = os.Remove(m)
		}
	}
}

// isSnapshotLeftover reports whether name is a temporary file of the
// snapshot base: base, snapshotTempInfix, then one or more digits.
func isSnapshotLeftover(base, name string) bool {
	suffix, ok := strings.CutPrefix(name, base+snapshotTempInfix)
	if !ok || suffix == "" {
		return false
	}
	for _, r := range suffix {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// adoptHotBackupSnapshot runs before anything opens the database. A
// snapshot without a live database is the state a restore of a hot backup
// leaves (the Supervisor empties the data directory and copies the
// backup's files back, the live database excluded): the snapshot becomes
// the live database. A snapshot beside a live database is the leftover of
// a backup whose post hook did not run, and is deleted; it would
// otherwise keep a copy of the store's keys outside every erase.
//
// Sidecars of a live database that is not there belong to no database the
// snapshot could be; SQLite would replay such a -wal into the adopted
// file, so they are deleted first. Kept under another name they would
// ride along in every later backup, which excludes only the live names.
func adoptHotBackupSnapshot(dataDir string, stderr io.Writer) error {
	snap := filepath.Join(dataDir, hotBackupSnapshotName)
	removeSnapshotLeftovers(snap)
	if _, err := os.Lstat(snap); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("hot-backup snapshot: %w", err)
	}
	live := filepath.Join(dataDir, liveDatabases[0])
	_, err := os.Lstat(live)
	switch {
	case err == nil:
		if _, err := removeHotBackupSnapshot(snap); err != nil {
			return fmt.Errorf("hot-backup snapshot: %w", err)
		}
		_, _ = fmt.Fprintf(stderr, "openccu-loom: removed the leftover hot-backup snapshot %s\n", snap)
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("hot-backup snapshot: %w", err)
	}
	for _, suffix := range sqliteSidecarSuffixes {
		orphan := live + suffix
		err := os.Remove(orphan)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("hot-backup snapshot: remove %s: %w", orphan, err)
		}
		_, _ = fmt.Fprintf(stderr, "openccu-loom: removed the orphaned %s\n", orphan)
	}
	// As in `backup restore`: a session that was ended since the backup would be
	// valid again. A file SQLite cannot read is adopted as it is; the daemon
	// reports it when it opens the database.
	if err := endSessions(context.Background(), snap); err != nil {
		_, _ = fmt.Fprintf(stderr, "openccu-loom: the sessions in the hot-backup snapshot could not be ended: %v\n", err)
	}
	if err := os.Rename(snap, live); err != nil {
		return fmt.Errorf("hot-backup snapshot: adopt: %w", err)
	}
	if err := syncDirectory(dataDir); err != nil {
		return fmt.Errorf("hot-backup snapshot: %w", err)
	}
	_, _ = fmt.Fprintf(stderr, "openccu-loom: adopted the hot-backup snapshot %s as %s\n", snap, live)
	return nil
}

// syncDirectory flushes dir's entries, so a rename in it survives a power
// loss.
func syncDirectory(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // the daemon's own data directory
	if err != nil {
		return fmt.Errorf("open %s: %w", dir, err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", dir, err)
	}
	return nil
}
