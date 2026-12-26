// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// This file covers the notes/concepts/alarm-concept.md §13.4 forwarding gap:
// Outbound.SetAlarmBuses wires the daemon-level alarm event bus so state
// changes, triggers, journal entries, health transitions, reminders and
// the silent duress fan-out reach the webhook endpoint under their own
// EventType strings, riding the existing allow-list. A fake bus (no
// registry, no real central) is enough — subscribeAlarm only needs
// *events.Bus, not a live central.

// alarmOutboundFixture builds an Outbound with an empty registry (no
// per-central subscriptions) wired to a standalone alarm bus via
// SetAlarmBuses, started against a fake transport.
func alarmOutboundFixture(t *testing.T, ft *fakeTransport) (*Outbound, *events.Bus) {
	t.Helper()
	reg := central.NewRegistry()
	bus := events.NewBus()
	cfg := config.NorthWebhook{Enabled: true, URL: "http://hook.test"}
	o := NewOutbound(
		reg, cfg, nil,
		WithHTTPClient(&http.Client{Transport: ft}),
		WithBackoff(instantBackoff()),
	)
	o.SetAlarmBuses(bus, nil)
	if err := o.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = o.Stop(context.Background()) })
	return o, bus
}

// alarmEnvelope decodes one recorded POST body into the envelope shape
// plus its nested alarm detail, for field-by-field assertions.
func alarmEnvelope(t *testing.T, r recorded) (ev envelope, payload map[string]any) {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(r.body, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v (raw=%s)", err, r.body)
	}
	var detail map[string]any
	if len(env.Alarm) > 0 {
		if err := json.Unmarshal(env.Alarm, &detail); err != nil {
			t.Fatalf("unmarshal alarm detail: %v (raw=%s)", err, env.Alarm)
		}
	}
	return env, detail
}

// TestOutboundForwardsAlarmStateChanged covers the baseline alarm-plane
// shape: no `central` field (zones are daemon-level), the event type
// header matches the hmevent EventType string, and the nested `alarm`
// detail carries the zone/state transition.
func TestOutboundForwardsAlarmStateChanged(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		_, bus := alarmOutboundFixture(t, ft)

		bus.Publish(hmevent.AlarmStateChangedEvent{
			Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg", ZoneName: "Erdgeschoss",
			From: hmenum.AlarmZoneStateDisarmed, To: hmenum.AlarmZoneStateArmed,
			Mode: hmenum.AlarmModeFull, ChangedBy: "op1", Source: "rest-operator",
		})
		waitForCount(t, ft, 1)

		r := ft.get(0)
		if got := r.header.Get("X-OpenCCU-Event"); got != string(hmevent.EventTypeAlarmStateChanged) {
			t.Errorf("X-OpenCCU-Event = %q, want %q", got, hmevent.EventTypeAlarmStateChanged)
		}
		env, detail := alarmEnvelope(t, r)
		if env.Central != "" {
			t.Errorf("central = %q, want empty (zones are daemon-level)", env.Central)
		}
		if env.Event != string(hmevent.EventTypeAlarmStateChanged) {
			t.Errorf("event = %q, want %q", env.Event, hmevent.EventTypeAlarmStateChanged)
		}
		if want := time.Now().UTC().Format(time.RFC3339); env.TS != want {
			t.Errorf("ts = %q, want %q", env.TS, want)
		}
		if detail["zone_id"] != "eg" || detail["from_state"] != "disarmed" || detail["to_state"] != "armed" {
			t.Errorf("alarm detail = %+v, want zone_id=eg from_state=disarmed to_state=armed", detail)
		}
		if detail["changed_by"] != "op1" || detail["source"] != "rest-operator" {
			t.Errorf("alarm detail = %+v, want changed_by=op1 source=rest-operator", detail)
		}
	})
}

// TestOutboundForwardsAlarmTriggered covers the trigger-plane shape,
// including the sensor cause fields.
func TestOutboundForwardsAlarmTriggered(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		_, bus := alarmOutboundFixture(t, ft)

		bus.Publish(hmevent.AlarmTriggeredEvent{
			Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg", ZoneName: "Erdgeschoss",
			IncidentID: 42, SensorID: "window", SensorName: "Window", Cause: "sensor", Mode: hmenum.AlarmModeFull,
		})
		waitForCount(t, ft, 1)

		r := ft.get(0)
		if got := r.header.Get("X-OpenCCU-Event"); got != string(hmevent.EventTypeAlarmTriggered) {
			t.Errorf("X-OpenCCU-Event = %q, want %q", got, hmevent.EventTypeAlarmTriggered)
		}
		_, detail := alarmEnvelope(t, r)
		if detail["sensor_id"] != "window" || detail["cause"] != "sensor" {
			t.Errorf("alarm detail = %+v, want sensor_id=window cause=sensor", detail)
		}
		if v, ok := detail["incident_id"].(float64); !ok || int64(v) != 42 {
			t.Errorf("incident_id = %v, want 42", detail["incident_id"])
		}
	})
}

// TestOutboundForwardsAlarmDuress is the security-relevant case §11
// calls out explicitly as a webhook duress sink: the silent fan-out
// must still reach the webhook endpoint (unlike the WS surface, which
// never broadcasts it) and never carry the code's secret — only the
// resolved identity and the verb it accompanied.
func TestOutboundForwardsAlarmDuress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		_, bus := alarmOutboundFixture(t, ft)

		bus.Publish(hmevent.AlarmDuressEvent{
			Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg", ZoneName: "Erdgeschoss",
			Verb: "disarm", By: "Under Duress", Source: "mqtt", IncidentID: 7,
		})
		waitForCount(t, ft, 1)

		r := ft.get(0)
		if got := r.header.Get("X-OpenCCU-Event"); got != string(hmevent.EventTypeAlarmDuress) {
			t.Errorf("X-OpenCCU-Event = %q, want %q", got, hmevent.EventTypeAlarmDuress)
		}
		_, detail := alarmEnvelope(t, r)
		if detail["verb"] != "disarm" || detail["changed_by"] != "Under Duress" || detail["source"] != "mqtt" {
			t.Errorf("alarm detail = %+v, want verb=disarm changed_by=%q source=mqtt", detail, "Under Duress")
		}
		for _, secretKey := range []string{"code", "pin", "hash"} {
			if _, has := detail[secretKey]; has {
				t.Errorf("duress payload leaks a %q field: %+v", secretKey, detail)
			}
		}
	})
}

// TestOutboundForwardsAlarmReminder covers the §15 row-19 schedule
// reminder plane.
func TestOutboundForwardsAlarmReminder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		_, bus := alarmOutboundFixture(t, ft)

		bus.Publish(hmevent.AlarmReminderEvent{
			Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg", ZoneName: "Erdgeschoss", Mode: hmenum.AlarmModeFull,
		})
		waitForCount(t, ft, 1)

		r := ft.get(0)
		if got := r.header.Get("X-OpenCCU-Event"); got != string(hmevent.EventTypeAlarmReminder) {
			t.Errorf("X-OpenCCU-Event = %q, want %q", got, hmevent.EventTypeAlarmReminder)
		}
		_, detail := alarmEnvelope(t, r)
		if detail["zone_id"] != "eg" || detail["mode"] != "full" {
			t.Errorf("alarm detail = %+v, want zone_id=eg mode=full", detail)
		}
	})
}

// TestOutboundForwardsAlarmNotification covers the notification plane
// (notes/concepts/alarm-concept.md §7): an enrolled notification output firing
// with Webhook=true forwards under alarm_panel.notification, carrying
// the output identity in the nested detail.
func TestOutboundForwardsAlarmNotification(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		_, bus := alarmOutboundFixture(t, ft)

		bus.Publish(hmevent.AlarmNotificationEvent{
			Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg", ZoneName: "Erdgeschoss",
			OutputID: "notify1", OutputName: "Doorbell", IncidentID: 9, Mode: hmenum.AlarmModeFull,
			MQTT: true, Webhook: true,
		})
		waitForCount(t, ft, 1)

		r := ft.get(0)
		if got := r.header.Get("X-OpenCCU-Event"); got != string(hmevent.EventTypeAlarmNotification) {
			t.Errorf("X-OpenCCU-Event = %q, want %q", got, hmevent.EventTypeAlarmNotification)
		}
		_, detail := alarmEnvelope(t, r)
		if detail["output_id"] != "notify1" || detail["output_name"] != "Doorbell" {
			t.Errorf("alarm detail = %+v, want output_id=notify1 output_name=Doorbell", detail)
		}
		if detail["zone_id"] != "eg" || detail["mode"] != "full" {
			t.Errorf("alarm detail = %+v, want zone_id=eg mode=full", detail)
		}
		if v, ok := detail["incident_id"].(float64); !ok || int64(v) != 9 {
			t.Errorf("incident_id = %v, want 9", detail["incident_id"])
		}
	})
}

// TestOutboundSkipsAlarmNotificationWhenWebhookDisabled covers the
// per-output plane opt-out: Webhook=false must never enqueue a
// delivery, even though the output fired (and the MQTT plane is
// enabled for the same event).
func TestOutboundSkipsAlarmNotificationWhenWebhookDisabled(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		_, bus := alarmOutboundFixture(t, ft)

		bus.Publish(hmevent.AlarmNotificationEvent{
			Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg", ZoneName: "Erdgeschoss",
			OutputID: "notify1", OutputName: "Doorbell", IncidentID: 9, Mode: hmenum.AlarmModeFull,
			MQTT: true, Webhook: false,
		})

		synctest.Wait()
		if ft.count() != 0 {
			t.Fatalf("POST count = %d, want 0 (Webhook=false must not enqueue a delivery)", ft.count())
		}
	})
}

// TestOutboundAlarmEventTypeFilterAppliesToAlarmPlane asserts the alarm
// plane rides the same event-type allow-list as the datapoint/system
// planes: an operator who allow-lists only alarm_panel.triggered never
// receives a state-changed delivery.
func TestOutboundAlarmEventTypeFilterAppliesToAlarmPlane(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		reg := central.NewRegistry()
		bus := events.NewBus()
		cfg := config.NorthWebhook{
			Enabled: true, URL: "http://hook.test",
			Events: []string{string(hmevent.EventTypeAlarmTriggered)},
		}
		o := NewOutbound(reg, cfg, nil, WithHTTPClient(&http.Client{Transport: ft}), WithBackoff(instantBackoff()))
		o.SetAlarmBuses(bus, nil)
		if err := o.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() { _ = o.Stop(context.Background()) })

		bus.Publish(hmevent.AlarmStateChangedEvent{Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg"})
		bus.Publish(hmevent.AlarmTriggeredEvent{Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg"})
		waitForCount(t, ft, 1)

		// Give a filtered-out delivery a moment it could have arrived in.
		synctest.Wait()
		if ft.count() != 1 {
			t.Fatalf("POST count = %d, want exactly 1 (state_changed must be filtered out)", ft.count())
		}
		if got := ft.get(0).header.Get("X-OpenCCU-Event"); got != string(hmevent.EventTypeAlarmTriggered) {
			t.Errorf("delivered event = %q, want %q", got, hmevent.EventTypeAlarmTriggered)
		}
	})
}

// TestOutboundStopUnsubscribesAlarmBus asserts Stop tears down the
// alarm-plane subscription too, not just the per-central ones — a
// published event after Stop must never enqueue a delivery.
func TestOutboundStopUnsubscribesAlarmBus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		o, bus := alarmOutboundFixture(t, ft)

		if err := o.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		bus.Publish(hmevent.AlarmStateChangedEvent{Base: hmevent.NewBaseAt(fixedNow), ZoneID: "eg"})

		synctest.Wait()
		if ft.count() != 0 {
			t.Fatalf("POST count after Stop = %d, want 0", ft.count())
		}
	})
}

// TestOutboundForwardsHiddenIncidents hands the bridge both alarm buses and
// checks that the three event types of a hidden incident are delivered from
// the covert one with the ordinary payload, until Stop.
func TestOutboundForwardsHiddenIncidents(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ft := &fakeTransport{}
		covert := events.NewBus()
		o := NewOutbound(
			central.NewRegistry(), config.NorthWebhook{Enabled: true, URL: "http://hook.test"}, nil,
			WithHTTPClient(&http.Client{Transport: ft}), WithBackoff(instantBackoff()),
		)
		o.SetAlarmBuses(events.NewBus(), covert)
		if err := o.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		base := hmevent.NewBaseAt(fixedNow)
		covert.Publish(hmevent.AlarmTriggeredEvent{Base: base, ZoneID: "eg", IncidentID: -1, Covert: true})
		covert.Publish(hmevent.AlarmStateChangedEvent{Base: base, ZoneID: "eg", IncidentID: -1, Covert: true})
		covert.Publish(hmevent.AlarmNotificationEvent{Base: base, ZoneID: "eg", IncidentID: -1, Webhook: true, Covert: true})
		waitForCount(t, ft, 3)

		got := map[string]bool{}
		for i := range ft.count() {
			env, detail := alarmEnvelope(t, ft.get(i))
			got[env.Event] = true
			if detail["incident_id"] != float64(-1) {
				t.Errorf("%s: incident_id = %v, want -1", env.Event, detail["incident_id"])
			}
			for k := range detail {
				if strings.Contains(strings.ToLower(k), "covert") {
					t.Errorf("%s: payload carries the internal field %q", env.Event, k)
				}
			}
		}
		for _, want := range []hmevent.EventType{
			hmevent.EventTypeAlarmTriggered, hmevent.EventTypeAlarmStateChanged, hmevent.EventTypeAlarmNotification,
		} {
			if !got[string(want)] {
				t.Errorf("%s was not delivered", want)
			}
		}

		if err := o.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		covert.Publish(hmevent.AlarmTriggeredEvent{Base: base, ZoneID: "eg", IncidentID: -2, Covert: true})
		synctest.Wait()
		if ft.count() != 3 {
			t.Errorf("a stopped bridge delivered %d requests, want 3", ft.count())
		}
	})
}

// TestDeliveryFailureNamesNoEvent sends an ordinary report, a hidden panic
// and a duress code to an endpoint that is down. Each failure is in the log,
// and the three lines are the same but for their time: a name would give the
// covert ones away, and so would a name missing from them alone.
func TestDeliveryFailureNamesNoEvent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		ft := &fakeTransport{responses: []int{http.StatusServiceUnavailable}}
		plain, covert := events.NewBus(), events.NewBus()
		o := NewOutbound(
			central.NewRegistry(), config.NorthWebhook{Enabled: true, URL: "http://hook.test"},
			slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey {
					return slog.Attr{}
				}
				return a
			}})),
			WithHTTPClient(&http.Client{Transport: ft}), WithBackoff(instantBackoff()),
		)
		o.SetAlarmBuses(plain, covert)
		if err := o.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		log.Reset()
		base := hmevent.NewBaseAt(fixedNow)
		plain.Publish(hmevent.AlarmStateChangedEvent{Base: base, ZoneID: "eg"})
		covert.Publish(hmevent.AlarmTriggeredEvent{Base: base, ZoneID: "eg", IncidentID: -1, Covert: true})
		plain.Publish(hmevent.AlarmDuressEvent{Base: base, ZoneID: "eg"})
		time.Sleep(time.Hour) // the retries
		if err := o.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(log.String()), "\n")
		if len(lines) != 3 || lines[0] != lines[1] || lines[1] != lines[2] || !strings.Contains(lines[0], "delivery_failed") {
			t.Errorf("log = %s\nwant three equal lines about a failed delivery", log.String())
		}
	})
}
