// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/central"
	sirencdp "github.com/SukramJ/openccu-loom/internal/model/custom/siren"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// outputWiringStart is the created-at stamp of seeded rows, past the engine's
// clock-plausibility epoch, as the other alarm harnesses do.
var outputWiringStart = time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)

// newOutputWiringService builds a real alarm.Service on a fresh
// temp-file SQLite database over an empty central registry, seeds one
// armable zone, and returns the started service.
//
// Everything below goes through NewService and the engine's public
// verbs. Constructing the output manager and handing it a sink of the
// test's own would prove the collaboration can happen; only the real
// composition root proves the daemon makes it happen.
func newOutputWiringService(t *testing.T, zoneID, zoneName string, rows ...sqlitestore.AlarmOutputRow) *Service {
	t.Helper()
	return newOutputWiringServiceWith(t, central.NewRegistry(), zoneID, zoneName, engine.ZoneConfig{
		Modes: map[hmenum.AlarmMode]engine.ModeConfig{hmenum.AlarmModeFull: {}},
	}, rows...)
}

// newOutputWiringServiceWith is [newOutputWiringService] against a
// caller-supplied central registry and zone configuration, for the cases
// that need a real device behind the enrolled output.
func newOutputWiringServiceWith(
	t *testing.T, reg *central.Registry, zoneID, zoneName string,
	zoneCfg engine.ZoneConfig, rows ...sqlitestore.AlarmOutputRow,
) *Service {
	t.Helper()
	dsn := sqlitestore.FileDSN(filepath.Join(t.TempDir(), "alarm-output-wiring.db"))
	db, err := sqlitestore.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	stores := NewStores(db)
	ctx := context.Background()
	cfg, err := json.Marshal(zoneCfg)
	if err != nil {
		t.Fatalf("marshal zone config: %v", err)
	}
	now := outputWiringStart.UnixMilli()
	if err := stores.Zones.Upsert(ctx, sqlitestore.AlarmZoneRow{
		ID: zoneID, Name: zoneName, Slug: zoneID, ConfigJSON: string(cfg),
		CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		t.Fatalf("seed zone: %v", err)
	}
	for i := range rows {
		if err := stores.Outputs.Upsert(ctx, rows[i]); err != nil {
			t.Fatalf("seed output %s: %v", rows[i].ID, err)
		}
	}

	svc, err := NewService(Deps{
		Settings: Settings{Enabled: true},
		Registry: reg,
		Stores:   stores,
		Logger:   slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("service start: %v", err)
	}
	// Stop takes the engine lock. A defect that leaves the lock held
	// would turn every failure in this file into a hung package run
	// instead of a named one, so the teardown is bounded too.
	t.Cleanup(func() {
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			_ = svc.Stop(context.Background())
		}()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Error("alarm service stop did not return: the engine lock is still held")
		}
	})
	return svc
}

// runWithin runs fn on its own goroutine and fails the test when it has
// not returned within d. A blocked engine verb would otherwise hang the
// whole package run instead of naming the defect.
func runWithin(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %s", what, d)
	}
}

// TestNotificationOutputReachesTheBusWithoutBlockingTheEngine pins the
// notification fan-out against the OutputPort contract: the driver's
// sink runs with the engine lock held, so it must resolve everything it
// publishes from what the cycle carries and never call an engine verb.
//
// A sink that reads the zone name or the incident sources back off the
// engine self-deadlocks on the first notification output an operator
// enrols: the trigger path holds the lock, the sink asks for it again,
// and the engine never returns — no state event, no further sensor
// handling, and every later verb (Disarm and Silence included) blocks
// forever with the siren already sounding.
//
// The Disarm at the end is the second half of the assertion: it proves
// the lock was actually released rather than merely that the event was
// published before the block.
func TestNotificationOutputReachesTheBusWithoutBlockingTheEngine(t *testing.T) {
	t.Parallel()

	const zoneID = "eg"
	svc := newOutputWiringService(t, zoneID, "Erdgeschoss", sqlitestore.AlarmOutputRow{
		ID: "notify1", ZoneID: zoneID, Name: "Messenger",
		Class: hmenum.AlarmOutputClassNotification,
	})

	got := make(chan hmevent.AlarmNotificationEvent, 4)
	unsub := svc.Bus().Subscribe(func(e hmevent.AlarmNotificationEvent) {
		select {
		case got <- e:
		default:
		}
	})
	t.Cleanup(unsub)

	ctx := context.Background()
	runWithin(t, 5*time.Second, "PanicTrigger", func() {
		if err := svc.Engine().PanicTrigger(ctx, zoneID, false, "tester", "test"); err != nil {
			t.Errorf("PanicTrigger: %v", err)
		}
	})

	select {
	case e := <-got:
		if e.OutputID != "notify1" {
			t.Fatalf("notification output id = %q, want notify1", e.OutputID)
		}
		if e.ZoneName != "Erdgeschoss" {
			t.Fatalf("notification zone name = %q, want Erdgeschoss — the cycle must carry the zone "+
				"identity, because the sink cannot ask the engine for it", e.ZoneName)
		}
		// A panic carries no data point, so it records no source. The
		// cause comes from the incident document and is independent of
		// that: without it the payload cannot be told apart from an
		// intrusion alert on the webhook plane.
		if e.Cause != "panic" {
			t.Fatalf("notification cause = %q, want panic", e.Cause)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no AlarmNotificationEvent reached the alarm bus")
	}

	runWithin(t, 5*time.Second, "Disarm", func() {
		if err := svc.Engine().Disarm(ctx, zoneID, "tester", "test"); err != nil {
			t.Errorf("Disarm: %v", err)
		}
	})
}

// TestServiceStopSilencesTheSmokeSounderItCanNoLongerBound pins the
// shutdown half of the smoke-sounder bound.
//
// The class latches: the activation writes
// SMOKE_DETECTOR_COMMAND=INTRUSION_ALARM, the device (and every peer
// detector of its group) sounds until INTRUSION_ALARM_OFF is written,
// and the manager's watchdog is the only thing that ever writes it.
// Stopping the service cancelled that watchdog without the write, so a
// clean `docker stop` / add-on stop / systemctl stop inside the
// activation window left the whole house sounding with nothing left in
// the system able to end it — the operator's first reaction to a false
// alarm being the very action that removed the bound.
//
// The stop goes through Service.Stop, the north-bridge lifecycle call
// the daemon makes on SIGTERM, and the assertion is the wire command a
// real detector would receive.
func TestServiceStopSilencesTheSmokeSounderItCanNoLongerBound(t *testing.T) {
	t.Parallel()

	const (
		centralName = "ccu"
		ifaceID     = "ccu-HmIP-RF"
		devAddress  = "0001D3C99ABCDE"
		chAddress   = "0001D3C99ABCDE:1"
		zoneID      = "eg"
	)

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

	svc := newOutputWiringServiceWith(t, reg, zoneID, "Erdgeschoss", engine.ZoneConfig{
		Modes:        map[hmenum.AlarmMode]engine.ModeConfig{hmenum.AlarmModeFull: {}},
		PanicOutputs: engine.OutputPolicy{SmokeSounders: true},
	}, sqlitestore.AlarmOutputRow{
		ID: "swsd1", ZoneID: zoneID, Name: "Rauchmelder",
		Class:       hmenum.AlarmOutputClassSmokeSounder,
		CentralName: centralName, ChannelAddress: chAddress,
	})

	ctx := context.Background()
	if err := svc.Engine().PanicTrigger(ctx, zoneID, false, "tester", "test"); err != nil {
		t.Fatalf("PanicTrigger: %v", err)
	}
	if !writer.sawValue("INTRUSION_ALARM") {
		t.Fatalf("the sounder never fired; commands = %v", writer.values())
	}

	runWithin(t, 5*time.Second, "Service.Stop", func() {
		if err := svc.Stop(ctx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})

	if !writer.sawValue("INTRUSION_ALARM_OFF") {
		t.Fatalf("stopping the service left the smoke sounder latched; commands = %v. The watchdog it "+
			"cancelled was the only bound this class has, so the detectors keep sounding for as long "+
			"as the daemon stays down", writer.values())
	}
}

// recordingCommandWriter records the values written to the wire.
type recordingCommandWriter struct {
	mu     chan struct{}
	seen   []string
	writes []surfaceWrite
}

// surfaceWrite is one write together with the surface its context carried.
type surfaceWrite struct {
	parameter hmenum.Parameter
	value     string
	surface   hmenum.Surface
}

func newRecordingCommandWriter() *recordingCommandWriter {
	return &recordingCommandWriter{mu: make(chan struct{}, 1)}
}

// SetValue implements the custom-data-point writer port.
func (w *recordingCommandWriter) SetValue(
	ctx context.Context, _ string, parameter hmenum.Parameter, value any, _ hmenum.CommandPriority,
) error {
	w.mu <- struct{}{}
	defer func() { <-w.mu }()
	w.seen = append(w.seen, fmt.Sprint(value))
	w.writes = append(w.writes, surfaceWrite{parameter, fmt.Sprint(value), hmreqctx.SurfaceFromContext(ctx)})
	return nil
}

// surfacesOf returns the surfaces of every write of value, in order.
func (w *recordingCommandWriter) surfacesOf(value string) []hmenum.Surface {
	w.mu <- struct{}{}
	defer func() { <-w.mu }()
	var out []hmenum.Surface
	for _, r := range w.writes {
		if r.value == value {
			out = append(out, r.surface)
		}
	}
	return out
}

// waitSurfaces polls until a write of value has been recorded or d passes,
// and returns the surfaces seen (nil on timeout).
func (w *recordingCommandWriter) waitSurfaces(value string, d time.Duration) []hmenum.Surface {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if got := w.surfacesOf(value); len(got) > 0 {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

func (w *recordingCommandWriter) values() []string {
	w.mu <- struct{}{}
	defer func() { <-w.mu }()
	return append([]string(nil), w.seen...)
}

func (w *recordingCommandWriter) sawValue(want string) bool {
	return slices.Contains(w.values(), want)
}

// addSmokeSounder puts an HmIP-SWSD-class smoke detector into the
// central's model, with the smoke-siren custom data point the alarm
// output resolver looks for.
func addSmokeSounder(
	t *testing.T, unit *central.Unit, interfaceID, deviceAddress, channelAddress string,
	writer *recordingCommandWriter,
) {
	t.Helper()
	dev := device.New(device.Config{
		InterfaceID: interfaceID,
		Interface:   hmenum.InterfaceHmIPRF,
		Address:     deviceAddress,
		Model:       "HmIP-SWSD",
	})
	ch := dev.AddChannel(channelAddress, 1, "SMOKE_DETECTOR", hmenum.ParamsetKeyValues)
	cdp := sirencdp.NewSmokeSiren(sirencdp.SmokeSirenConfig{Channel: ch, Writer: writer})
	if cdp == nil {
		t.Fatal("smoke siren custom data point was not constructed")
	}
	ch.SetCustomDataPoint(cdp)
	unit.ModelRegistry.Put(dev)
}

// TestFailedOutputCommandPublishesAlarmHealthOnTheBus pins the health
// fan-out of the output driver through the real composition root.
//
// The service builds its health callback to fan out twice — to the
// daemon health tracker and onto the alarm bus — because the alarm bus
// is what the MQTT panels, the WS/SPA health surface, the webhook and
// the Security domain read. The output manager is the only component
// that produces driver health transitions, so handing it the raw inner
// callback instead leaves every live surface reporting a healthy alarm
// system while a siren failed to fire or refused to stop.
func TestFailedOutputCommandPublishesAlarmHealthOnTheBus(t *testing.T) {
	t.Parallel()

	const zoneID = "og"
	// The central is not registered, so the resolver cannot find the
	// siren's channel and the fire command fails — the driver-level
	// failure this test needs, without a device fake.
	svc := newOutputWiringService(t, zoneID, "Obergeschoss", sqlitestore.AlarmOutputRow{
		ID: "siren1", ZoneID: zoneID, Name: "Sirene",
		Class: hmenum.AlarmOutputClassAcousticSiren,
		// The health event has to reach the bus even before the
		// composition root wires an inner tracker.
		CentralName: "ccu-missing", ChannelAddress: "0001D3C99ABCDE:3",
	})

	got := make(chan hmevent.AlarmHealthChangedEvent, 4)
	unsub := svc.Bus().Subscribe(func(e hmevent.AlarmHealthChangedEvent) {
		select {
		case got <- e:
		default:
		}
	})
	t.Cleanup(unsub)

	if err := svc.Engine().PanicTrigger(context.Background(), zoneID, false, "tester", "test"); err != nil {
		t.Fatalf("PanicTrigger: %v", err)
	}

	select {
	case e := <-got:
		if e.Healthy {
			t.Fatalf("health event reports healthy=%v, want false after a failed output command", e.Healthy)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no AlarmHealthChangedEvent reached the alarm bus after a failed output command")
	}
}
