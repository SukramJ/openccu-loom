// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"context"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// TestLiteSysvarChangeTimeSurvivesARestart pins the system-variable
// history on the openccu-lite path through WireCentrals: a first daemon
// generation stores the Logic variables' change times in sysvar_values, and
// a second one over the same store reports the stored time for a variable
// whose value did not change. Without the history the second generation
// stamps its own first observation, which is later.
func TestLiteSysvarChangeTimeSurvivesARestart(t *testing.T) {
	db, err := sqlite.Open(context.Background(), sqlite.FileDSN(t.TempDir()+"/loom.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := sqlite.NewSysvarValuesStore(db)
	deps := func() adapter.WireDeps {
		return adapter.WireDeps{Writer: client.NewValueWriter(), SysvarValues: store}
	}
	fake := startFake(t, litefake.Options{Logic: &logicImport})

	unit, stop := startLiteCentralDeps(t, fake, litefake.DefaultToken, config.CentralBehavior{}, deps())
	waitLiteReady(t, unit)
	first := waitLogicHub(t, unit, "Temperatur")
	var before time.Time
	waitFor(t, 10*time.Second, "the change time of Temperatur in sysvar_values", func() bool {
		before = first.LastChangedAt()
		rows, err := store.Load(context.Background(), "box")
		return err == nil && !before.IsZero() && rows[first.KeySegment()].LastChangedAt.Equal(time.UnixMilli(before.UnixMilli()))
	})
	stop()
	time.Sleep(20 * time.Millisecond)

	unit, stop = startLiteCentralDeps(t, fake, litefake.DefaultToken, config.CentralBehavior{}, deps())
	t.Cleanup(stop)
	waitLiteReady(t, unit)
	second := waitLogicHub(t, unit, "Temperatur")
	waitFor(t, 10*time.Second, "an observed value of Temperatur", func() bool {
		return !second.LastSeenAt().IsZero()
	})
	if got, want := second.LastChangedAt(), time.UnixMilli(before.UnixMilli()); !got.Equal(want) {
		t.Errorf("change time after restart = %v, want the stored %v", got, want)
	}
}
