// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// SysvarValueRow is the stored state of one system variable: its value,
// encoded by the caller as a kind token plus a JSON document, and the two
// times the daemon observed for it.
type SysvarValueRow struct {
	Key           string
	ValueKind     string
	ValueJSON     string
	LastSeenAt    time.Time
	LastChangedAt time.Time
}

// SysvarValuesStore persists the last value and change time of every
// system variable per central (table sysvar_values). It shares the daemon
// database with [ValuesCacheStore] and does not own the handle.
type SysvarValuesStore struct {
	db *sql.DB
}

// NewSysvarValuesStore returns a store over db. A nil db yields a store
// whose methods do nothing, so a daemon without a database runs unchanged.
func NewSysvarValuesStore(db *sql.DB) *SysvarValuesStore {
	return &SysvarValuesStore{db: db}
}

// Load returns the stored rows of one central keyed by sysvar key.
func (s *SysvarValuesStore) Load(ctx context.Context, centralName string) (map[string]SysvarValueRow, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
        SELECT sysvar_key, value_kind, value_json, last_seen_at, last_changed_at
          FROM sysvar_values
         WHERE central_name = ?
    `, centralName)
	if err != nil {
		return nil, fmt.Errorf("sysvar_values.Load: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]SysvarValueRow)
	for rows.Next() {
		var (
			r             SysvarValueRow
			seen, changed int64
		)
		if err := rows.Scan(&r.Key, &r.ValueKind, &r.ValueJSON, &seen, &changed); err != nil {
			return nil, fmt.Errorf("sysvar_values.Load scan: %w", err)
		}
		r.LastSeenAt = time.UnixMilli(seen)
		r.LastChangedAt = time.UnixMilli(changed)
		out[r.Key] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sysvar_values.Load rows: %w", err)
	}
	return out, nil
}

// Replace makes rows the complete stored set of one central, in one
// transaction: a variable missing from rows is deleted.
func (s *SysvarValuesStore) Replace(ctx context.Context, centralName string, rows []SysvarValueRow) error {
	if s == nil || s.db == nil {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sysvar_values.Replace begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sysvar_values WHERE central_name = ?`, centralName); err != nil {
		return fmt.Errorf("sysvar_values.Replace delete: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, `
        INSERT INTO sysvar_values (central_name, sysvar_key, value_kind, value_json,
                                   last_seen_at, last_changed_at)
        VALUES (?, ?, ?, ?, ?, ?)
    `)
	if err != nil {
		return fmt.Errorf("sysvar_values.Replace prepare: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for i := range rows {
		r := &rows[i]
		if _, err := stmt.ExecContext(ctx, centralName, r.Key, r.ValueKind, r.ValueJSON,
			r.LastSeenAt.UnixMilli(), r.LastChangedAt.UnixMilli()); err != nil {
			return fmt.Errorf("sysvar_values.Replace insert %s: %w", r.Key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sysvar_values.Replace commit: %w", err)
	}
	return nil
}
