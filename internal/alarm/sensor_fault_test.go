// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestAnUnreadableSensorShowsAsAFault stores a sensor nobody can read beside
// a readable one. It protects nothing, so the health, the panel of its zone
// and the journal have to say so until it is repaired or removed, whatever
// the outputs report in the meantime.
func TestAnUnreadableSensorShowsAsAFault(t *testing.T) {
	t.Parallel()
	const good, broken = `{"modes":["full"]}`, `{"modes":`
	for _, end := range []string{"repaired", "removed", "output still failed"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db, err := sqlitestore.Open(ctx, sqlitestore.FileDSN(filepath.Join(t.TempDir(), "sensor-fault.db")))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			t.Cleanup(func() { _ = db.Close() })
			stores := NewStores(db)
			for _, zone := range []string{"eg", "og"} {
				if err := stores.Zones.Upsert(ctx, sqlitestore.AlarmZoneRow{ID: zone, Name: zone, Slug: zone, ConfigJSON: `{"modes":{"full":{}}}`}); err != nil {
					t.Fatalf("seed zone: %v", err)
				}
			}
			store := func(id, config string) {
				t.Helper()
				if err := stores.Sensors.Upsert(ctx, sqlitestore.AlarmSensorRow{
					ID: id, ZoneID: "eg", Name: id, SensorType: hmenum.AlarmSensorTypeWindow,
					CentralName: "ccu", InterfaceID: "HmIP-RF", ChannelAddress: id + ":1", Parameter: "STATE", ConfigJSON: config,
				}); err != nil {
					t.Fatalf("seed sensor: %v", err)
				}
			}
			store("window", good)
			store("terrace", broken)

			var healthy []bool
			svc, err := NewService(Deps{
				Settings: Settings{Enabled: true}, Registry: central.NewRegistry(), Stores: stores,
				Logger: slog.New(slog.DiscardHandler),
				Health: func(ok bool, _ string) { healthy = append(healthy, ok) },
			})
			if err != nil {
				t.Fatalf("NewService: %v", err)
			}
			if err := svc.Start(ctx); err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(func() { _ = svc.Stop(context.Background()) })
			reload := func() {
				t.Helper()
				if err := svc.Reload(ctx); err != nil {
					t.Fatalf("Reload: %v", err)
				}
			}
			want := func(when string, ok bool) {
				t.Helper()
				if svc.Healthy() != ok || len(healthy) == 0 || healthy[len(healthy)-1] != ok {
					t.Errorf("%s: healthy = %v (announced %v), want %v", when, svc.Healthy(), healthy, ok)
				}
				if panelAvailable(t, svc, "eg") != ok || !panelAvailable(t, svc, "og") {
					t.Errorf("%s: panels = %+v, want only the zone of the sensor to follow", when, svc.Panels())
				}
			}

			want("after the start", false)
			reload()
			want("after a reload", false)
			if n := len(healthy); n != 1 {
				t.Errorf("announced %d times, want once", n)
			}
			entries, err := stores.Journal.Query(ctx, sqlitestore.AlarmJournalFilter{Class: hmenum.AlarmJournalClassFault, Limit: 10})
			if err != nil || len(entries) != 1 || entries[0].Event != "sensor_config_unparseable" {
				t.Errorf("faults = %+v (%v), want the sensor once", entries, err)
			}
			svc.onOutputHealth(false, "test")
			svc.onOutputZone("eg", false)
			if end != "output still failed" {
				svc.onOutputHealth(true, "test")
				svc.onOutputZone("eg", true)
			}
			want("after an output came back", false)

			if end == "removed" {
				if err := stores.Sensors.Delete(ctx, "terrace"); err != nil {
					t.Fatalf("delete: %v", err)
				}
			} else {
				store("terrace", good)
			}
			reload()
			if end == "output still failed" {
				want("sensor repaired, output not", false)
				svc.onOutputHealth(true, "test")
				svc.onOutputZone("eg", true)
			}
			want("in the end", true)
		})
	}
}
