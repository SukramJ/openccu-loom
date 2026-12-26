// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestPanicButtonTriggersOnEveryWirePress feeds three callbacks of a panic
// button into the central's event coordinator, each with the value true
// that the CCU sends for a press, and disarms in between. Every press has
// to come out as an incident of its own.
func TestPanicButtonTriggersOnEveryWirePress(t *testing.T) {
	t.Parallel()
	h := newSysvarHarness(t)
	h.wireCentral("ccu1")
	h.seedZone("eg", "Erdgeschoss")
	iface := central.WireInterfaceID("ccu1", hmenum.InterfaceHmIPRF)
	if err := h.svc.Stores().Sensors.Upsert(h.ctx, sqlitestore.AlarmSensorRow{
		ID: "button", ZoneID: "eg", CentralName: "ccu1", InterfaceID: iface,
		ChannelAddress: "0001D3C99ABCDE:1", Parameter: string(hmenum.ParameterPressShort),
		SensorType: hmenum.AlarmSensorTypePanic, Name: "Button", ConfigJSON: `{"always_on":true}`,
	}); err != nil {
		t.Fatalf("seed sensor: %v", err)
	}
	h.start()
	incidents := map[int64]bool{}
	t.Cleanup(h.svc.Bus().Subscribe(func(e hmevent.AlarmTriggeredEvent) { incidents[e.IncidentID] = true }))

	unit, _ := h.reg.Get("ccu1")
	for press := 1; press <= 3; press++ {
		unit.Events.HandleRawEvent(context.Background(), iface, "0001D3C99ABCDE:1",
			string(hmenum.ParameterPressShort), hmtypes.BoolValue(true))
		if len(incidents) != press {
			t.Fatalf("press %d: %d incidents so far, want %d", press, len(incidents), press)
		}
		if err := h.svc.Engine().Disarm(h.ctx, "eg", "tester", "test"); err != nil {
			t.Fatalf("disarm: %v", err)
		}
	}
}

// TestContradictingSensorRowsAreWarnedAbout loads rows the write path would
// refuse or correct, as a restored backup may bring them.
func TestContradictingSensorRowsAreWarnedAbout(t *testing.T) {
	t.Parallel()
	const alwaysOn, hold = "not always_on", "hold_time"
	for _, tc := range []struct {
		name   string
		typ    hmenum.AlarmSensorType
		param  hmenum.Parameter
		config string
		want   string
	}{
		{"silent panic without always_on", hmenum.AlarmSensorTypePanic, hmenum.ParameterPressShort, `{"panic_silent":true}`, ""},
		{"hazard without always_on", hmenum.AlarmSensorTypeHazard, hmenum.ParameterState, `{}`, alwaysOn},
		{"hold time on a press", hmenum.AlarmSensorTypeDoor, hmenum.ParameterPressLong, `{"hold_time":3}`, hold},
		{"hold time on a state", hmenum.AlarmSensorTypeDoor, hmenum.ParameterState, `{"hold_time":3}`, ""},
		{"silent panic", hmenum.AlarmSensorTypePanic, hmenum.ParameterPressShort, `{"panic_silent":true,"always_on":true}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var log bytes.Buffer
			s := &Service{reg: central.NewRegistry(), log: slog.New(slog.NewTextHandler(&log, nil))}
			s.warnContradictingEnrollments([]sqlitestore.AlarmSensorRow{{
				ID: "s1", ZoneID: "eg", CentralName: "ccu1", ChannelAddress: "0001D3C99ABCDE:1",
				Parameter: string(tc.param), SensorType: tc.typ, ConfigJSON: tc.config,
			}})
			for _, warning := range []string{alwaysOn, hold} {
				if got := strings.Contains(log.String(), warning); got != (warning == tc.want) {
					t.Errorf("warning about %q = %v; log: %s", warning, got, log.String())
				}
			}
		})
	}
}
