// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DriverName is the database/sql driver registered by modernc.org/sqlite.
const DriverName = "sqlite"

// Connection-pool defaults. SQLite serialises writes through a single
// reserved lock; with WAL enabled, readers proceed in parallel against
// a snapshot. Capping MaxOpenConns at 16 keeps the writer queue from
// stacking under burst-load (paramset persistence + audit batches +
// goose migrations) while leaving headroom for concurrent reads.
// SPECIFICATION §4.5 asks for explicit pool sizing.
const (
	// DefaultMaxOpenConns bounds total concurrent connections. SQLite
	// serializes writes regardless, so going higher mostly grows the
	// reader pool.
	DefaultMaxOpenConns = 16
	// DefaultMaxIdleConns keeps a warm pool to avoid connection churn
	// on bursty REST workloads. Idle conns close after ConnMaxLifetime.
	DefaultMaxIdleConns = 4
	// DefaultConnMaxLifetime recycles long-lived connections. SQLite
	// does not need this for correctness; we use it to surface latent
	// resource leaks in tests and long-running daemons.
	DefaultConnMaxLifetime = 30 * time.Minute
)

// KeepPrivate makes the database file at path readable for its owner only. It
// creates a missing one, because SQLite would create it readable for every
// user of the host; the -wal and -shm files take the mode of the database. A
// file that is already closed to others keeps its mode, a group the packaging
// gave it included. A missing directory is not an error here: opening the
// database reports it.
func KeepPrivate(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the daemon's own data directory
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sqlite: open %q: %w", path, err)
	}
	_ = f.Close()
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm()&0o007 == 0 {
			continue
		}
		if err := os.Chmod(name, 0o600); err != nil {
			return fmt.Errorf("sqlite: restrict %q: %w", name, err)
		}
	}
	return nil
}

// Open initialises a database at dsn and applies all embedded
// migrations. Use ":memory:" (or "file::memory:?cache=shared") for
// tests and tmpfs.
func Open(ctx context.Context, dsn string) (*sql.DB, error) {
	db, err := sql.Open(DriverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open %q: %w", dsn, err)
	}
	db.SetMaxOpenConns(DefaultMaxOpenConns)
	db.SetMaxIdleConns(DefaultMaxIdleConns)
	db.SetConnMaxLifetime(DefaultConnMaxLifetime)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: ping: %w", err)
	}
	if err := applyPragmas(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	// Wipe rows that belong to a previous on-disk schema. This reclaims space;
	// it is not load-bearing for correctness, because every paramset read
	// already filters on the current schema_version, so a row that survives the
	// wipe is invisible and gets refetched on access. Failing the open on a
	// transient busy error would therefore abort daemon start-up over a
	// housekeeping step — log and continue instead.
	if _, err := NewParamsetStore(db).WipeOutdated(ctx); err != nil {
		slog.Default().Warn("sqlite: wipe outdated caches failed, continuing with stale rows",
			"error", err)
	}
	return db, nil
}

// migrateMu serialises [Migrate] calls within a single process. The goose v3
// legacy API writes two package-level globals that are explicitly documented
// "not safe for concurrent use": the dialect store (written by
// [goose.SetDialect]) and the base filesystem (written by [goose.SetBaseFS]).
// Both are read on every [goose.UpContext] call before the per-database lock
// inside goose takes effect. A per-store or per-DB mutex would not protect
// these package-level writes when two goroutines concurrently open distinct
// databases, so the mutex must be package-level here to cover all callers in
// this package. The package's migration tests that drive goose directly take
// it too; a second lock of their own would not exclude a concurrent [Open].
//
// migrateMu is intra-process only. Cross-process coexistence — two daemons, or
// hmcli and the daemon, opening the same data directory — is guarded
// separately by the advisory file lock in [withMigrationLock]; without it both
// openers could run a pending migration and the second would abort on a
// duplicate-column error. The lock is held only across the goose calls; the
// caller's connection-pool config and the sqlite busy_timeout handle
// in-database concurrency separately.
var migrateMu sync.Mutex

// Migrate applies every migration. Safe to call against an already-
// migrated database — goose is idempotent.
func Migrate(ctx context.Context, db *sql.DB) error {
	migrateMu.Lock()
	defer migrateMu.Unlock()
	return withMigrationLock(ctx, db, func() error {
		goose.SetBaseFS(migrationsFS)
		if err := goose.SetDialect(string(goose.DialectSQLite3)); err != nil {
			return fmt.Errorf("sqlite: set dialect: %w", err)
		}
		if err := goose.UpContext(ctx, db, "migrations"); err != nil {
			// goose returns a sentinel for "nothing to do" only on some
			// paths; treat a nil error as success and anything else as
			// fatal.
			return fmt.Errorf("sqlite: migrate: %w", err)
		}
		return nil
	})
}

// applyPragmas sets the pragmas SPECIFICATION §4.5 names (journal_mode,
// synchronous, busy_timeout) plus foreign_keys, cache_size and temp_store.
// In-memory databases skip WAL because SQLite rejects the combination.
func applyPragmas(ctx context.Context, db *sql.DB) error {
	// Journal mode: WAL for file-backed, MEMORY for in-memory.
	journal := "WAL"
	if isMemoryDSN(ctx, db) {
		journal = "MEMORY"
	}
	for _, p := range pragmaStatements(journal) {
		if _, err := db.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("sqlite: %s: %w", p, err)
		}
	}
	return nil
}

// pragmaStatements returns the priming statements applyPragmas executes, with
// the given journal mode. Split out from applyPragmas so the busy_timeout
// statement it emits can be asserted against [busyTimeout] without opening a
// database: the pragma and the health probe's deadline must state one value,
// and a comment saying so is a hypothesis, not a check.
func pragmaStatements(journalMode string) []string {
	return []string{
		"PRAGMA foreign_keys = ON",
		"PRAGMA synchronous = NORMAL",
		fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeout.Milliseconds()),
		"PRAGMA cache_size = -20000",
		"PRAGMA temp_store = MEMORY",
		"PRAGMA journal_mode = " + journalMode,
	}
}

// isMemoryDSN returns true when the underlying connection looks like an
// in-memory database. SQLite doesn't expose the DSN directly; the
// current journal_mode tells.
func isMemoryDSN(ctx context.Context, db *sql.DB) bool {
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return false
	}
	// A brand-new in-memory database reports "memory" here; file
	// databases report "delete" / "truncate" / ... by default.
	return mode == "memory"
}

// SchemaVersion returns the highest applied goose migration version recorded
// in db, i.e. the on-disk schema generation. Zero means no migrations have
// been recorded yet. Used by the backup tooling to stamp a backup with the
// schema it was produced against.
func SchemaVersion(ctx context.Context, db *sql.DB) (int64, error) {
	var v sql.NullInt64
	err := db.QueryRowContext(ctx,
		"SELECT MAX(version_id) FROM goose_db_version WHERE is_applied = 1").Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("sqlite: schema version: %w", err)
	}
	return v.Int64, nil
}

// SchemaVersionOfFile opens the SQLite file at path read-only and returns its
// schema version. It does not run migrations, so an archived database is read
// exactly as stamped. A path with no goose_db_version table (not a
// OpenCCU-Loom database) surfaces the query error.
//
// The DSN must be a `file:` URI: the driver strips the query string from a DSN
// that is not one, which turns `mode=ro` into a read-write open — and a
// read-write open of a path that does not exist creates an empty database
// instead of reporting the missing file.
//
// The busy_timeout below is deliberately a literal and not [busyTimeout]: this
// is a one-shot read-only open of an archived file outside the daemon's pool,
// so its lock tolerance is an independent knob that happens to carry the same
// number today. Changing the pool's value must not silently change this one.
func SchemaVersionOfFile(ctx context.Context, path string) (int64, error) {
	db, err := sql.Open(DriverName, FileURI(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return 0, fmt.Errorf("sqlite: open %q: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	return SchemaVersion(ctx, db)
}

// MaxKnownMigration returns the highest migration version embedded in this
// binary. It is the newest schema this binary can operate; a backup stamped
// with a higher schema version was produced by a newer daemon and cannot be
// safely restored into this one without an explicit override.
func MaxKnownMigration() (int64, error) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return 0, fmt.Errorf("sqlite: read migrations: %w", err)
	}
	var maxV int64
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		// goose filename convention: <version>_<name>.sql.
		idx := strings.IndexByte(name, '_')
		if idx <= 0 {
			continue
		}
		v, perr := strconv.ParseInt(name[:idx], 10, 64)
		if perr != nil {
			continue
		}
		if v > maxV {
			maxV = v
		}
	}
	return maxV, nil
}
