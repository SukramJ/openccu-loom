// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/central"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

const (
	readableZone   = `{"modes":{"full":{}},"schedules":[{"mode":"full","time":"22:00"}]}`
	unreadableZone = `{"modes":`
)

// zoneFaultFixture is a service over a zone "eg" with one sensor and a zone
// "og", with what it announced.
type zoneFaultFixture struct {
	t         *testing.T
	svc       *Service
	stores    *Stores
	unit      *central.Unit
	announced []bool
	notes     []string
}

func newZoneFaultFixture(t *testing.T) *zoneFaultFixture {
	t.Helper()
	ctx := context.Background()
	db, err := sqlitestore.Open(ctx, sqlitestore.FileDSN(filepath.Join(t.TempDir(), "zone-fault.db")))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := &zoneFaultFixture{t: t, stores: NewStores(db)}
	f.unit, err = central.New(central.Config{Name: "ccu"})
	if err != nil {
		t.Fatalf("central: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(f.unit); err != nil {
		t.Fatalf("register: %v", err)
	}
	f.zone("og", readableZone)
	f.sensor(`{"modes":["full"]}`)
	f.svc, err = NewService(Deps{
		Settings: Settings{Enabled: true}, Registry: reg, Stores: f.stores,
		Logger: slog.New(slog.DiscardHandler),
		Health: func(ok bool, note string) {
			f.announced = append(f.announced, ok)
			f.notes = append(f.notes, note)
		},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return f
}

func (f *zoneFaultFixture) zone(id, config string) {
	f.t.Helper()
	if err := f.stores.Zones.Upsert(context.Background(), sqlitestore.AlarmZoneRow{ID: id, Name: "Zone " + id, Slug: id, ConfigJSON: config}); err != nil {
		f.t.Fatalf("store zone: %v", err)
	}
}

func (f *zoneFaultFixture) sensor(config string) {
	f.t.Helper()
	if err := f.stores.Sensors.Upsert(context.Background(), sqlitestore.AlarmSensorRow{
		ID: "window", ZoneID: "eg", Name: "window", SensorType: hmenum.AlarmSensorTypeWindow,
		CentralName: "ccu", InterfaceID: "HmIP-RF", ChannelAddress: "w:1", Parameter: "STATE", ConfigJSON: config,
	}); err != nil {
		f.t.Fatalf("store sensor: %v", err)
	}
}

func (f *zoneFaultFixture) start() {
	f.t.Helper()
	if err := f.svc.Start(context.Background()); err != nil {
		f.t.Fatalf("Start: %v", err)
	}
	f.t.Cleanup(func() { _ = f.svc.Stop(context.Background()) })
}

func (f *zoneFaultFixture) reload() {
	f.t.Helper()
	if err := f.svc.Reload(context.Background()); err != nil {
		f.t.Fatalf("Reload: %v", err)
	}
}

func (f *zoneFaultFixture) wantHealth(when string, healthy bool) {
	f.t.Helper()
	last := true
	if n := len(f.announced); n > 0 {
		last = f.announced[n-1]
	}
	if f.svc.Healthy() != healthy || last != healthy {
		f.t.Errorf("%s: healthy = %v (announced %v), want %v", when, f.svc.Healthy(), f.announced, healthy)
	}
}

// TestAnUnreadableZoneShowsAsAFault starts with a zone nobody can read. It
// protects nothing, so the health has to name it until it is repaired or
// removed, whatever its outputs and sensors report in the meantime.
func TestAnUnreadableZoneShowsAsAFault(t *testing.T) {
	t.Parallel()
	for _, end := range []string{"repaired", "removed", "output still failed", "sensor still unreadable"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f := newZoneFaultFixture(t)
			f.zone("eg", unreadableZone)
			f.start()
			f.wantHealth("after the start", false)
			f.reload()
			if n := len(f.notes); n != 1 || !strings.Contains(f.notes[0], "Zone eg") {
				t.Errorf("notes = %q, want one that names the zone", f.notes)
			}

			f.svc.onOutputHealth(false, "test")
			f.svc.setPanelZoneHealth("eg", false)
			if end != "output still failed" {
				f.svc.onOutputHealth(true, "test")
				f.svc.setPanelZoneHealth("eg", true)
			}
			f.wantHealth("after an output came back", false)
			f.sensor(unreadableZone)
			f.reload()
			if end != "sensor still unreadable" {
				f.sensor(`{"modes":["full"]}`)
				f.reload()
			}
			f.wantHealth("after a sensor came back", false)

			if end == "removed" {
				if _, err := f.stores.Sensors.DeleteByZone(ctx, "eg"); err != nil {
					t.Fatalf("delete sensors: %v", err)
				}
				if err := f.stores.Zones.Delete(ctx, "eg"); err != nil {
					t.Fatalf("delete zone: %v", err)
				}
			} else {
				f.zone("eg", readableZone)
			}
			f.reload()
			switch end {
			case "output still failed":
				f.wantHealth("zone repaired, output not", false)
				f.svc.onOutputHealth(true, "test")
				f.svc.setPanelZoneHealth("eg", true)
			case "sensor still unreadable":
				f.wantHealth("zone repaired, sensor not", false)
				if n := f.notes[len(f.notes)-1]; !strings.Contains(n, "window") {
					t.Errorf("last note = %q, want the sensor the zone had covered", n)
				}
				f.sensor(`{"modes":["full"]}`)
				f.reload()
			}
			f.wantHealth("in the end", true)
			if end != "removed" && !panelAvailable(t, f.svc, "eg") {
				t.Error("the panel of the repaired zone is unavailable")
			}
		})
	}
}

// TestARunningZoneKeepsWhatItOffersWhenItsConfigurationBreaks breaks the
// configuration of a zone the engine runs. The health shows the fault, and the
// modes, the code requirement and the schedules stay those it runs with. The
// panel stays available, or nobody could disarm or silence the zone there;
// only a failed output takes it away.
func TestARunningZoneKeepsWhatItOffersWhenItsConfigurationBreaks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newZoneFaultFixture(t)
	f.zone("eg", readableZone)
	if err := f.stores.Codes.Upsert(ctx, sqlitestore.AlarmCodeRow{
		ID: "pin", Name: "pin", Kind: "pin", Hash: "$argon2id$x", Enabled: true, ZonesJSON: `["eg"]`,
		PermsJSON: `{"arm":true,"disarm":true}`,
	}); err != nil {
		t.Fatalf("store code: %v", err)
	}
	f.start()
	panel := func() (modes []hmenum.AlarmMode, code, available bool) {
		for _, p := range f.svc.Panels() {
			if p.ZoneID == "eg" {
				return p.Modes, p.CodeDisarmRequired, p.Available
			}
		}
		t.Fatal("no panel")
		return nil, false, false
	}
	if _, code, available := panel(); !code || !available {
		t.Fatalf("precondition: code required = %v, available = %v", code, available)
	}

	f.zone("eg", unreadableZone)
	f.reload()
	f.reload()
	f.wantHealth("with a broken configuration", false)
	if n := len(f.announced); n != 1 {
		t.Errorf("announced %d times, want once", n)
	}
	modes, code, available := panel()
	if !slices.Equal(modes, []hmenum.AlarmMode{hmenum.AlarmModeFull}) || !code || !available {
		t.Errorf("panel: modes = %v, code required = %v, available = %v; want those of the running zone", modes, code, available)
	}
	f.svc.setPanelZoneHealth("eg", false)
	if _, _, available := panel(); available {
		t.Error("the panel is available although an output failed")
	}
	f.svc.setPanelZoneHealth("eg", true)
	entries, err := f.svc.schedules.loadEntries(ctx)
	if err != nil || len(entries) != 2 {
		t.Errorf("schedules = %+v (%v), want those of both zones", entries, err)
	}
	if _, err := f.svc.Engine().Arm(ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "t"}); err != nil {
		t.Errorf("Arm: %v", err)
	}

	f.zone("eg", readableZone)
	f.reload()
	f.wantHealth("in the end", true)
	if _, _, available := panel(); !available {
		t.Error("the panel stays unavailable after the repair")
	}
}

// TestTheSirenOfAnUnreadableZoneEnds finds a siren sounding in a zone the
// engine had to leave out. Nothing but this service ends it: at once when
// the zone was disarmed, and after its configured time when it was armed,
// which a CCU that reports ready again does not start over.
func TestTheSirenOfAnUnreadableZoneEnds(t *testing.T) {
	t.Parallel()
	for _, state := range []hmenum.AlarmZoneState{hmenum.AlarmZoneStateDisarmed, hmenum.AlarmZoneStateArmed} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f := newZoneFaultFixture(t)
			f.zone("eg", unreadableZone)
			if err := f.stores.State.Upsert(ctx, sqlitestore.AlarmStateRow{ZoneID: "eg", State: state, Mode: hmenum.AlarmModeFull}); err != nil {
				t.Fatalf("store state: %v", err)
			}
			if err := f.stores.Outputs.Upsert(ctx, sqlitestore.AlarmOutputRow{
				ID: "siren", ZoneID: "eg", Name: "Siren", Class: hmenum.AlarmOutputClassSwitchedSiren,
				CentralName: "ccu", ChannelAddress: "0001D3C99ABCDE:4", ConfigJSON: `{"duration_s":2}`,
			}); err != nil {
				t.Fatalf("store output: %v", err)
			}
			f.start()
			writer := newRecordingSwitchWriter()
			addSoundingSwitch(t, f.unit, "ccu-HmIP-RF", "0001D3C99ABCDE", "0001D3C99ABCDE:4", writer)
			began := time.Now()
			ready := hmevent.CentralSouthboundReadyEvent{CentralName: "ccu"}
			f.unit.EventBus.Publish(ready)
			if state == hmenum.AlarmZoneStateArmed {
				time.Sleep(time.Second)
				if writer.sawStop() {
					t.Fatal("stopped at once, want the siren of an armed zone to sound its time")
				}
				f.unit.EventBus.Publish(ready)
			}
			for !writer.sawStop() {
				if time.Since(began) > 2900*time.Millisecond {
					t.Fatal("no stop reached the siren in its time")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// TestAnUnreadSmokeSounderOfAnUnreadableZoneEnds leaves out a zone whose
// alarm made its smoke detectors sound. That tone has no end of its own, and
// the detector has not said yet whether it is on: the value was missing when
// the CCU became ready. It has to get its stop all the same, but only for an
// alarm that is still open.
func TestAnUnreadSmokeSounderOfAnUnreadableZoneEnds(t *testing.T) {
	t.Parallel()
	for _, alarm := range []bool{true, false} {
		t.Run(map[bool]string{true: "alarm", false: "armed"}[alarm], func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f := newZoneFaultFixture(t)
			f.zone("eg", unreadableZone)
			if err := f.stores.State.Upsert(ctx, sqlitestore.AlarmStateRow{ZoneID: "eg", State: hmenum.AlarmZoneStateArmed, Mode: hmenum.AlarmModeFull}); err != nil {
				t.Fatalf("store state: %v", err)
			}
			if alarm {
				if _, err := f.stores.Incidents.Create(ctx, sqlitestore.AlarmIncident{ZoneID: "eg", Mode: hmenum.AlarmModeFull, StartedAtMS: time.Now().UnixMilli()}); err != nil {
					t.Fatalf("store incident: %v", err)
				}
			}
			if err := f.stores.Outputs.Upsert(ctx, sqlitestore.AlarmOutputRow{
				ID: "smoke", ZoneID: "eg", Name: "Smoke", Class: hmenum.AlarmOutputClassSmokeSounder,
				CentralName: "ccu", ChannelAddress: "0001D3C99ABCDE:1", ConfigJSON: `{"duration_s":1}`,
			}); err != nil {
				t.Fatalf("store output: %v", err)
			}
			f.start()
			writer := &recordingCommandWriter{mu: make(chan struct{}, 1)}
			addSmokeSounder(t, f.unit, "ccu-HmIP-RF", "0001D3C99ABCDE", "0001D3C99ABCDE:1", writer)
			f.unit.EventBus.Publish(hmevent.CentralSouthboundReadyEvent{CentralName: "ccu"})
			if writer.sawValue("INTRUSION_ALARM_OFF") {
				t.Fatal("stopped at once, want the tone to last its time")
			}
			if got := writer.waitSurfaces("INTRUSION_ALARM_OFF", 2*time.Second); (len(got) > 0) != alarm {
				t.Errorf("stopped = %v, want %v", len(got) > 0, alarm)
			}
		})
	}
}
