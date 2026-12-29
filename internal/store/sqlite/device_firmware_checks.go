// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// DeviceFirmwareCheckStore persists the last search for newer device firmware
// per central (table device_firmware_checks). The caller encodes the releases.
type DeviceFirmwareCheckStore struct {
	db *sql.DB
}

// NewDeviceFirmwareCheckStore returns a store over db. With a nil db it
// stores nothing.
func NewDeviceFirmwareCheckStore(db *sql.DB) *DeviceFirmwareCheckStore {
	return &DeviceFirmwareCheckStore{db: db}
}

// Load returns the last check of a central; the zero time when there is none.
func (s *DeviceFirmwareCheckStore) Load(ctx context.Context, centralName string) (at time.Time, releasesJSON string, err error) {
	if s == nil || s.db == nil {
		return time.Time{}, "", nil
	}
	var ms int64
	err = s.db.QueryRowContext(ctx,
		`SELECT checked_at, releases_json FROM device_firmware_checks WHERE central_name = ?`, centralName).
		Scan(&ms, &releasesJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, "", nil
	}
	if err != nil {
		return time.Time{}, "", fmt.Errorf("sqlite: device firmware check: %w", err)
	}
	return time.UnixMilli(ms), releasesJSON, nil
}

// Save records a central's check.
func (s *DeviceFirmwareCheckStore) Save(ctx context.Context, centralName string, at time.Time, releasesJSON string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO device_firmware_checks (central_name, checked_at, releases_json) VALUES (?, ?, ?)
ON CONFLICT(central_name) DO UPDATE SET checked_at = excluded.checked_at, releases_json = excluded.releases_json`,
		centralName, at.UnixMilli(), releasesJSON); err != nil {
		return fmt.Errorf("sqlite: save device firmware check: %w", err)
	}
	return nil
}
