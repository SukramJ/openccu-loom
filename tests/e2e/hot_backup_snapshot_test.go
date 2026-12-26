// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	basicdef "thingfabric.dev/go-fabric/cluster/spec/basicinformation"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestE2EHotBackupSnapshotRestoresThroughTheNextStart runs the Home
// Assistant add-on's backup cycle against the built daemon, the way the
// Supervisor runs it (packaging/ha-addon/openccu-loom/config.yaml):
//
//   - backup_pre, `backup snapshot`, while the daemon runs, writes the
//     consistent copy beside the database;
//   - the backup takes the copy and leaves the live files out; a change
//     saved after the copy is not part of it;
//   - backup_post, `backup snapshot --remove`, deletes the copy again;
//   - a restore empties the data directory and puts the backup's files
//     back, so the copy lies there without a live database;
//   - the next start adopts it: the daemon serves what was saved before
//     the snapshot, not the later change and not the config file's
//     default.
func TestE2EHotBackupSnapshotRestoresThroughTheNextStart(t *testing.T) {
	h := harness.Start(t, harness.Options{EnableMatter: true, StartCCUNotReady: true, AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	h.CCU().V().SetReady(true)
	awaitCentralReady(t, h, harness.CentralName)

	const backedUp, afterSnapshot = "Hot Backup Probe", "Changed After The Snapshot"
	if got := rootString(t, h, basicdef.AttrNodeLabel); got == backedUp || got == afterSnapshot {
		t.Fatalf("the node serves %q before any save; the test cannot tell a restore from the default", got)
	}
	if applied, _ := h.SaveMatterSection(t, func(s map[string]any) { s["node_label"] = backedUp }); !applied {
		t.Fatal("north.matter save of the node label was not applied")
	}

	// backup_pre, while the daemon runs. The command names the file it
	// wrote; the data directory is the harness's own.
	out, err := h.Offline("backup", "snapshot")
	if err != nil {
		t.Fatalf("backup snapshot while the daemon runs: %v\n%s", err, out)
	}
	snap := wrotePath(t, out)
	if filepath.Base(snap) != "openccu-loom.snapshot.db" {
		t.Fatalf("backup snapshot wrote %q, want openccu-loom.snapshot.db in the data directory", snap)
	}
	live := filepath.Join(filepath.Dir(snap), "openccu-loom.db")
	held, err := os.ReadFile(snap) //nolint:gosec // the harness's own data directory
	if err != nil {
		t.Fatalf("backup snapshot wrote no %s: %v", snap, err)
	}
	if applied, _ := h.SaveMatterSection(t, func(s map[string]any) { s["node_label"] = afterSnapshot }); !applied {
		t.Fatal("north.matter save after the snapshot was not applied")
	}
	// backup_post.
	if out, err := h.Offline("backup", "snapshot", "--remove"); err != nil {
		t.Fatalf("backup snapshot --remove: %v\n%s", err, out)
	}
	if _, err := os.Stat(snap); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the snapshot is still there after --remove: stat err = %v", err)
	}

	// The restore: the live database and its sidecars were excluded from
	// the backup, the copy is put back.
	h.RestartAfter(t, func(dir, _, _ string) {
		for _, name := range []string{"openccu-loom.db", "openccu-loom.db-wal", "openccu-loom.db-shm"} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("remove %s: %v", name, err)
			}
		}
		if err := os.WriteFile(snap, held, 0o600); err != nil {
			t.Fatalf("put the snapshot back: %v", err)
		}
	})

	if _, err := os.Stat(snap); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the snapshot is still there after the start: stat err = %v — it was not adopted", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("no live database after the start: %v", err)
	}
	if got := rootString(t, h, basicdef.AttrNodeLabel); got != backedUp {
		t.Fatalf("served NodeLabel after the restore = %q, want %q, the label the snapshot holds", got, backedUp)
	}
}

// wrotePath returns the path of the "wrote <path>" line `backup snapshot`
// prints.
func wrotePath(t *testing.T, out string) string {
	t.Helper()
	for line := range strings.Lines(out) {
		if p, ok := strings.CutPrefix(strings.TrimSpace(line), "wrote "); ok {
			return p
		}
	}
	t.Fatalf("backup snapshot printed no \"wrote <path>\" line:\n%s", out)
	return ""
}
