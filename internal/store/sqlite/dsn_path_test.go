// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestFileDSNOpensThePathItWasGiven opens a database in directories whose
// names carry characters with a meaning in an SQLite URI. The file has to
// appear at the path itself, and the pragmas behind it have to apply.
func TestFileDSNOpensThePathItWasGiven(t *testing.T) {
	for _, name := range []string{"plain", "with#hash", "with?question", "with%20percent", "with space", "mit Ümlaut", "a&b=c"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "loom.db")
			db, err := Open(context.Background(), FileDSN(path))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer func() { _ = db.Close() }()
			if _, err := os.Stat(path); err != nil {
				t.Errorf("the database is not at the path it was given: %v", err)
			}
			var foreignKeys int
			if err := db.QueryRowContext(context.Background(), `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil || foreignKeys != 1 {
				t.Errorf("foreign_keys = %d, %v; want 1, nil", foreignKeys, err)
			}
		})
	}
}

// TestSchemaVersionOfFileReadsThePathItWasGiven reads the schema version of
// a database whose directory carries URI characters.
func TestSchemaVersionOfFileReadsThePathItWasGiven(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a#b?c%41")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "loom.db")
	db, err := Open(context.Background(), FileDSN(path))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	want, err := SchemaVersion(context.Background(), db)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	_ = db.Close()
	if got, err := SchemaVersionOfFile(context.Background(), path); err != nil || got != want {
		t.Errorf("SchemaVersionOfFile = %d, %v; want %d, nil", got, err, want)
	}
}
