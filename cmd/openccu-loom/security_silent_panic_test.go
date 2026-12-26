// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm"
	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/i18n"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/internal/security"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

const (
	panicCentral = "ccu"
	panicIface   = "ccu-HmIP-RF"
	panicDevice  = "0001D3C9900001"
	panicChannel = panicDevice + ":1"
	motionDevice = "0001D3C9900002"
	motionChan   = motionDevice + ":1"
	doorDevice   = "0001D3C9900003"
	doorChan     = doorDevice + ":1"
	panicZone    = "eg"
)

// panicStack is the Security & Safety domain the way the daemon builds it:
// alarm engine, domain, MQTT plane, WebSocket hub and REST router, all
// through the composition root's own wiring functions.
type panicStack struct {
	t        *testing.T
	db       *sql.DB
	unit     *central.Unit
	alarmSvc *alarm.Service
	svc      *security.Service
	hub      *ws.Hub
	client   *mqtt.NoopClient
	router   http.Handler
	sensors  *sqlitestore.AlarmSensorStore
	// triggers counts the trigger events of the alarm service, shown and
	// hidden incidents together.
	triggers atomic.Int32
}

type panicStackOptions struct {
	visibility hmenum.DuressVisibility
	silent     bool
	// pressedAtBoot makes the model report the panic sensor active before
	// the domain starts.
	pressedAtBoot bool
	// class files the panic contact under another security class, as the
	// source inventory lets an operator do. Empty keeps the panic class.
	class hmenum.SecurityClass
	// config replaces the stored sensor configuration.
	config string
	// sql runs on the database before the domains start.
	sql string
	// button makes the panic sensor a push button, which has no release,
	// and adds a front door with an entry delay of two seconds.
	button bool
	// smoke files the hazard contact under smoke, so that the domain can
	// place it.
	smoke bool
	// alarmOff switches the alarm engine off in the configuration.
	alarmOff bool
	// after is a stack the new one follows as after a restart of the
	// daemon: it stops there and starts here, on the same database.
	after *panicStack
	// lateModel loads the devices after the domains have started, which is
	// the order of a boot: the CCU answers later than the daemon is up.
	lateModel bool
}

func newPanicStack(t *testing.T, opts panicStackOptions) *panicStack {
	t.Helper()
	ctx := context.Background()
	var db *sql.DB
	if opts.after == nil {
		db = openMigratedTestDB(t, "silent_panic.db")
	} else {
		db = opts.after.db
		_ = opts.after.svc.Stop(ctx)
		_ = opts.after.alarmSvc.Stop(ctx)
	}
	now := time.Now().UnixMilli()

	zoneCfg, err := json.Marshal(engine.ZoneConfig{
		Modes: map[hmenum.AlarmMode]engine.ModeConfig{hmenum.AlarmModeFull: {EntryDelaySeconds: 2}},
	})
	if err != nil {
		t.Fatalf("marshal zone config: %v", err)
	}
	if err := sqlitestore.NewAlarmZoneStore(db).Upsert(ctx, sqlitestore.AlarmZoneRow{
		ID: panicZone, Name: "Erdgeschoss", Slug: panicZone, ConfigJSON: string(zoneCfg),
		CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		t.Fatalf("seed zone: %v", err)
	}
	sensors := sqlitestore.NewAlarmSensorStore(db)
	panicParam := hmenum.ParameterState
	if opts.button {
		panicParam = hmenum.ParameterPressShort
		enrol(t, sensors, "door", doorChan, hmenum.ParameterState, hmenum.AlarmSensorTypeDoor,
			engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}, UseEntryDelay: true})
	}
	enrol(t, sensors, "panic", panicChannel, panicParam, hmenum.AlarmSensorTypePanic,
		engine.SensorConfig{AlwaysOn: true, PanicSilent: opts.silent})
	enrol(t, sensors, "motion", motionChan, hmenum.ParameterState, hmenum.AlarmSensorTypeHazard, engine.SensorConfig{AlwaysOn: true})

	if opts.config != "" {
		if _, err := db.Exec(`UPDATE alarm_sensors SET config_json = ? WHERE id = 'panic'`, opts.config); err != nil {
			t.Fatalf("replace the sensor config: %v", err)
		}
	}
	if opts.sql != "" {
		if _, err := db.Exec(opts.sql); err != nil {
			t.Fatalf("prepare the database: %v", err)
		}
	}
	file := func(channel string, class hmenum.SecurityClass) {
		if err := sqlitestore.NewSecuritySourceStore(db).Upsert(ctx, sqlitestore.SecuritySource{
			CentralName: panicCentral, InterfaceID: panicIface, ChannelAddress: channel,
			Parameter: string(hmenum.ParameterState), Class: string(class), Included: true, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("file the contact under %s: %v", class, err)
		}
	}
	if opts.class != "" {
		file(panicChannel, opts.class)
	}
	if opts.smoke {
		file(motionChan, hmenum.SecurityClassSmoke)
	}

	unit, err := central.New(central.Config{Name: panicCentral})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("register central: %v", err)
	}
	loadModel := func() {
		if opts.button {
			addButton(unit, panicDevice, panicChannel, opts.pressedAtBoot)
			addContact(t, unit, doorDevice, doorChan, false)
		} else {
			addContact(t, unit, panicDevice, panicChannel, opts.pressedAtBoot)
		}
		addContact(t, unit, motionDevice, motionChan, false)
		unit.MarkSouthboundReady()
	}
	if !opts.lateModel {
		loadModel()
	}

	cfg := config.Default()
	cfg.Alarm.DuressVisibility = string(opts.visibility)
	if opts.alarmOff {
		off := false
		cfg.Alarm.Enabled = &off
	}
	// Enabled with no broker URL selects the recording no-op client, so the
	// boot path builds a complete bridge with no network involved.
	cfg.North.MQTT.Enabled = true
	cfg.North.MQTT.BrokerURL = ""
	cfg.North.MQTT.RawEnabled = true

	si, stopShared := wireSharedInfrastructure(ctx, cfg, discardTestLogger(), reg, &reloadDeps{}, nil)
	t.Cleanup(stopShared)
	si.mqttSup.mu.Lock()
	client, ok := si.mqttSup.current.client.(*mqtt.NoopClient)
	si.mqttSup.mu.Unlock()
	if !ok {
		t.Fatal("expected the recording no-op MQTT client")
	}

	cats, err := i18n.NewCatalogs()
	if err != nil {
		t.Fatalf("i18n.NewCatalogs: %v", err)
	}
	s := &panicStack{t: t, db: db, unit: unit, hub: ws.NewHub(), client: client, sensors: sensors}
	s.alarmSvc = wireAlarmService(cfg, reg, db, nil, cats, discardTestLogger())
	s.svc = wireSecurityService(cfg, reg, db, s.alarmSvc, nil, cats, discardTestLogger())
	_, teardown := wireSystemStatusSubscribers(reg, s.hub, si.mqttWiring, si.mqttSup, s.alarmSvc, nil, s.svc, "en", "", discardTestLogger())
	t.Cleanup(teardown)
	wireSecurityIndexRefreshHook(s.alarmSvc, s.svc, discardTestLogger())
	for _, bus := range []*events.Bus{s.alarmSvc.Bus(), s.alarmSvc.CovertBus()} {
		t.Cleanup(bus.Subscribe(func(hmevent.AlarmTriggeredEvent) { s.triggers.Add(1) }))
	}

	if err := s.alarmSvc.Start(ctx); err != nil {
		t.Fatalf("alarm start: %v", err)
	}
	t.Cleanup(func() { _ = s.alarmSvc.Stop(context.Background()) })
	if err := s.svc.Start(ctx); err != nil {
		t.Fatalf("security start: %v", err)
	}
	t.Cleanup(func() { _ = s.svc.Stop(context.Background()) })
	if opts.lateModel {
		loadModel()
		unit.EventBus.Publish(hmevent.CentralSouthboundReadyEvent{Base: hmevent.NewBase(), CentralName: panicCentral})
	}

	identity := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(),
				auth.Identity{Subject: "op", Scheme: auth.SchemeSession, Role: auth.RoleAdmin})))
		})
	}
	s.router = rest.NewRouter(rest.Deps{StartedAt: time.Now(), Alarm: alarmPanelFrom(s.alarmSvc), Security: s.svc, AuthResolve: identity})
	return s
}

// enrol writes one alarm sensor row, as the sensor form does.
func enrol(t *testing.T, store *sqlitestore.AlarmSensorStore, id, channel string,
	param hmenum.Parameter, typ hmenum.AlarmSensorType, cfg engine.SensorConfig,
) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal sensor config: %v", err)
	}
	now := time.Now().UnixMilli()
	if err := store.Upsert(context.Background(), sqlitestore.AlarmSensorRow{
		ID: id, ZoneID: panicZone, CentralName: panicCentral, InterfaceID: panicIface,
		ChannelAddress: channel, Parameter: string(param),
		SensorType: typ, Name: id, ConfigJSON: string(raw), CreatedAtMS: now, UpdatedAtMS: now,
	}); err != nil {
		t.Fatalf("enrol %s: %v", id, err)
	}
}

func addContact(t *testing.T, unit *central.Unit, address, channel string, active bool) {
	t.Helper()
	dev := device.New(device.Config{
		InterfaceID: panicIface, Interface: hmenum.InterfaceHmIPRF, Address: address, Model: "HmIP-FCI1",
	})
	ch := dev.AddChannel(channel, 1, "MULTI_MODE_INPUT_TRANSMITTER", hmenum.ParamsetKeyValues)
	dp := generic.NewBinarySensor(generic.Spec{
		Key: hmtypes.DataPointKey{
			InterfaceID: panicIface, ChannelAddress: channel,
			ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterState),
		},
		Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeBool},
	})
	if active {
		dp.OnWireValue(true)
	}
	ch.Put(dp)
	unit.ModelRegistry.Put(dev)
}

func addButton(unit *central.Unit, address, channel string, pressed bool) {
	dev := device.New(device.Config{
		InterfaceID: panicIface, Interface: hmenum.InterfaceHmIPRF, Address: address, Model: "HmIP-WRC2",
	})
	ch := dev.AddChannel(channel, 1, "KEY_TRANSCEIVER", hmenum.ParamsetKeyValues)
	dp := generic.NewButton(generic.Spec{
		Key: hmtypes.DataPointKey{
			InterfaceID: panicIface, ChannelAddress: channel,
			ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterPressShort),
		},
		Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeAction},
	})
	if pressed {
		dp.OnWireValue(true)
	}
	ch.Put(dp)
	unit.ModelRegistry.Put(dev)
}

// press delivers one press of the panic button. A button never reports a
// release.
func (s *panicStack) press() {
	s.unit.EventBus.Publish(hmevent.DataPointValueChangedEvent{
		Base: hmevent.NewBase(),
		Key: hmtypes.DataPointKey{
			InterfaceID: panicIface, ChannelAddress: panicChannel,
			ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterPressShort),
		},
		OldValue: hmtypes.BoolValue(true),
		NewValue: hmtypes.BoolValue(true),
	})
}

// contact delivers one value of a contact the way the south side does.
func (s *panicStack) contact(channel string, on bool) {
	s.unit.EventBus.Publish(hmevent.DataPointValueChangedEvent{
		Base: hmevent.NewBase(),
		Key: hmtypes.DataPointKey{
			InterfaceID: panicIface, ChannelAddress: channel,
			ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterState),
		},
		OldValue: hmtypes.BoolValue(!on),
		NewValue: hmtypes.BoolValue(on),
	})
}

func (s *panicStack) await(what string, cond func() bool) {
	s.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.t.Fatalf("timed out waiting for %s", what)
}

// securityPublishes returns what the plane wrote to security/<suffix>.
func (s *panicStack) securityPublishes(suffix string) []mqtt.Publication {
	var out []mqtt.Publication
	for _, p := range s.client.Published() {
		if strings.HasSuffix(p.Topic, "/security/"+suffix) {
			out = append(out, p)
		}
	}
	return out
}

type retainedStatus struct {
	Val any            `json:"val"`
	HM  map[string]any `json:"hm"`
}

// retained is what a client that connects now reads from security/<suffix>.
func (s *panicStack) retained(suffix string) retainedStatus {
	s.t.Helper()
	pubs := s.securityPublishes(suffix)
	if len(pubs) == 0 {
		s.t.Fatalf("nothing retained on security/%s", suffix)
	}
	last := pubs[len(pubs)-1]
	if !last.Retain {
		s.t.Fatalf("security/%s is not retained", suffix)
	}
	var st retainedStatus
	if err := json.Unmarshal(last.Payload, &st); err != nil {
		s.t.Fatalf("decode security/%s %q: %v", suffix, last.Payload, err)
	}
	return st
}

// flushPlane raises an engine health problem and waits until the plane has
// published it. The plane works its queue in order, so everything the domain
// announced before is on the broker then, and an absence can be asserted.
func (s *panicStack) flushPlane() {
	s.t.Helper()
	s.alarmSvc.Bus().Publish(hmevent.AlarmHealthChangedEvent{Base: hmevent.NewBase(), Healthy: false})
	s.await("the plane to settle", func() bool {
		pubs := s.securityPublishes("health")
		return len(pubs) > 0 && strings.Contains(string(pubs[len(pubs)-1].Payload), `"val":true`)
	})
}

func (s *panicStack) get(path string, out any) {
	s.t.Helper()
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1"+path, http.NoBody))
	if rr.Code != http.StatusOK {
		s.t.Fatalf("GET %s = %d %s", path, rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
		s.t.Fatalf("decode %s: %v", path, err)
	}
}

func (s *panicStack) panicClass(snap hmapi.SecuritySnapshot) hmapi.SecurityClassState {
	s.t.Helper()
	for i := range snap.Classes {
		if snap.Classes[i].Class == string(hmenum.SecurityClassPanic) {
			return snap.Classes[i]
		}
	}
	s.t.Fatalf("no panic class in the snapshot: %+v", snap.Classes)
	return hmapi.SecurityClassState{}
}

func (s *panicStack) panicSource() hmapi.SecuritySourceView {
	s.t.Helper()
	var views []hmapi.SecuritySourceView
	s.get("/security/sources", &views)
	for i := range views {
		if views[i].ChannelAddress == panicChannel {
			return views[i]
		}
	}
	s.t.Fatalf("the panic sensor is missing from the inventory: %+v", views)
	return hmapi.SecuritySourceView{}
}

// securityBroadcasts returns every WebSocket broadcast of the domain.
func (s *panicStack) securityBroadcasts() []ws.Event {
	return s.hub.Replay(0, func(topic string) bool { return strings.HasPrefix(topic, "security.") }).Events
}

// expectShown checks that every surface shows the panic.
func (s *panicStack) expectShown() {
	s.t.Helper()
	var snap hmapi.SecuritySnapshot
	s.get("/security", &snap)
	if c := s.panicClass(snap); !c.Active || len(c.Sources) != 1 || c.Known != 1 || c.Since.IsZero() {
		s.t.Errorf("REST panic class = %+v, want it active with its source", c)
	}
	if snap.Severity != string(hmenum.SeverityForClass(hmenum.SecurityClassPanic)) {
		s.t.Errorf("REST severity = %q, want the one of a panic", snap.Severity)
	}
	if src := s.panicSource(); !src.Active {
		s.t.Errorf("inventory row = %+v, want it active", src)
	}
	if st := s.retained("class/panic"); st.Val != true {
		s.t.Errorf("retained class/panic = %+v, want true", st)
	}
	if st := s.retained("alarm"); st.Val != true {
		s.t.Errorf("retained alarm = %+v, want true", st)
	}
}

// expectNothingShown checks that no surface tells the panic from a quiet day.
func (s *panicStack) expectNothingShown() {
	s.t.Helper()
	var snap hmapi.SecuritySnapshot
	s.get("/security", &snap)
	if c := s.panicClass(snap); c.Active || len(c.Sources) != 0 || len(c.Centrals) != 0 || !c.Since.IsZero() || c.Known != 1 {
		s.t.Errorf("REST panic class = %+v, want it inactive with one known source", c)
	}
	if snap.LastAlarm != nil {
		s.t.Errorf("REST last alarm = %+v, want none", snap.LastAlarm)
	}
	for i := range snap.Zones {
		z := &snap.Zones[i]
		if z.State == string(hmenum.AlarmZoneStateTriggered) || len(z.Sources) != 0 || z.IncidentID != 0 || !z.Since.IsZero() {
			s.t.Errorf("REST zone = %+v, want no trace of the incident", *z)
		}
	}
	if src := s.panicSource(); src.Active || !src.Since.IsZero() {
		s.t.Errorf("inventory row = %+v, want it inactive", src)
	}
	if st := s.retained("class/panic"); st.Val != false || st.HM["known"] != float64(1) {
		s.t.Errorf("retained class/panic = %+v, want false with one known source", st)
	}
	if st := s.retained("alarm"); st.Val != false {
		s.t.Errorf("retained alarm = %+v, want false", st)
	}
	if st := s.retained("zone/" + panicZone); st.Val != float64(0) || st.HM["zone_state"] == string(hmenum.AlarmZoneStateTriggered) {
		s.t.Errorf("retained zone = %+v, want no trace of the incident", st)
	}
	for _, p := range s.client.Published() {
		if p.Retain && strings.Contains(p.Topic, "/security/") &&
			(strings.Contains(string(p.Payload), panicChannel) || strings.HasSuffix(p.Topic, "/last_alarm")) {
			s.t.Errorf("retained %s tells about the panic: %s", p.Topic, p.Payload)
		}
	}
}

// TestSilentPanicStaysOffTheSecurityPlane drives a silent panic sensor from
// its wire event to every surface of the Security & Safety domain, once per
// visibility level, and an ordinary panic sensor as the control.
//
// The policy used to gate the rendered report alone. The class, the zone, the
// folded state and the alarm flag were published, retained, before it was
// asked, so a wall tablet showed the panic it was configured to hide.
func TestSilentPanicStaysOffTheSecurityPlane(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		visibility hmenum.DuressVisibility
		silent     bool
		shown      bool
		reported   bool
	}{
		{"hidden", hmenum.DuressVisibilityHidden, true, false, false},
		{"notify_only", hmenum.DuressVisibilityNotifyOnly, true, false, true},
		{"full", hmenum.DuressVisibilityFull, true, true, true},
		{"loud sensor under hidden", hmenum.DuressVisibilityHidden, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newPanicStack(t, panicStackOptions{visibility: tc.visibility, silent: tc.silent})
			s.await("the first class publish", func() bool { return len(s.securityPublishes("class/panic")) > 0 })
			before := len(s.securityBroadcasts())

			s.contact(panicChannel, true)

			s.await("the alarm engine to trigger", func() bool { return s.triggers.Load() > 0 })
			if z, ok := s.alarmSvc.Engine().Zone(panicZone); !ok || (z.State == hmenum.AlarmZoneStateTriggered) != tc.shown {
				t.Fatalf("engine zone = %+v, want it triggered=%v", z, tc.shown)
			}
			if tc.shown {
				s.await("the panic class on the broker", func() bool { return s.retained("class/panic").Val == true })
				s.expectShown()
				s.await("the last alarm on the broker", func() bool { return len(s.securityPublishes("last_alarm")) > 0 })
			} else {
				if got := s.securityBroadcasts(); len(got) != before {
					t.Errorf("the panic caused %d WebSocket broadcasts: %+v", len(got)-before, got[before:])
				}
			}

			// Releasing the button and disarming ends the episode, and its
			// end must tell no more than its beginning did.
			s.contact(panicChannel, false)
			if err := s.alarmSvc.Engine().DisarmByOperator(context.Background(), panicZone, "op", engine.CodeSourceRESTOperator, "", true); err != nil {
				t.Fatalf("disarm: %v", err)
			}
			s.flushPlane()
			if !tc.shown {
				s.expectNothingShown()
			}

			reports := s.securityPublishes("event")
			if tc.reported != (len(reports) > 0) {
				t.Errorf("%d reports on the event topic, want reported=%v", len(reports), tc.reported)
			}
			for _, p := range reports {
				if p.Retain {
					t.Errorf("report is retained: %s", p.Payload)
				}
			}
			if !tc.reported {
				return
			}
			// One report for the start and one for the end, and none that
			// calls the panic an intrusion as well.
			lines := make([]string, 0, len(reports))
			for _, p := range reports {
				lines = append(lines, s.line("event", p.Payload))
			}
			if got, want := brief(lines, "event_type", "val", "class"), []string{"event triggered panic", "event cleared panic"}; !slices.Equal(got, want) {
				t.Errorf("reports = %q, want %q", got, want)
			}
			if !strings.Contains(lines[0], panicChannel) {
				t.Errorf("the report names no source: %s", lines[0])
			}
		})
	}
}

// TestSilentPanicActiveAtBootStaysOffTheSecurityPlane covers the other way an
// activation enters the domain: the model already reports it when the index
// is built, and no wire event follows.
func TestSilentPanicActiveAtBootStaysOffTheSecurityPlane(t *testing.T) {
	t.Parallel()
	for _, vis := range []hmenum.DuressVisibility{
		hmenum.DuressVisibilityHidden, hmenum.DuressVisibilityNotifyOnly, hmenum.DuressVisibilityFull,
	} {
		t.Run(vis.String(), func(t *testing.T) {
			t.Parallel()
			s := newPanicStack(t, panicStackOptions{visibility: vis, silent: true, pressedAtBoot: true})
			if vis == hmenum.DuressVisibilityFull {
				s.await("the panic class on the broker", func() bool {
					return len(s.securityPublishes("class/panic")) > 0 && s.retained("class/panic").Val == true
				})
				s.expectShown()
				return
			}
			s.flushPlane()
			s.expectNothingShown()
		})
	}
}

// TestAnOldPressIsNoActivation starts the domain next to a button whose last
// press is still in the model. A button has no release, so that value says
// nothing about now.
func TestAnOldPressIsNoActivation(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{visibility: hmenum.DuressVisibilityFull, button: true, pressedAtBoot: true})
	s.await("the panic class on the broker", func() bool { return len(s.securityPublishes("class/panic")) > 0 })
	if st := s.retained("class/panic"); st.Val != false || s.panicSource().Active {
		t.Errorf("class = %+v, source = %+v, want both inactive", st, s.panicSource())
	}
}

// TestLoudAlarmNamesNoSilentPanicSource runs a silent panic into an incident
// that is on show already, and the other way round. The loud half has to show
// as always; the covert half must not appear next to it.
func TestLoudAlarmNamesNoSilentPanicSource(t *testing.T) {
	t.Parallel()
	for _, order := range [][2]string{{motionChan, panicChannel}, {panicChannel, motionChan}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			t.Parallel()
			s := newPanicStack(t, panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, silent: true})
			for i, ch := range order {
				s.contact(ch, true)
				s.await("the alarm engine to take the source", func() bool { return int(s.triggers.Load()) == i+1 })
			}
			s.flushPlane()

			st := s.retained("zone/" + panicZone)
			if st.Val != float64(1) || st.HM["zone_state"] != string(hmenum.AlarmZoneStateTriggered) {
				t.Errorf("retained zone = %+v, want it triggered by one source", st)
			}
			for _, p := range s.client.Published() {
				if p.Retain && strings.Contains(p.Topic, "/security/") && strings.Contains(string(p.Payload), panicChannel) {
					t.Errorf("retained %s names the covert source: %s", p.Topic, p.Payload)
				}
			}
		})
	}
}

// TestAShownPanicLastsAsLongAsItsAlarm raises a panic by each way there is.
// The class, the severity and the alarm status have to stand as long as the
// alarm runs, also across a restart, and end with it: neither with the
// press, which no button takes back, nor never.
func TestAShownPanicLastsAsLongAsItsAlarm(t *testing.T) {
	t.Parallel()
	button := func(s *panicStack) { s.press() }
	key := func(s *panicStack) {
		if err := s.alarmSvc.Engine().PanicTrigger(s.t.Context(), panicZone, false, "Fernbedienung", engine.CodeSourceRemote); err != nil {
			s.t.Fatalf("panic key: %v", err)
		}
	}
	contact := func(s *panicStack) {
		s.contact(panicChannel, true)
		s.contact(panicChannel, false)
	}
	for _, tc := range []struct {
		name  string
		opts  panicStackOptions
		raise func(*panicStack)
		// sources is how many data points the class names.
		sources int
	}{
		{"loud button", panicStackOptions{visibility: hmenum.DuressVisibilityHidden, button: true}, button, 1},
		{"silent button under full", panicStackOptions{visibility: hmenum.DuressVisibilityFull, button: true, silent: true}, button, 1},
		{"contact let go at once", panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly}, contact, 1},
		{"panic key", panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly}, key, 0},
		{"panic key during a smoke alarm", panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly}, func(s *panicStack) {
			s.contact(motionChan, true)
			s.await("the smoke alarm", func() bool { return s.triggers.Load() == 1 })
			key(s)
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newPanicStack(t, tc.opts)
			want := func(when string, active bool) {
				t.Helper()
				s.await(when+" on the broker", func() bool {
					return len(s.securityPublishes("class/panic")) > 0 && s.retained("class/panic").Val == active &&
						s.retained("alarm").Val == active
				})
				var snap hmapi.SecuritySnapshot
				s.get("/security", &snap)
				c := s.panicClass(snap)
				if c.Active != active || c.Since.IsZero() == active || (active && len(c.Sources) != tc.sources) {
					t.Errorf("%s: panic class = %+v, want active %v with %d sources", when, c, active, tc.sources)
				}
				if loud := snap.Severity == string(hmenum.SeverityForClass(hmenum.SecurityClassPanic)); loud != active {
					t.Errorf("%s: severity = %q", when, snap.Severity)
				}
			}
			announced := func() (out []bool) {
				for _, e := range s.securityBroadcasts() {
					if raw, _ := json.Marshal(e.Payload); e.Type == "security.class_changed" && strings.Contains(string(raw), `"class":"panic"`) {
						out = append(out, strings.Contains(string(raw), `"active":true`))
					}
				}
				return out
			}

			tc.raise(s)
			want("during the alarm", true)
			if got := announced(); len(got) == 0 || slices.Contains(got, false) {
				t.Errorf("class changes = %v, want the panic to begin and not to end", got)
			}
			opts := tc.opts
			opts.after = s
			s = newPanicStack(t, opts)
			want("after the restart", true)
			s.contact(motionChan, false)
			if err := s.alarmSvc.Engine().DisarmByOperator(t.Context(), panicZone, "anna", engine.CodeSourceRESTOperator, "", true); err != nil {
				t.Fatalf("disarm: %v", err)
			}
			want("after the alarm", false)
			if got := announced(); !slices.Equal(got, []bool{false}) {
				t.Errorf("class changes = %v, want the end of the panic", got)
			}
		})
	}
}

// TestARunningAlarmIsKnownAfterARestart restarts during a smoke alarm that
// a panic key joined, with the devices arriving last. The zone shows the
// alarm with its source in the right class, and nobody is told again.
func TestARunningAlarmIsKnownAfterARestart(t *testing.T) {
	t.Parallel()
	opts := panicStackOptions{visibility: hmenum.DuressVisibilityFull, smoke: true}
	s := newPanicStack(t, opts)
	s.contact(motionChan, true)
	s.await("the smoke alarm", func() bool { return s.triggers.Load() == 1 })
	if err := s.alarmSvc.Engine().PanicTrigger(t.Context(), panicZone, false, "Fernbedienung", engine.CodeSourceRemote); err != nil {
		t.Fatalf("panic key: %v", err)
	}
	opts.after, opts.lateModel = s, true
	s = newPanicStack(t, opts)
	zone := func() hmapi.SecurityZoneState {
		var snap hmapi.SecuritySnapshot
		s.get("/security", &snap)
		if !s.panicClass(snap).Active {
			t.Error("the panic is over after the restart")
		}
		return snap.Zones[0]
	}
	s.await("the class of the smoke detector", func() bool { return len(zone().ByClass["smoke"]) == 1 })
	if z := zone(); z.State != string(hmenum.AlarmZoneStateTriggered) || z.IncidentID != 1 || len(z.Sources) != 1 {
		t.Errorf("zone = %+v, want it triggered by the smoke detector", z)
	}
	s.flushPlane()
	if again := s.securityPublishes("event"); len(again) != 0 {
		t.Errorf("reported again after the restart: %s", again[0].Payload)
	}
}

// TestAHiddenPanicMovesNoClassAcrossARestart restarts during a hidden
// panic. What the alarm engine hands over afterwards must not name it.
func TestAHiddenPanicMovesNoClassAcrossARestart(t *testing.T) {
	t.Parallel()
	opts := panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, button: true, silent: true}
	s := newPanicStack(t, opts)
	s.press()
	s.await("the alarm engine to take the press", func() bool { return s.triggers.Load() == 1 })
	opts.after = s
	s = newPanicStack(t, opts)
	open, err := sqlitestore.NewAlarmIncidentStore(s.db).ListOpenByZone(t.Context(), panicZone)
	if err != nil || len(open) != 1 || !open[0].Hidden {
		t.Fatalf("open incidents after the restart = %+v (%v), want the hidden one", open, err)
	}
	s.flushPlane()
	var snap hmapi.SecuritySnapshot
	s.get("/security", &snap)
	if c := s.panicClass(snap); c.Active || s.retained("class/panic").Val != false || s.retained("alarm").Val != false {
		t.Errorf("the hidden panic shows after the restart: %+v", snap)
	}
	for _, z := range snap.Zones {
		if z.State == string(hmenum.AlarmZoneStateTriggered) || z.IncidentID != 0 || len(z.Sources) != 0 {
			t.Errorf("the hidden panic shows in the zone after the restart: %+v", z)
		}
	}
}

// TestAPanicKeyIsReportedDuringASmokeAlarm presses the panic key of a
// remote control, which is no data point, while a smoke alarm runs. Its
// call has to go out like that of a button, once, and end with the alarm.
func TestAPanicKeyIsReportedDuringASmokeAlarm(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{visibility: hmenum.DuressVisibilityFull, smoke: true})
	var mu sync.Mutex
	var reports []string
	t.Cleanup(s.svc.Bus().Subscribe(func(e hmevent.SecurityNotificationEvent) {
		mu.Lock()
		defer mu.Unlock()
		reports = append(reports, string(e.Verb)+" "+string(e.Class)+" "+e.Args["sensors"])
	}))
	eng := s.alarmSvc.Engine()
	s.contact(motionChan, true)
	s.await("the smoke alarm", func() bool { return s.triggers.Load() == 1 })
	for range 2 {
		if err := eng.PanicTrigger(t.Context(), panicZone, false, "Fernbedienung", engine.CodeSourceRemote); err != nil {
			t.Fatalf("panic key: %v", err)
		}
	}
	if err := eng.DisarmByOperator(t.Context(), panicZone, "anna", engine.CodeSourceRESTOperator, "", true); err != nil {
		t.Fatalf("disarm: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"triggered smoke " + motionChan, "triggered panic Fernbedienung", "cleared panic Fernbedienung"}
	if !slices.Equal(reports, want) || s.triggers.Load() != 2 {
		t.Errorf("reports = %q after %d trigger events, want %q after 2", reports, s.triggers.Load(), want)
	}
}

// TestMarkingAnActivePanicSensorSilentTakesItOffThePlane changes the flag
// while the sensor is active. No value change follows, so the index rebuild
// alone has to take the retained activation back, and to restore it with its
// start time when the flag is cleared again.
func TestMarkingAnActivePanicSensorSilentTakesItOffThePlane(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{visibility: hmenum.DuressVisibilityHidden, pressedAtBoot: true})
	classOnBroker := func(want bool) func() bool {
		return func() bool {
			return len(s.securityPublishes("class/panic")) > 0 && s.retained("class/panic").Val == want
		}
	}
	setSilent := func(silent bool) {
		t.Helper()
		enrol(t, s.sensors, "panic", panicChannel, hmenum.ParameterState, hmenum.AlarmSensorTypePanic,
			engine.SensorConfig{AlwaysOn: true, PanicSilent: silent})
		if err := s.svc.RebuildIndex(context.Background()); err != nil {
			t.Fatalf("RebuildIndex: %v", err)
		}
	}
	s.await("the loud panic on the broker", classOnBroker(true))

	setSilent(true)
	s.await("the panic to leave the broker", classOnBroker(false))
	s.flushPlane()
	if st := s.retained("alarm"); st.Val != false {
		t.Errorf("retained alarm = %+v, want false", st)
	}

	setSilent(false)
	s.await("the panic to return", classOnBroker(true))
	if since, _ := s.retained("class/panic").HM["since_ms"].(float64); since == 0 {
		t.Error("the returning panic carries no start time")
	}
}

// TestOnlyAReadableSilentPanicIsWithheld covers the two enrolments that look
// silent and must be shown. An operator who files the panic contact under
// smoke has made it a smoke detector. And a configuration nobody can read
// marks nothing as silent: the alarm engine skips that sensor, so the
// security plane is the only surface left to report it.
func TestOnlyAReadableSilentPanicIsWithheld(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		opts  panicStackOptions
		class hmenum.SecurityClass
	}{
		{"filed under smoke", panicStackOptions{silent: true, class: hmenum.SecurityClassSmoke}, hmenum.SecurityClassSmoke},
		{"unreadable configuration", panicStackOptions{config: `{"panic_silent":`}, hmenum.SecurityClassPanic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.opts.visibility = hmenum.DuressVisibilityHidden
			s := newPanicStack(t, tc.opts)
			s.contact(panicChannel, true)
			s.await("the plane to report the contact", func() bool {
				pubs := s.securityPublishes("class/" + string(tc.class))
				return len(pubs) > 0 && strings.Contains(string(pubs[len(pubs)-1].Payload), `"val":true`)
			})
			if st := s.retained("class/" + string(tc.class)); st.Val != true {
				t.Fatalf("retained class/%s = %+v, want true", tc.class, st)
			}
		})
	}
}
