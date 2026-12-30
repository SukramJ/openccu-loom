// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"sukramj.dev/go-hmrpc/occulited"
	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
)

// TestLiteBackupIsBounded: a backup of an openccu-lite box is read up to the
// limit a CCU backup has; a larger one is an error, not an archive.
func TestLiteBackupIsBounded(t *testing.T) {
	t.Parallel()
	f := startTestFake(t, litefake.Options{})
	cc := liteCentralFor(t, f, litefake.DefaultToken)
	p, err := newLiteProfile(cc, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("newLiteProfile: %v", err)
	}
	unit, err := central.New(central.Config{Name: cc.Name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	unit.SetFeatures(liteFeatures(occulited.ExpandScopes([]string{"*"}), logicAbsent))

	s := newLiteSystem(p, unit)
	if s.maxBackup != backends.MaxBackupArchiveSize {
		t.Errorf("limit = %d, want the CCU's %d", s.maxBackup, backends.MaxBackupArchiveSize)
	}
	want := litefake.BackupBlob()
	s.maxBackup = int64(len(want))
	if got, err := s.createBackup(context.Background()); err != nil || !bytes.Equal(got.Data, want) {
		t.Fatalf("archive at the limit: %d bytes, %v", len(got.Data), err)
	}
	s.maxBackup--
	if got, err := s.createBackup(context.Background()); err == nil {
		t.Errorf("an archive over the limit was accepted: %d bytes", len(got.Data))
	}
}
