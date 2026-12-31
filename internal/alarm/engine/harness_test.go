// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// testStart is the harness wall-clock origin — after the engine's
// plausibility epoch so restores trust the clock by default. A
// synctest bubble's clock starts at 2000-01-01, which is before that
// epoch, so newHarness sleeps forward to testStart first; without it
// every restart would silently take the implausible-clock branch.
var testStart = time.Date(2026, 7, 14, 12, 0, 0, 0, time.UTC)

// manualScheduler is a deterministic TimerScheduler: callbacks run
// inline on the test goroutine when run() is called, in deadline
// order. Combined with the bubble clock this gives fully deterministic
// timer assertions. Its deadlines read time.Now, so it must be used
// inside a synctest bubble.
type manualScheduler struct {
	mu     sync.Mutex
	nextID int
	timers map[int]*manualTimer
}

type manualTimer struct {
	deadline time.Time
	fn       func()
}

func newManualScheduler() *manualScheduler {
	return &manualScheduler{timers: map[int]*manualTimer{}}
}

func (s *manualScheduler) Schedule(d time.Duration, fn func()) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := s.nextID
	s.timers[id] = &manualTimer{deadline: time.Now().Add(d), fn: fn}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.timers, id)
	}
}

// run fires every timer due at the current bubble time, inline and in
// deadline order, until none remain due (callbacks may schedule new
// timers that are themselves already due).
func (s *manualScheduler) run() {
	for {
		s.mu.Lock()
		now := time.Now()
		var dueID int
		var due *manualTimer
		for id, t := range s.timers {
			if t.deadline.After(now) {
				continue
			}
			if due == nil || t.deadline.Before(due.deadline) || (t.deadline.Equal(due.deadline) && id < dueID) {
				dueID, due = id, t
			}
		}
		if due == nil {
			s.mu.Unlock()
			return
		}
		delete(s.timers, dueID)
		s.mu.Unlock()
		due.fn()
	}
}

// fireCall records one OutputPort.FireCycle invocation.
type fireCall struct {
	ZoneID   string
	Incident sqlitestore.AlarmIncident
	Opts     engine.FireOptions
}

// stopCall records one OutputPort.StopAll or StopIncident invocation.
type stopCall struct {
	ZoneID     string
	IncidentID int64
	// All tells a zone-wide stop from the stop of one incident.
	All bool
}

// chirpCall records one OutputPort.Chirp invocation.
type chirpCall struct {
	ZoneID string
	Req    engine.ChirpRequest
}

// fakeOutputs records output-port calls and optionally fails them.
type fakeOutputs struct {
	mu    sync.Mutex
	fires []fireCall
	stops []stopCall
	// calls lists fires and stops in the order they arrived, as
	// "fire 3", "stop 3" and "stop all".
	calls   []string
	chirps  []chirpCall
	fireErr error
	stopErr error
}

func (f *fakeOutputs) FireCycle(_ context.Context, zoneID string, inc sqlitestore.AlarmIncident, opts engine.FireOptions) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fires = append(f.fires, fireCall{ZoneID: zoneID, Incident: inc, Opts: opts})
	f.calls = append(f.calls, fmt.Sprintf("fire %d", inc.ID))
	return f.fireErr
}

func (f *fakeOutputs) StopAll(_ context.Context, zoneID string, incidentID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, stopCall{ZoneID: zoneID, IncidentID: incidentID, All: true})
	f.calls = append(f.calls, "stop all")
	return f.stopErr
}

func (f *fakeOutputs) StopIncident(_ context.Context, zoneID string, incidentID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, stopCall{ZoneID: zoneID, IncidentID: incidentID})
	f.calls = append(f.calls, fmt.Sprintf("stop %d", incidentID))
	return f.stopErr
}

func (f *fakeOutputs) Chirp(_ context.Context, zoneID string, req engine.ChirpRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chirps = append(f.chirps, chirpCall{ZoneID: zoneID, Req: req})
	return nil
}

func (f *fakeOutputs) fireCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.fires)
}

func (f *fakeOutputs) stopCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.stops)
}

// callLog returns the fires and stops recorded so far, in order.
func (f *fakeOutputs) callLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeOutputs) lastFire(t *testing.T) fireCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.fires) == 0 {
		t.Fatal("expected at least one FireCycle call")
	}
	return f.fires[len(f.fires)-1]
}

// fakeSink records published events.
type fakeSink struct {
	mu     sync.Mutex
	events []hmevent.Event
}

func (s *fakeSink) Publish(e hmevent.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *fakeSink) stateChanges() []hmevent.AlarmStateChangedEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []hmevent.AlarmStateChangedEvent
	for _, e := range s.events {
		if sc, ok := e.(hmevent.AlarmStateChangedEvent); ok {
			out = append(out, sc)
		}
	}
	return out
}

func (s *fakeSink) countdowns() []hmevent.AlarmCountdownEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []hmevent.AlarmCountdownEvent
	for _, e := range s.events {
		if cd, ok := e.(hmevent.AlarmCountdownEvent); ok {
			out = append(out, cd)
		}
	}
	return out
}

func (s *fakeSink) triggered() []hmevent.AlarmTriggeredEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []hmevent.AlarmTriggeredEvent
	for _, e := range s.events {
		if tr, ok := e.(hmevent.AlarmTriggeredEvent); ok {
			out = append(out, tr)
		}
	}
	return out
}

// fakeJournal records engine journal entries; err fails Append.
type fakeJournal struct {
	mu      sync.Mutex
	entries []engine.JournalEntry
	err     error
}

func (j *fakeJournal) Append(_ context.Context, e engine.JournalEntry) (int64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, e)
	return int64(len(j.entries)), j.err
}

func (j *fakeJournal) events() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]string, 0, len(j.entries))
	for _, e := range j.entries {
		out = append(out, e.Event)
	}
	return out
}

func (j *fakeJournal) all() []engine.JournalEntry {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]engine.JournalEntry(nil), j.entries...)
}

// entriesOfClass returns every recorded entry of one journal class.
func (j *fakeJournal) entriesOfClass(class hmenum.AlarmJournalClass) []engine.JournalEntry {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]engine.JournalEntry, 0, len(j.entries))
	for _, e := range j.entries {
		if e.Class == class {
			out = append(out, e)
		}
	}
	return out
}

// reset drops everything recorded so far, so a test can assert on what
// happens after a setup step rather than filtering it out.
func (j *fakeJournal) reset() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = nil
}

func (j *fakeJournal) has(event string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, e := range j.entries {
		if e.Event == event {
			return true
		}
	}
	return false
}

// coalesced reports whether every entry of event carries the mark that lets the
// journal count repetitions, and that there is one.
func (j *fakeJournal) coalesced(event string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	found := false
	for _, e := range j.entries {
		if e.Event == event {
			if !e.Coalesce {
				return false
			}
			found = true
		}
	}
	return found
}

// fakeReader answers restore-time fresh-value reads from a map keyed
// by sensor ID.
type fakeReader struct {
	mu     sync.Mutex
	active map[string]bool
}

func (r *fakeReader) CurrentActive(_ context.Context, s sqlitestore.AlarmSensorRow) (active, known bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.active[s.ID]
	return v, ok
}

func (r *fakeReader) set(sensorID string, active bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		r.active = map[string]bool{}
	}
	r.active[sensorID] = active
}

// harness bundles a real SQLite store set with fake ports and a
// deterministic scheduler around one engine instance. It lives in one
// synctest bubble ("one life"): everything holding a channel, timer or
// goroutine is created per life, while the SQLite file persists across
// lives (see newHarnessOn).
type harness struct {
	t   *testing.T
	ctx context.Context
	db  *sql.DB

	sched   *manualScheduler
	outputs *fakeOutputs
	sink    *fakeSink
	journal *fakeJournal
	reader  *fakeReader
	// motionReset is optional: tests that exercise the RESET_MOTION
	// pass set it before start(); nil leaves the feature inert.
	motionReset engine.MotionResetPort
	// visibility, validator and logger are optional too. Without a
	// visibility a silent panic is hidden, as it is by default.
	visibility hmenum.DuressVisibility
	validator  engine.CodeValidator
	logger     *slog.Logger

	zones     *sqlitestore.AlarmZoneStore
	sensors   *sqlitestore.AlarmSensorStore
	states    *sqlitestore.AlarmStateStore
	incidents *sqlitestore.AlarmIncidentStore
	runtime   *sqlitestore.AlarmRuntimeStore
	ledger    *sqlitestore.AlarmIncidentSourceStore

	eng *engine.Engine
}

// openMu serialises store Open calls across parallel tests (the goose
// bootstrap writes library-global state).
var openMu sync.Mutex

// migratedSchemaTemplate applies the migration set once per test binary and
// returns the path of a closed, fully migrated database file.
//
// A full goose run costs about a second and cannot run concurrently (see
// openMu), so every harness queued that second behind the same lock — with
// one harness per test that was the bulk of this package's runtime, all of it
// re-deriving a schema that never varies. Deriving it once and copying the
// file gives each test a private database for the price of a file copy.
var migratedSchemaTemplate = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "alarm-engine-schema-template")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "template.db")
	db, err := sqlitestore.Open(context.Background(), sqlitestore.FileDSN(path))
	if err != nil {
		return "", err
	}
	// Closing checkpoints the write-ahead log back into the main file, so
	// the single file copied below carries the whole schema.
	if err := db.Close(); err != nil {
		return "", err
	}
	return path, nil
})

// newHarness opens a fresh database and starts the harness clock at
// testStart. It must be called inside a synctest bubble, before the
// test has slept.
func newHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarnessOn(t, newHarnessDB(t, t.TempDir()))
	time.Sleep(time.Until(testStart))
	return h
}

// newHarnessDB seeds a migrated database file in dir and returns its
// path. It touches no clock, so it may run outside a bubble.
func newHarnessDB(t *testing.T, dir string) string {
	t.Helper()
	templatePath, err := migratedSchemaTemplate()
	if err != nil {
		t.Fatalf("build migrated schema template: %v", err)
	}
	schema, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatalf("read schema template: %v", err)
	}
	path := filepath.Join(dir, "alarm-engine.db")
	if err := os.WriteFile(path, schema, 0o600); err != nil {
		t.Fatalf("seed test db: %v", err)
	}
	return path
}

// newHarnessOn opens the database at path for one life and does NOT
// sleep: the clock stays wherever the bubble put it (2000-01-01 in a
// fresh bubble). A second life over the same file therefore boots with
// a clock before both the project epoch and the persisted timestamps —
// the RTC-less host that starts before NTP. The database handle is
// closed when the bubble's t cleans up, so a file never carries bubble
// state into the next life. Must be called inside a synctest bubble.
func newHarnessOn(t *testing.T, path string) *harness {
	t.Helper()
	if time.Now().Year() != 2000 {
		t.Fatal("newHarness must be called inside a fresh synctest bubble")
	}
	// Open still runs goose; it finds the version table already at the
	// latest revision and applies nothing. The lock stays because that
	// check is goose-internal too.
	openMu.Lock()
	db, err := sqlitestore.Open(context.Background(), sqlitestore.FileDSN(path))
	openMu.Unlock()
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	h := &harness{
		t:         t,
		ctx:       context.Background(),
		db:        db,
		zones:     sqlitestore.NewAlarmZoneStore(db),
		sensors:   sqlitestore.NewAlarmSensorStore(db),
		states:    sqlitestore.NewAlarmStateStore(db),
		incidents: sqlitestore.NewAlarmIncidentStore(db),
		runtime:   sqlitestore.NewAlarmRuntimeStore(db),
		ledger:    sqlitestore.NewAlarmIncidentSourceStore(db),
	}
	h.freshPorts()
	return h
}

// freshPorts replaces the scheduler and all recording fakes —
// used at construction and before every simulated restart so call
// records start clean.
func (h *harness) freshPorts() {
	h.sched = newManualScheduler()
	h.outputs = &fakeOutputs{}
	h.sink = &fakeSink{}
	h.journal = &fakeJournal{}
	if h.reader == nil {
		h.reader = &fakeReader{}
	}
}

// build constructs a new engine on the harness's current ports.
func (h *harness) build() {
	h.t.Helper()
	eng, err := engine.New(engine.Deps{
		Scheduler:    h.sched,
		Zones:        h.zones,
		Sensors:      h.sensors,
		State:        h.states,
		Incidents:    h.incidents,
		Runtime:      h.runtime,
		Outputs:      h.outputs,
		Sink:         h.sink,
		Journal:      h.journal,
		SourceLedger: h.ledger,
		SensorReader: h.reader,
		MotionReset:  h.motionReset,

		DuressVisibility: h.visibility,
		Validator:        h.validator,
		Logger:           h.logger,
	})
	if err != nil {
		h.t.Fatalf("engine.New: %v", err)
	}
	h.eng = eng
}

// start builds and starts the engine.
func (h *harness) start() {
	h.t.Helper()
	h.build()
	if err := h.eng.Start(h.ctx); err != nil {
		h.t.Fatalf("engine.Start: %v", err)
	}
}

// advance moves the bubble clock and runs every due timer callback
// inline.
func (h *harness) advance(d time.Duration) {
	time.Sleep(d)
	h.sched.run()
}

// restart simulates a daemon restart: stop the engine, optionally
// let the clock run on by downtime, and start a fresh engine with
// fresh recording fakes on the same database.
func (h *harness) restart(downtime time.Duration) {
	h.t.Helper()
	h.eng.Stop(h.ctx)
	time.Sleep(downtime)
	h.freshPorts()
	h.start()
}

// mustSnapshot returns the zone snapshot or fails.
func (h *harness) mustSnapshot(zoneID string) engine.ZoneSnapshot {
	h.t.Helper()
	snap, ok := h.eng.Zone(zoneID)
	if !ok {
		h.t.Fatalf("unknown zone %q", zoneID)
	}
	return snap
}

// wantState asserts the zone's state-machine position.
func (h *harness) wantState(zoneID string, want hmenum.AlarmZoneState) {
	h.t.Helper()
	if got := h.mustSnapshot(zoneID).State; got != want {
		h.t.Fatalf("zone %s: state = %s, want %s", zoneID, got, want)
	}
}

// seedZone persists an zone row.
func (h *harness) seedZone(id, name string, cfg engine.ZoneConfig) {
	h.t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		h.t.Fatalf("marshal zone config: %v", err)
	}
	now := testStart.UnixMilli()
	if err := h.zones.Upsert(h.ctx, sqlitestore.AlarmZoneRow{
		ID: id, Name: name, ConfigJSON: string(b), CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		h.t.Fatalf("seed zone: %v", err)
	}
}

// seedSensor persists a sensor row.
func (h *harness) seedSensor(id, zoneID string, typ hmenum.AlarmSensorType, cfg engine.SensorConfig) {
	h.t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		h.t.Fatalf("marshal sensor config: %v", err)
	}
	now := testStart.UnixMilli()
	if err := h.sensors.Upsert(h.ctx, sqlitestore.AlarmSensorRow{
		ID: id, ZoneID: zoneID, CentralName: "ccu-test", InterfaceID: "HmIP-RF",
		ChannelAddress: id + ":1", Parameter: "STATE", SensorType: typ,
		Name: id, ConfigJSON: string(b), CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		h.t.Fatalf("seed sensor: %v", err)
	}
}

// openIncident loads the newest visible open incident of a zone directly
// from the store.
func (h *harness) openIncident(zoneID string) (sqlitestore.AlarmIncident, bool) {
	h.t.Helper()
	open, err := h.incidents.ListOpenByZone(h.ctx, zoneID)
	if err != nil {
		h.t.Fatalf("list open incidents: %v", err)
	}
	if len(open) == 0 || open[0].Hidden {
		return sqlitestore.AlarmIncident{}, false
	}
	return open[0], true
}

// defaultZoneConfig is the standard two-mode test zone: full with all
// delays, perimeter immediate.
func defaultZoneConfig() engine.ZoneConfig {
	return engine.ZoneConfig{
		Modes: map[hmenum.AlarmMode]engine.ModeConfig{
			hmenum.AlarmModeFull: {
				ExitDelaySeconds:  30,
				EntryDelaySeconds: 15,
				TriggerSeconds:    60,
			},
			hmenum.AlarmModePerimeter: {
				TriggerSeconds: 60,
			},
		},
	}
}

// seedStandardZone seeds zone "eg" with a delayed door, an instant
// window, and a motion sensor that participates only in full.
func (h *harness) seedStandardZone() {
	h.t.Helper()
	h.seedZone("eg", "Erdgeschoss", defaultZoneConfig())
	h.seedSensor("door", "eg", hmenum.AlarmSensorTypeDoor, engine.SensorConfig{
		Modes:         []hmenum.AlarmMode{hmenum.AlarmModePerimeter, hmenum.AlarmModeFull},
		UseExitDelay:  true,
		UseEntryDelay: true,
	})
	h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{
		Modes: []hmenum.AlarmMode{hmenum.AlarmModePerimeter, hmenum.AlarmModeFull},
	})
	h.seedSensor("motion", "eg", hmenum.AlarmSensorTypeMotion, engine.SensorConfig{
		Modes:        []hmenum.AlarmMode{hmenum.AlarmModeFull},
		UseExitDelay: true,
	})
}

// armFull arms zone "eg" into full and completes the exit delay.
func (h *harness) armFull() {
	h.t.Helper()
	if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "tester"}); err != nil {
		h.t.Fatalf("arm: %v", err)
	}
	h.advance(30 * time.Second)
	h.wantState("eg", hmenum.AlarmZoneStateArmed)
}

// sortedStrings returns a sorted copy (assertion helper).
func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

// jsonUnmarshal decodes a JSON string (assertion helper).
func jsonUnmarshal(raw string, v any) error { return json.Unmarshal([]byte(raw), v) }

// twoLives runs a daemon life, then a second life over the same
// database file, each in its own synctest bubble.
//
// A fresh bubble's clock starts at 2000-01-01, so the second life boots
// with a clock before the project epoch AND before every timestamp the
// first life persisted: the RTC-less host that starts before NTP. The
// first life sleeps forward to testStart like any harness test; the
// second does not. Only the file crosses the bubbles — the database
// handle, scheduler and recording fakes are per life — and both lives
// have their engine stopped before their bubble ends. life1 must seed
// the zones; life2 must call h.start() itself.
func twoLives(t *testing.T, life1, life2 func(h *harness)) {
	t.Helper()
	path := newHarnessDB(t, t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		h := newHarnessOn(t, path)
		time.Sleep(time.Until(testStart))
		life1(h)
		if h.eng != nil {
			h.eng.Stop(h.ctx)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		h := newHarnessOn(t, path)
		life2(h)
		if h.eng != nil {
			h.eng.Stop(h.ctx)
		}
	})
}
