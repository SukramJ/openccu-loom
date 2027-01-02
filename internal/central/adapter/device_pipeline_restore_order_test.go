// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/custom/climate"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// TestIngestComposesEntitiesFromCachedValues pins the order of the cache
// restore and the entity composition in finishIngest. A thermostat keeps its
// own copy of the operating mode, which it takes from SET_POINT_MODE when it
// subscribes and on every later update. A restored value is no update, so a
// restore that runs after the composition leaves the thermostat without a
// mode, and it reports "off" until the device reports its mode again.
//
// The ingest runs without a seeder: that is the case of a CCU that delivers
// no mode at start, in which nothing repairs the copy afterwards.
//
// The bus must stay silent meanwhile. A cached value is not a report of the
// device; alarm inputs, webhooks and the recorder would take it for one.
func TestIngestComposesEntitiesFromCachedValues(t *testing.T) {
	t.Parallel()

	const (
		devAddr = "INT0000001"
		chAddr  = devAddr + ":1"
		iface   = "HmIP-RF"
	)
	cases := []struct {
		name        string
		mode        int
		wantMode    climate.Mode
		wantProfile climate.Profile
	}{
		{name: "manual", mode: 1, wantMode: climate.ModeHeat, wantProfile: climate.ProfileNone},
		{name: "automatic", mode: 0, wantMode: climate.ModeAuto, wantProfile: climate.ProfileWeekProgram2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			c, err := central.New(central.Config{Name: "ccu-restore-" + tc.name})
			if err != nil {
				t.Fatalf("central.New: %v", err)
			}
			store := freshValuesCacheStoreForAdapter(t)
			seen := time.UnixMilli(time.Now().Add(-time.Hour).UnixMilli())
			for param, v := range map[hmenum.Parameter]any{
				hmenum.ParameterSetPointMode:        tc.mode,
				hmenum.ParameterActiveProfile:       2,
				hmenum.ParameterSetPointTemperature: 21.5,
				hmenum.ParameterActualTemperature:   20.0,
				hmenum.ParameterHumidity:            50,
			} {
				if err := store.SaveValue(ctx, c.Name(), iface, chAddr, string(param), v, seen, seen); err != nil {
					t.Fatalf("SaveValue %s: %v", param, err)
				}
			}

			published := make(chan hmevent.DataPointValueChangedEvent, 64)
			defer c.EventBus.Subscribe(func(e hmevent.DataPointValueChangedEvent) { published <- e })()

			rwe := hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent
			re := hmenum.OperationsRead | hmenum.OperationsEvent
			b := backendWithParams(devAddr, "HmIP-HEATING", "HEATING_CLIMATECONTROL_TRANSCEIVER", map[string]hmproto.ParameterData{
				string(hmenum.ParameterSetPointMode):        {Type: hmenum.ParameterTypeInteger, Operations: rwe},
				string(hmenum.ParameterActiveProfile):       {Type: hmenum.ParameterTypeInteger, Operations: rwe},
				string(hmenum.ParameterSetPointTemperature): {Type: hmenum.ParameterTypeFloat, Operations: rwe},
				string(hmenum.ParameterActualTemperature):   {Type: hmenum.ParameterTypeFloat, Operations: re},
				string(hmenum.ParameterHumidity):            {Type: hmenum.ParameterTypeInteger, Operations: re},
			})
			p := NewDevicePipeline(c).WithValuesCacheStore(store, c.Name())
			if err := p.IngestFromBackend(ctx, iface, hmenum.InterfaceHmIPRF, b, &fakeWriter{}, nil, slog.Default()); err != nil {
				t.Fatalf("IngestFromBackend: %v", err)
			}

			dev, ok := c.ModelRegistry.Get(devAddr)
			if !ok {
				t.Fatal("device not published")
			}
			ch := dev.Channel(chAddr)
			thermostat, ok := ch.CustomDataPoint().(*climate.Climate)
			if !ok {
				t.Fatalf("channel carries %T, want a thermostat", ch.CustomDataPoint())
			}
			if len(ch.CalculatedDataPoints()) == 0 {
				t.Fatal("no calculated data point: the bus check below would prove nothing")
			}
			if v, ok := thermostat.Setpoint(); !ok || v != 21.5 {
				t.Fatalf("Setpoint = %v (known %v): the cache was not restored", v, ok)
			}
			if got, ok := thermostat.Mode(); !ok || got != tc.wantMode {
				t.Errorf("Mode = %q (known %v), want %q from the cached SET_POINT_MODE", got, ok, tc.wantMode)
			}
			if got, ok := thermostat.Profile(); !ok || got != tc.wantProfile {
				t.Errorf("Profile = %q (known %v), want %q", got, ok, tc.wantProfile)
			}
			if n := len(published); n != 0 {
				t.Errorf("restoring the cache published %d value change(s), first %+v", n, <-published)
			}
		})
	}
}
