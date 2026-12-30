// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/codes"
	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/central"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// TestTheServiceKeepsCodeLockoutsAcrossARestart pins that the alarm service
// hands the database to the code check, so a source that was locked out is
// still locked out in the next process.
func TestTheServiceKeepsCodeLockoutsAcrossARestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := sqlitestore.Open(ctx, sqlitestore.FileDSN(filepath.Join(t.TempDir(), "attempts.db")))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	stores := NewStores(db)
	hash, err := codes.HashPIN("1234")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := stores.Codes.Upsert(ctx, sqlitestore.AlarmCodeRow{
		ID: "c1", Name: "Owner", Kind: string(codes.KindPIN), Hash: hash, Enabled: true,
		PermsJSON: `{"disarm":true}`, ZonesJSON: "[]", BindingJSON: "{}",
	}); err != nil {
		t.Fatalf("store code: %v", err)
	}
	boot := func() *Service {
		svc, err := NewService(Deps{
			Settings: Settings{Enabled: true}, Registry: central.NewRegistry(), Stores: stores,
			Logger: slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		return svc
	}
	try := func(s *Service, source, code string) error {
		_, _, err := s.codes.Validate(ctx, "zone", engine.CodeVerbDisarm, code, source)
		return err
	}

	first := boot()
	for range 5 {
		_ = try(first, "mqtt", "0000")
	}
	second := boot()
	if err := try(second, "keypad", "1234"); err != nil {
		t.Fatalf("the code does not work for a source without wrong codes: %v", err)
	}
	if err := try(second, "mqtt", "1234"); err == nil {
		t.Fatal("the restart lifted the lockout")
	}
}
