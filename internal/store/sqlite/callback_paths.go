// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"time"
)

// CallbackPath returns the path segment the CCU of centralName calls back on,
// drawing and storing one on first use. releaseOwed says that the registration
// under the central's name, which an earlier version made, was not released
// yet ([CallbackNameReleased]).
//
// The segment is a secret between the daemon and the CCU: 26 letters and
// digits of crypto/rand, at least 128 bits. No caller logs or serves it, and
// no error of this function names it.
func CallbackPath(ctx context.Context, db *sql.DB, centralName string) (segment string, releaseOwed bool, err error) {
	if _, err := db.ExecContext(ctx,
		`INSERT OR IGNORE INTO callback_paths (central_name, segment, created_at) VALUES (?, ?, ?)`,
		centralName, rand.Text(), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return "", false, fmt.Errorf("callback_paths: create: %w", err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT segment, named_release_owed FROM callback_paths WHERE central_name = ?`, centralName).Scan(&segment, &releaseOwed); err != nil {
		return "", false, fmt.Errorf("callback_paths: read: %w", err)
	}
	return segment, releaseOwed, nil
}

// CallbackNameReleased records that no interface process of centralName calls
// back on the central's name any more.
func CallbackNameReleased(ctx context.Context, db *sql.DB, centralName string) error {
	if _, err := db.ExecContext(ctx,
		`UPDATE callback_paths SET named_release_owed = 0 WHERE central_name = ?`, centralName); err != nil {
		return fmt.Errorf("callback_paths: record release: %w", err)
	}
	return nil
}
