// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
)

// centralStateTables lists the tables whose rows end with the central they
// belong to. A row left behind is read again by the next central adopted
// under the name, which may be another CCU.
func centralStateTables() []string {
	return []string{
		"interfaces",
		"devices",
		"paramsets",
		"values_cache",
		"master_values",
		"sysvar_values",
		"pending_devices",
		"session_recorder",
		"incidents",
		"diagnostic_reports",
		"device_firmware_checks",
		"visibility_unignore",
		"channel_flags",
		"measurement_recording_overrides",
		"callback_paths",
	}
}

// DeleteCentralState deletes every row stored for centralName in
// [centralStateTables], all of them or none, and reports how many.
func DeleteCentralState(ctx context.Context, centralName string, db *sql.DB) (int64, error) {
	if db == nil {
		return 0, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("sqlite: delete central state: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var total int64
	for _, table := range centralStateTables() {
		res, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE central_name = ?", centralName) //nolint:gosec // G202: table comes from the fixed list above
		if err != nil {
			return 0, fmt.Errorf("sqlite: delete central state from %s: %w", table, err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("sqlite: delete central state: %w", err)
	}
	return total, nil
}
