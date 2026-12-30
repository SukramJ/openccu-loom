// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
)

// AlarmCodeAttemptsRow is what one source has done wrong with alarm codes.
type AlarmCodeAttemptsRow struct {
	Source        string // "<source>/<zone>", or the source alone in an older row
	Fails         int    // wrong codes since the last lockout
	Lockouts      int    // lockouts so far; each one lasts longer, up to a limit
	LockedUntilMS int64
	LastFailureMS int64
}

// AlarmCodeAttemptStore persists the wrong alarm codes per source, so that a
// restart does not give a locked-out source new attempts.
type AlarmCodeAttemptStore struct {
	db *sql.DB
}

// NewAlarmCodeAttemptStore returns a store backed by db.
func NewAlarmCodeAttemptStore(db *sql.DB) *AlarmCodeAttemptStore {
	return &AlarmCodeAttemptStore{db: db}
}

// LoadAttempts returns every stored source.
func (s *AlarmCodeAttemptStore) LoadAttempts(ctx context.Context) ([]AlarmCodeAttemptsRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT source, fails, lockouts, locked_until_ms, last_failure_ms FROM alarm_code_attempts`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: load alarm code attempts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AlarmCodeAttemptsRow
	for rows.Next() {
		var r AlarmCodeAttemptsRow
		if err := rows.Scan(&r.Source, &r.Fails, &r.Lockouts, &r.LockedUntilMS, &r.LastFailureMS); err != nil {
			return nil, fmt.Errorf("sqlite: scan alarm code attempts: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: load alarm code attempts: %w", err)
	}
	return out, nil
}

// SaveAttempts writes the row of one source and removes the rows whose last
// failure lies before forgetBeforeMS.
func (s *AlarmCodeAttemptStore) SaveAttempts(ctx context.Context, r AlarmCodeAttemptsRow, forgetBeforeMS int64) error {
	if _, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO alarm_code_attempts
		    (source, fails, lockouts, locked_until_ms, last_failure_ms)
		 VALUES (?, ?, ?, ?, ?)`,
		r.Source, r.Fails, r.Lockouts, r.LockedUntilMS, r.LastFailureMS); err != nil {
		return fmt.Errorf("sqlite: save alarm code attempts: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM alarm_code_attempts WHERE last_failure_ms < ?`, forgetBeforeMS); err != nil {
		return fmt.Errorf("sqlite: forget alarm code attempts: %w", err)
	}
	return nil
}
