// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// The migration chain has grown past 30 files, and running it for every
// test database dominates the package's runtime on slow-fsync CI
// runners (each DDL statement journals a schema rewrite). The template
// is migrated ONCE per test process and closed (checkpointing the WAL),
// then every test starts from a byte copy; Open on the copy still runs
// goose, which sees the up-to-date version table and no-ops with a
// single read.
var (
	templateOnce sync.Once
	templatePath string
	templateErr  error
)

func templateDB(t *testing.T) string {
	t.Helper()
	templateOnce.Do(func() {
		dir, err := os.MkdirTemp("", "loom-sqlite-template-*")
		if err != nil {
			templateErr = err
			return
		}
		p := filepath.Join(dir, "template.db")
		db, err := Open(context.Background(), FileDSN(p))
		if err != nil {
			templateErr = err
			return
		}
		if err := db.Close(); err != nil {
			templateErr = err
			return
		}
		templatePath = p
	})
	if templateErr != nil {
		t.Fatalf("migrate template db: %v", templateErr)
	}
	return templatePath
}

// openTestDB opens a fresh file-backed SQLite database in t's temp
// directory — copied from the pre-migrated template — and registers a
// cleanup to close it.
func openTestDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	data, err := os.ReadFile(templateDB(t))
	if err != nil {
		t.Fatalf("read template db: %v", err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("copy template db: %v", err)
	}
	db, err := Open(context.Background(), FileDSN(path))
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
