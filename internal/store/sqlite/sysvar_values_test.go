// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"testing"
	"time"
)

// TestSysvarValues_ReplaceIsTheCompleteSetPerCentral pins that Replace
// writes the rows of one central, drops the variables missing from the new
// set and leaves every other central alone.
func TestSysvarValues_ReplaceIsTheCompleteSetPerCentral(t *testing.T) {
	t.Parallel()
	s := NewSysvarValuesStore(openTestDB(t, "sv.db"))
	ctx := context.Background()
	seen, changed := nowMS(), nowMS().Add(-time.Hour)
	row := func(key, raw string) SysvarValueRow {
		return SysvarValueRow{Key: key, ValueKind: "int", ValueJSON: raw, LastSeenAt: seen, LastChangedAt: changed}
	}
	if err := s.Replace(ctx, "ccu1", []SysvarValueRow{row("100", "1"), row("101", "2")}); err != nil {
		t.Fatalf("Replace ccu1: %v", err)
	}
	if err := s.Replace(ctx, "ccu2", []SysvarValueRow{row("100", "9")}); err != nil {
		t.Fatalf("Replace ccu2: %v", err)
	}
	if err := s.Replace(ctx, "ccu1", []SysvarValueRow{row("101", "3")}); err != nil {
		t.Fatalf("Replace ccu1 again: %v", err)
	}
	got, err := s.Load(ctx, "ccu1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ccu1 rows = %v, want only key 101", got)
	}
	r := got["101"]
	if r.ValueJSON != "3" || r.ValueKind != "int" || !r.LastSeenAt.Equal(seen) || !r.LastChangedAt.Equal(changed) {
		t.Errorf("row 101 = %+v", r)
	}
	other, err := s.Load(ctx, "ccu2")
	if err != nil || len(other) != 1 || other["100"].ValueJSON != "9" {
		t.Errorf("ccu2 rows = %v, err %v; want untouched", other, err)
	}
}

// TestSysvarValues_NilStoreIsANoOp pins the degraded mode of a daemon
// without a database.
func TestSysvarValues_NilStoreIsANoOp(t *testing.T) {
	t.Parallel()
	var s *SysvarValuesStore
	ctx := context.Background()
	if err := s.Replace(ctx, "c", []SysvarValueRow{{Key: "k"}}); err != nil {
		t.Errorf("Replace: %v", err)
	}
	if got, err := s.Load(ctx, "c"); err != nil || got != nil {
		t.Errorf("Load = %v, %v", got, err)
	}
	if err := NewSysvarValuesStore(nil).Replace(ctx, "c", nil); err != nil {
		t.Errorf("Replace on a store without a database: %v", err)
	}
}
