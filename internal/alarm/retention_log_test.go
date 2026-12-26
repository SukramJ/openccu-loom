// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestRetentionTellsOfNoHiddenIncident purges a hidden incident whose time
// is up. An ordinary log that counts it says that there was one, long after
// the panic, to somebody who finds no incident of that age listed.
func TestRetentionTellsOfNoHiddenIncident(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := sqlitestore.Open(ctx, sqlitestore.FileDSN(filepath.Join(t.TempDir(), "retention.db")))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	stores := NewStores(db)
	id, err := stores.Incidents.Create(ctx, sqlitestore.AlarmIncident{
		ZoneID: "eg", Mode: hmenum.AlarmModeDisarmed, CauseJSON: "{}", StartedAtMS: 1, Hidden: true,
	})
	if err != nil {
		t.Fatalf("create incident: %v", err)
	}
	if err := stores.Incidents.Close(ctx, id, 2, "disarm"); err != nil {
		t.Fatalf("close incident: %v", err)
	}
	var log bytes.Buffer
	svc, err := NewService(Deps{
		Settings: Settings{Enabled: true}, Registry: central.NewRegistry(), Stores: stores,
		Logger: slog.New(slog.NewTextHandler(&log, nil)),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	svc.purgeIncidents(0)
	if _, ok, err := stores.Incidents.Get(ctx, id); err != nil || ok {
		t.Fatalf("the incident is still there (%v)", err)
	}
	if log.Len() > 0 {
		t.Errorf("the log tells about the hidden incident: %s", log.String())
	}
}
