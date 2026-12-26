// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/north/webhook"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestHiddenIncidentsReachWebhookAndPhoneReportOnly publishes a hidden
// incident on the covert bus of an alarm service built by the composition
// root. The webhook endpoint and the phone report are its only two ways
// out, so each must be connected; the MQTT plane and the WebSocket hub of
// the same stack must stay silent.
func TestHiddenIncidentsReachWebhookAndPhoneReportOnly(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, silent: true})
	s.await("the first class publish", func() bool { return len(s.securityPublishes("class/panic")) > 0 })

	var posts atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-OpenCCU-Event") == string(hmevent.EventTypeAlarmTriggered) {
			posts.Add(1)
		}
	}))
	t.Cleanup(hook.Close)
	reg := central.NewRegistry()
	outbound := webhook.NewOutbound(reg, config.NorthWebhook{Enabled: true, URL: hook.URL}, discardTestLogger())
	wireWebhookAlarm(reg.Manifest(), outbound, s.alarmSvc)
	if err := outbound.Start(context.Background()); err != nil {
		t.Fatalf("start the webhook: %v", err)
	}
	t.Cleanup(func() { _ = outbound.Stop(context.Background()) })

	var reports atomic.Int32
	t.Cleanup(s.svc.Bus().Subscribe(func(e hmevent.SecurityNotificationEvent) {
		if e.Class == hmenum.SecurityClassPanic && !e.Retainable {
			reports.Add(1)
		}
	}))

	s.alarmSvc.CovertBus().Publish(hmevent.AlarmTriggeredEvent{
		Base: hmevent.NewBase(), ZoneID: panicZone, ZoneName: "Erdgeschoss", IncidentID: -1, Covert: true,
	})

	s.await("the webhook delivery", func() bool { return posts.Load() == 1 })
	if got := reports.Load(); got != 1 {
		t.Errorf("phone reports = %d, want 1", got)
	}
	s.flushPlane()
	s.await("the alarm plane to settle", func() bool {
		return slices.ContainsFunc(s.client.Published(), func(p mqtt.Publication) bool {
			return strings.HasSuffix(p.Topic, "/alarm/"+panicZone+"/online") && strings.Contains(string(p.Payload), `"val":false`)
		})
	})
	// The planes still publish their boot state while this runs, so the
	// check asks what a message says, not whether one was sent.
	tells := func(payload []byte) bool {
		return strings.Contains(string(payload), `:"triggered"`) || strings.Contains(string(payload), `:-1`)
	}
	for _, p := range s.client.Published() {
		// The state topic follows the engine, which knows nothing of the
		// event published here. What a listener on the wrong bus would put
		// out is the trigger message of the event topic.
		if strings.Contains(p.Topic, "/alarm/") && (tells(p.Payload) || strings.Contains(string(p.Payload), `"val":"TRIGGER"`)) {
			t.Errorf("the hidden incident was published on %s: %s", p.Topic, p.Payload)
		}
	}
	for _, e := range s.hub.Replay(0, func(topic string) bool { return strings.HasPrefix(topic, "alarm.") }).Events {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("encode the broadcast on %s: %v", e.Topic, err)
		}
		if tells(raw) {
			t.Errorf("the hidden incident was broadcast on %s: %s", e.Topic, raw)
		}
	}
	s.expectNothingShown()
}
