// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"log/slog"

	"github.com/SukramJ/openccu-loom/internal/alarm"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/internal/security"
)

// wireSystemStatusSubscribers stands up the north-bound forwarders for
// SystemStatusChangedEvent and the related lifecycle / trigger /
// optimistic-rollback event streams. All WS subscribers are started
// unconditionally so their ring buffers accumulate events regardless of
// whether a particular north-bound plane is active; the MQTT publisher is
// started only when MQTT wiring is present.
//
// The returned [handlers.SystemStatusBuffer] feeds the REST SystemStatus
// surface and is consumed later in the composition root. The returned
// teardown runs every subscriber's Stop in the same LIFO order the inline
// defers would have executed.
//
// Every registry-scoped subscriber below attaches through the registry
// observer, so a CCU adopted at runtime reaches all of them without a second
// registration anyone can forget. The shape before that was one hook the
// composition root had to remember; the shape before THAT covered exactly the
// hub-events subscriber and silently forgot the other five, and an adopted CCU
// emitted no device.trigger / device lifecycle / optimistic-rollback /
// system-status frame on any plane until the daemon was restarted.
func wireSystemStatusSubscribers(
	reg *central.Registry,
	wsHub *ws.Hub,
	mqttWiring *mqtt.Wiring,
	mqttSup *mqttSupervisor,
	alarmSvc *alarm.Service,
	alarmSink *alarmMQTTSink,
	securitySvc *security.Service,
	locale, publicURL string,
	logger *slog.Logger,
) (sysStatusBuf *handlers.SystemStatusBuffer, teardown func()) {
	sysStatusBuf = handlers.NewSystemStatusBuffer(100)
	stopSysStatusBuf := sysStatusBuf.Subscribe(reg)

	stopRegistryWS := startRegistryWSSubscribers(reg, wsHub)

	// The alarm_panel.* broadcast subscriber rides the daemon-level alarm
	// event bus (areas are daemon-level, not per-central), so it binds to
	// alarmSvc.Bus() rather than fanning across the registry. Nil when the
	// alarm service is disabled.
	var wsAlarm *ws.AlarmPanelSubscriber
	if alarmSvc != nil {
		wsAlarm = ws.NewAlarmPanelSubscriber(alarmSvc.Bus(), wsHub)
		wsAlarm.Start()
	}

	// The security.* broadcast subscriber rides the Security & Safety bus,
	// which is daemon-level like the alarm bus. It is wired independently
	// of MQTT and of the alarm engine: the domain reports hazards and
	// faults with or without either, and a WebSocket consumer that had to
	// poll GET /security would learn about a smoke alarm on its own
	// schedule rather than on the event's.
	var wsSecurity *ws.SecuritySubscriber
	if securitySvc != nil {
		wsSecurity = ws.NewSecuritySubscriber(securitySvc.Bus(), wsHub)
		wsSecurity.Start()
	}

	var mqttSysStatus *mqtt.SystemStatusPublisher
	if mqttWiring != nil {
		mqttSysStatus = mqtt.NewSystemStatusPublisher(reg, mqttWiring, logger)
		mqttSysStatus.Start() //nolint:contextcheck // Start has no ctx parameter; it subscribes to the event bus internally
	}

	// The MQTT alarm publisher mirrors the daemon-level alarm engine onto
	// the HA alarm_control_panel plane. Nil-safe: only wired when both the
	// alarm service and MQTT wiring are present. It owns the FAILED_TO_ARM
	// event, so both producers of a refused arm point their failure hook
	// at it: the MQTT command sink for the master-arm fan-out, and the
	// alarm service for the schedule chain's unattended auto-arm.
	var mqttAlarm *mqtt.AlarmMQTTPublisher
	if mqttWiring != nil && alarmSvc != nil {
		mqttAlarm = mqtt.NewAlarmMQTTPublisher(alarmSvc, mqttWiring, logger)
		mqttAlarm.Start() //nolint:contextcheck // Start has no ctx parameter; it subscribes to the event bus internally
		if alarmSink != nil {
			alarmSink.setArmFailureHook(mqttAlarm.PublishFailedToArm)
		}
		// An auto-arm the engine refuses is the one arm failure nobody is
		// present to see: the operator issued no command and gets no
		// return value, so without this hook the house silently stays
		// unarmed with only a journal row to say so.
		alarmSvc.SetArmFailureHook(mqttAlarm.PublishFailedToArm)
		if mqttSup != nil {
			// Re-seed the retained alarm plane after every broker
			// (re)connect — a broker restart wipes the retained store
			// and a quiescent alarm system would never repopulate it.
			mqttSup.OnConnect(func(context.Context) { mqttAlarm.OnBrokerConnect() })
		}
	}

	// The Security & Safety plane mirrors the domain onto its own
	// daemon-level tree and its own device card. Independent of the alarm
	// service: the domain reports hazards and faults with or without one.
	var mqttSecurity *mqtt.SecurityMQTTPublisher
	if mqttWiring != nil && securitySvc != nil {
		mqttSecurity = mqtt.NewSecurityMQTTPublisher(securitySvc, mqttWiring, locale, publicURL, logger)
		mqttSecurity.Start(securitySvc.Bus()) //nolint:contextcheck // Start subscribes to the event bus internally
		if mqttSup != nil {
			// A broker restart wipes the retained store, and a quiet
			// installation would never repopulate it on its own.
			//nolint:contextcheck // the reconcile path runs on the publisher lifetime, detached from the connect ctx by design
			mqttSup.OnConnect(func(context.Context) { mqttSecurity.OnBrokerConnect() })
		}
	}

	teardown = func() {
		// LIFO: mirror the order the original inline defers would have run.
		if mqttSecurity != nil {
			mqttSecurity.Stop()
		}
		if mqttAlarm != nil {
			mqttAlarm.Stop()
		}
		if mqttSysStatus != nil {
			mqttSysStatus.Stop()
		}
		if wsAlarm != nil {
			wsAlarm.Stop()
		}
		if wsSecurity != nil {
			wsSecurity.Stop()
		}
		stopRegistryWS()
		stopSysStatusBuf()
	}

	return sysStatusBuf, teardown
}

// startRegistryWSSubscribers starts the WebSocket sinks that observe every
// central through the registry, and returns their teardown, which stops
// them in reverse order.
func startRegistryWSSubscribers(reg *central.Registry, wsHub *ws.Hub) (stop func()) {
	subs := []interface {
		Start()
		Stop()
	}{
		ws.NewSystemStatusSubscriber(reg, wsHub),
		ws.NewHubEventsSubscriber(reg, wsHub),
		ws.NewDeviceLifecycleSubscriber(reg, wsHub),
		ws.NewDeviceTriggerSubscriber(reg, wsHub),
		ws.NewDeviceRefreshedSubscriber(reg, wsHub),
		ws.NewDiagnosisChangedSubscriber(reg, wsHub),
		ws.NewOptimisticRollbackSubscriber(reg, wsHub),
	}
	for _, s := range subs {
		s.Start()
	}
	return func() {
		for i := len(subs) - 1; i >= 0; i-- {
			subs[i].Stop()
		}
	}
}
