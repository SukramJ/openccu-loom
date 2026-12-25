// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// TestOpenForVacuumOpensThePathItWasGiven opens the source database of a
// backup in a directory whose name carries URI characters.
func TestOpenForVacuumOpensThePathItWasGiven(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a#b?c%41")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "openccu-loom.db")
	seedDB(t, sqlite.FileDSN(path))
	db, err := openForVacuum(t.Context(), path)
	if err != nil {
		t.Fatalf("openForVacuum: %v", err)
	}
	defer func() { _ = db.Close() }()
	var file string
	if err := db.QueryRowContext(t.Context(), `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil {
		t.Fatal(err)
	}
	if got, want := filepath.Base(filepath.Dir(file)), "a#b?c%41"; got != want {
		t.Errorf("opened a database in %q, want %q", got, want)
	}
}
