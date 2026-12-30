// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"reflect"
	"testing"

	"github.com/pressly/goose/v3"
)

// TestMigration067_DropsTheStoredOldDefault pins that a stored
// restrict_source_ips of false, which the first start wrote for everybody,
// gives way to the new default, while a true and every other value stay.
func TestMigration067_DropsTheStoredOldDefault(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		stored string
		want   map[string]any
	}{
		"old default":    {`{"port":8120,"restrict_source_ips":false}`, map[string]any{"port": 8120.0}},
		"switched on":    {`{"port":8120,"restrict_source_ips":true}`, map[string]any{"port": 8120.0, "restrict_source_ips": true}},
		"nothing stored": {`{"port":8120}`, map[string]any{"port": 8120.0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := openDBAtVersion(t, "callback_sources.db", 66)
			if _, err := db.ExecContext(ctx,
				`INSERT INTO config_sections (section, value_json, updated_by) VALUES ('callback', ?, 'seed')`, tc.stored); err != nil {
				t.Fatalf("seed: %v", err)
			}
			migrateMu.Lock()
			err := goose.UpToContext(ctx, db, "migrations", 67)
			migrateMu.Unlock()
			if err != nil {
				t.Fatalf("migrate to 67: %v", err)
			}
			if got := readSectionJSON(t, db, "callback"); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("callback section = %v, want %v", got, tc.want)
			}
		})
	}
}
