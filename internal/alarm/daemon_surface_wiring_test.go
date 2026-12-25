// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// requireOnlySurface fails unless got is non-empty and every entry is want.
func requireOnlySurface(t *testing.T, what string, got []hmenum.Surface, want hmenum.Surface) {
	t.Helper()
	if len(got) == 0 {
		t.Fatalf("%s: no write reached the device", what)
	}
	for _, s := range got {
		if s != want {
			t.Fatalf("%s: write carried surface %q, want %q (all: %v)", what, s, want, got)
		}
	}
}

// TestDaemonOwnedAlarmWritesCarryTheDaemonSurface pins that a south-bound
// write the alarm domain starts on its own is recorded as the daemon's, not
// as an unknown caller. The daemon's boot passes a plain context into
// Service.Start and bus handlers have no caller at all, so the stamp has to
// come from the service itself; each case below enters through the real
// service and reads the surface off the write a device receives.
func TestDaemonOwnedAlarmWritesCarryTheDaemonSurface(t *testing.T) {
	t.Parallel()

	const (
		centralName = "ccu"
		ifaceID     = "ccu-HmIP-RF"
		devAddress  = "0001D3C99ABCDE"
	)

	t.Run("bus-originated reconcile stop", func(t *testing.T) {
		t.Parallel()
		chAddress := devAddress + ":4"
		dsn := sqlitestore.FileDSN(filepath.Join(t.TempDir(), "alarm-daemon-surface.db"))
		db, err := sqlitestore.Open(context.Background(), dsn)
		if err != nil {
			t.Fatalf("open test db: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		unit, err := central.New(central.Config{Name: centralName})
		if err != nil {
			t.Fatalf("central.New: %v", err)
		}
		reg := central.NewRegistry()
		if err := reg.Register(unit); err != nil {
			t.Fatalf("register central: %v", err)
		}
		stores := NewStores(db)
		seedDisarmedZoneWithSwitchedSiren(context.Background(), t, stores, centralName, chAddress)
		svc, err := NewService(Deps{
			Settings: Settings{Enabled: true}, Registry: reg, Stores: stores,
			Logger: slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		// A plain, unstamped context, as the daemon's boot hands in.
		if err := svc.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() { _ = svc.Stop(context.Background()) })

		writer := newRecordingCommandWriter()
		addSoundingSwitch(t, unit, ifaceID, devAddress, chAddress, writer)
		unit.EventBus.Publish(hmevent.CentralSouthboundReadyEvent{CentralName: centralName})

		got := writer.waitSurfaces("false", 5*time.Second)
		requireOnlySurface(t, "reconcile stop", got, hmenum.SurfaceDaemon)
	})

	t.Run("service shutdown stop", func(t *testing.T) {
		t.Parallel()
		chAddress := devAddress + ":1"
		svc, writer := smokeSounderService(t, centralName, ifaceID, devAddress, chAddress, `{}`)
		if err := svc.Engine().PanicTrigger(hmreqctx.WithSurface(context.Background(), hmenum.SurfaceREST),
			"eg", false, "tester", "test"); err != nil {
			t.Fatalf("PanicTrigger: %v", err)
		}
		runWithin(t, 5*time.Second, "Service.Stop", func() {
			if err := svc.Stop(context.Background()); err != nil {
				t.Errorf("Stop: %v", err)
			}
		})
		requireOnlySurface(t, "shutdown stop", writer.surfacesOf("INTRUSION_ALARM_OFF"), hmenum.SurfaceDaemon)
	})

	t.Run("watchdog timer stop after a REST-triggered activation", func(t *testing.T) {
		t.Parallel()
		chAddress := devAddress + ":1"
		svc, writer := smokeSounderService(t, centralName, ifaceID, devAddress, chAddress, `{"duration_s":1}`)
		if err := svc.Engine().PanicTrigger(hmreqctx.WithSurface(context.Background(), hmenum.SurfaceREST),
			"eg", false, "tester", "test"); err != nil {
			t.Fatalf("PanicTrigger: %v", err)
		}
		// The activation belongs to the REST caller that asked for it ...
		requireOnlySurface(t, "activation", writer.surfacesOf("INTRUSION_ALARM"), hmenum.SurfaceREST)
		// ... the watchdog's stop, fired by a timer long after the request
		// ended, belongs to the daemon.
		got := writer.waitSurfaces("INTRUSION_ALARM_OFF", 4*time.Second)
		requireOnlySurface(t, "watchdog stop", got, hmenum.SurfaceDaemon)
	})
}

// smokeSounderService starts a real service with one armable zone and one
// smoke-sounder output (configured by outputCfg) on a central that holds the
// matching device.
func smokeSounderService(
	t *testing.T, centralName, ifaceID, devAddress, chAddress, outputCfg string,
) (*Service, *recordingCommandWriter) {
	t.Helper()
	unit, err := central.New(central.Config{Name: centralName})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("register central: %v", err)
	}
	writer := newRecordingCommandWriter()
	addSmokeSounder(t, unit, ifaceID, devAddress, chAddress, writer)
	svc := newOutputWiringServiceWith(t, reg, "eg", "Erdgeschoss", engine.ZoneConfig{
		Modes:        map[hmenum.AlarmMode]engine.ModeConfig{hmenum.AlarmModeFull: {}},
		PanicOutputs: engine.OutputPolicy{SmokeSounders: true},
	}, sqlitestore.AlarmOutputRow{
		ID: "swsd1", ZoneID: "eg", Name: "Rauchmelder",
		Class:       hmenum.AlarmOutputClassSmokeSounder,
		CentralName: centralName, ChannelAddress: chAddress, ConfigJSON: outputCfg,
	})
	return svc, writer
}

// motionResetService starts a real service whose zone holds one enrolled
// motion detector with a RESET_MOTION trigger, and latches the detector
// through the central's event bus the way a CCU event would.
func motionResetService(t *testing.T) (*Service, *recordingCommandWriter) {
	t.Helper()
	const (
		centralName = "ccu"
		ifaceID     = "ccu-HmIP-RF"
		devAddress  = "0001D3C99ABCDE"
		chAddress   = devAddress + ":1"
		zoneID      = "eg"
	)
	dsn := sqlitestore.FileDSN(filepath.Join(t.TempDir(), "alarm-motion-surface.db"))
	db, err := sqlitestore.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	unit, err := central.New(central.Config{Name: centralName})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("register central: %v", err)
	}
	writer := newRecordingCommandWriter()
	dev := device.New(device.Config{
		InterfaceID: ifaceID, Interface: hmenum.InterfaceHmIPRF, Address: devAddress, Model: "HmIP-SMI",
	})
	ch := dev.AddChannel(chAddress, 1, "MOTIONDETECTOR_TRANSCEIVER", hmenum.ParamsetKeyValues)
	putTriggerDataPoint(ch, hmenum.ParameterResetMotion, writer, "button")
	unit.ModelRegistry.Put(dev)

	ctx := context.Background()
	stores := NewStores(db)
	zoneCfg, err := json.Marshal(engine.ZoneConfig{
		Modes: map[hmenum.AlarmMode]engine.ModeConfig{hmenum.AlarmModeFull: {}},
	})
	if err != nil {
		t.Fatalf("marshal zone config: %v", err)
	}
	sensorCfg, err := json.Marshal(engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
	if err != nil {
		t.Fatalf("marshal sensor config: %v", err)
	}
	now := outputWiringStart.UnixMilli()
	if err := stores.Zones.Upsert(ctx, sqlitestore.AlarmZoneRow{
		ID: zoneID, Name: "Erdgeschoss", Slug: zoneID, ConfigJSON: string(zoneCfg),
		CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		t.Fatalf("seed zone: %v", err)
	}
	if err := stores.Sensors.Upsert(ctx, sqlitestore.AlarmSensorRow{
		ID: "motion", ZoneID: zoneID, CentralName: centralName, InterfaceID: ifaceID,
		ChannelAddress: chAddress, Parameter: string(hmenum.ParameterMotion),
		SensorType: hmenum.AlarmSensorTypeMotion, Name: "Bewegung",
		ConfigJSON: string(sensorCfg), CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		t.Fatalf("seed sensor: %v", err)
	}
	svc, err := NewService(Deps{
		Settings: Settings{Enabled: true}, Registry: reg, Stores: stores,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("service start: %v", err)
	}
	t.Cleanup(func() { _ = svc.Stop(context.Background()) })

	unit.EventBus.Publish(hmevent.DataPointValueChangedEvent{
		Key: hmtypes.DataPointKey{
			InterfaceID: ifaceID, ChannelAddress: chAddress,
			ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterMotion),
		},
		NewValue: hmtypes.BoolValue(true),
	})
	deadline := time.Now().Add(5 * time.Second)
	for len(svc.Engine().TriggeredMotionSensors(zoneID)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the motion detector never read as latched after its event")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return svc, writer
}

// TestMotionResetKeepsTheArmingCallersSurface pins that the reset writes an
// arm starts, although they run detached on the engine lifetime, are recorded
// under the surface of whoever armed: an operator's arm is that operator's
// write, an alarm schedule's arm is the daemon's.
func TestMotionResetKeepsTheArmingCallersSurface(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		ctx  context.Context
		want hmenum.Surface
	}{
		{"arm over REST", hmreqctx.WithSurface(context.Background(), hmenum.SurfaceREST), hmenum.SurfaceREST},
		{"arm by the daemon", hmreqctx.Daemon(), hmenum.SurfaceDaemon},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc, writer := motionResetService(t)
			// The arm itself may be refused by the latched detector; the
			// reset pass starts before that decision either way.
			_, _ = svc.Engine().Arm(tc.ctx, "eg", engine.ArmRequest{
				Mode: hmenum.AlarmModeFull, By: "tester", Force: true,
			})
			got := writer.waitSurfaces("true", 5*time.Second)
			requireOnlySurface(t, "motion reset", got, tc.want)
		})
	}
}

// TestAlarmProductionCodeHasNoUnstampedRootContext walks the alarm
// packages' production sources and rejects a root context. A fresh root
// carries no surface, so every write it reaches is recorded as an unknown
// caller; daemon-owned work must start from hmreqctx.Daemon(), and work a
// caller asked for must continue the caller's context.
func TestAlarmProductionCodeHasNoUnstampedRootContext(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	var offences []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Background" && sel.Sel.Name != "TODO") {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "context" {
				offences = append(offences, fset.Position(call.Pos()).String()+": context."+sel.Sel.Name+"()")
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk alarm sources: %v", err)
	}
	for _, o := range offences {
		t.Errorf("%s: a root context carries no surface, so the write it reaches is recorded as unknown; "+
			"use hmreqctx.Daemon() for daemon-owned work or continue the caller's ctx", o)
	}
}
