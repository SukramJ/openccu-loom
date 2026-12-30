// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"os"
	"path/filepath"
	"testing"
)

// TestKeepPrivateClosesTheDatabaseToOthers pins the mode of a new database and
// of one an earlier version left readable, its -wal and -shm files included.
func TestKeepPrivateClosesTheDatabaseToOthers(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]os.FileMode{"new": 0, "readable": 0o644, "group": 0o640} {
		path := filepath.Join(t.TempDir(), "loom.db")
		if before != 0 {
			if err := os.WriteFile(path, nil, before); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, before); err != nil {
				t.Fatal(err)
			}
		}
		if err := KeepPrivate(path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		db, err := Open(t.Context(), FileDSN(path))
		if err != nil {
			t.Fatalf("%s: open: %v", name, err)
		}
		want := os.FileMode(0o600)
		if name == "group" {
			want = 0o640
		}
		for _, file := range []string{path, path + "-wal", path + "-shm"} {
			info, err := os.Stat(file)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got := info.Mode().Perm(); got != want {
				t.Errorf("%s: %s has mode %o, want %o", name, filepath.Base(file), got, want)
			}
		}
		_ = db.Close()
	}
	if err := KeepPrivate(filepath.Join(t.TempDir(), "missing", "loom.db")); err != nil {
		t.Errorf("a missing directory: %v", err)
	}
}
