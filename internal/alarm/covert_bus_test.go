// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"reflect"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/alarm/outputs"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestCovertEventsReachTheCovertBusOnly publishes the events of a hidden
// incident through the sink the engine is given. The ordinary bus, the CCU
// system variable that mirrors the zone and the panel entity must not
// notice: each of them is readable on site.
func TestCovertEventsReachTheCovertBusOnly(t *testing.T) {
	t.Parallel()
	h := newSysvarHarness(t)
	writer, _ := h.wireCentral("ccu1")
	h.seedZone("eg", "Erdgeschoss")
	h.seedOutput("mirror1", "eg", "ccu1", outputs.OutputConfig{SysvarName: "AlarmState", SysvarExisting: true})
	h.start()

	var ordinary, covert []hmevent.Event
	for _, unsub := range []func(){
		h.svc.Bus().Subscribe(func(e hmevent.AlarmStateChangedEvent) { ordinary = append(ordinary, e) }),
		h.svc.Bus().Subscribe(func(e hmevent.AlarmTriggeredEvent) { ordinary = append(ordinary, e) }),
		h.svc.Bus().Subscribe(func(e hmevent.AlarmPanelChangedEvent) { ordinary = append(ordinary, e) }),
		h.svc.CovertBus().Subscribe(func(e hmevent.AlarmStateChangedEvent) { covert = append(covert, e) }),
		h.svc.CovertBus().Subscribe(func(e hmevent.AlarmTriggeredEvent) { covert = append(covert, e) }),
	} {
		t.Cleanup(unsub)
	}
	panels := h.svc.Panels()

	h.svc.publish(hmevent.AlarmTriggeredEvent{ZoneID: "eg", IncidentID: -1, Covert: true})
	h.svc.publish(hmevent.AlarmStateChangedEvent{
		ZoneID: "eg", To: hmenum.AlarmZoneStateTriggered, IncidentID: -1, Covert: true,
	})

	if len(covert) != 2 {
		t.Errorf("covert bus carried %+v, want the trigger and the state event", covert)
	}
	if len(ordinary) != 0 {
		t.Errorf("ordinary bus carried %+v, want nothing", ordinary)
	}
	if got := h.svc.Panels(); !reflect.DeepEqual(got, panels) {
		t.Errorf("panels = %+v, want them unchanged %+v", got, panels)
	}

	// The mirror writes on its own worker, in order. The next visible
	// transition writes false; a covert "triggered" before it would have
	// written true first.
	h.svc.publish(hmevent.AlarmStateChangedEvent{ZoneID: "eg", To: hmenum.AlarmZoneStateArmed, Mode: hmenum.AlarmModeFull})
	if calls := h.waitCalls(writer, 1); len(calls) != 1 || calls[0].value != false {
		t.Errorf("system variable writes = %+v, want the visible transition alone", calls)
	}
	if len(covert) != 2 || len(ordinary) == 0 {
		t.Errorf("after a visible transition: covert %d, ordinary %d; want 2 and at least 1", len(covert), len(ordinary))
	}
}

// TestNotificationOfAHiddenIncidentIsCovert fires a notification output for
// a hidden and for a visible incident and checks the bus each arrives on.
func TestNotificationOfAHiddenIncidentIsCovert(t *testing.T) {
	t.Parallel()
	const zoneID = "eg"
	svc := newOutputWiringService(t, zoneID, "Erdgeschoss", sqlitestore.AlarmOutputRow{
		ID: "notify1", ZoneID: zoneID, Name: "Messenger", Class: hmenum.AlarmOutputClassNotification,
	})
	var ordinary, covert []hmevent.AlarmNotificationEvent
	t.Cleanup(svc.Bus().Subscribe(func(e hmevent.AlarmNotificationEvent) { ordinary = append(ordinary, e) }))
	t.Cleanup(svc.CovertBus().Subscribe(func(e hmevent.AlarmNotificationEvent) { covert = append(covert, e) }))

	fire := func(inc sqlitestore.AlarmIncident) {
		t.Helper()
		inc.ZoneID, inc.Mode = zoneID, hmenum.AlarmModeFull
		if err := svc.Manager().FireCycle(context.Background(), zoneID, inc, engine.FireOptions{}); err != nil {
			t.Fatalf("FireCycle: %v", err)
		}
	}
	fire(sqlitestore.AlarmIncident{ID: -1, Hidden: true})
	if len(ordinary) != 0 || len(covert) != 1 || !covert[0].Covert || covert[0].IncidentID != -1 {
		t.Fatalf("hidden incident: ordinary %+v, covert %+v; want one covert notification", ordinary, covert)
	}
	fire(sqlitestore.AlarmIncident{ID: 1})
	if len(ordinary) != 1 || ordinary[0].Covert || len(covert) != 1 {
		t.Fatalf("visible incident: ordinary %+v, covert %+v; want one ordinary notification", ordinary, covert)
	}
}
