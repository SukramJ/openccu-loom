// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package security

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestHiddenIncidentIsReportedAndLeavesNoState sends the events of a hidden
// incident on the covert bus. The visibility setting decides about the two
// reports; the snapshot and the retained last alarm never move.
func TestHiddenIncidentIsReportedAndLeavesNoState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		visibility hmenum.DuressVisibility
		verbs      []hmenum.SecurityVerb
	}{
		{hmenum.DuressVisibilityHidden, nil},
		{hmenum.DuressVisibilityNotifyOnly, []hmenum.SecurityVerb{hmenum.SecurityVerbTriggered, hmenum.SecurityVerbCleared}},
		// An incident that opened hidden before the setting was opened up
		// is reported and still not retained.
		{hmenum.DuressVisibilityFull, []hmenum.SecurityVerb{hmenum.SecurityVerbTriggered, hmenum.SecurityVerbCleared}},
	} {
		t.Run(string(tc.visibility), func(t *testing.T) {
			t.Parallel()
			covert := events.NewBus()
			svc, _ := newTestService(t, func(d *Deps) {
				d.CovertAlarmBus = covert
				d.Settings.DuressVisibility = tc.visibility
			})
			if err := svc.Start(context.Background()); err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(func() { _ = svc.Stop(context.Background()) })

			var reports []hmevent.SecurityNotificationEvent
			var state int
			for _, unsub := range []func(){
				svc.Bus().Subscribe(func(e hmevent.SecurityNotificationEvent) { reports = append(reports, e) }),
				svc.Bus().Subscribe(func(hmevent.SecurityClassChangedEvent) { state++ }),
				svc.Bus().Subscribe(func(hmevent.SecurityZoneChangedEvent) { state++ }),
				svc.Bus().Subscribe(func(hmevent.SecurityStateChangedEvent) { state++ }),
			} {
				t.Cleanup(unsub)
			}
			before := svc.Snapshot()

			covert.Publish(hmevent.AlarmTriggeredEvent{
				ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: -1, Covert: true,
				Sources: []hmevent.SecuritySourceRef{{Name: "Panik Bett"}},
			})
			covert.Publish(hmevent.AlarmStateChangedEvent{
				ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: -1, Covert: true,
				From: hmenum.AlarmZoneStateArmed, To: hmenum.AlarmZoneStateTriggered,
			})
			// The end, while an intrusion alarm keeps the zone triggered.
			covert.Publish(hmevent.AlarmStateChangedEvent{
				ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: -1, Covert: true,
				From: hmenum.AlarmZoneStateTriggered, To: hmenum.AlarmZoneStateTriggered,
				Ended: []hmevent.AlarmIncidentEnd{{IncidentID: -1, Cause: "panic", Sources: []hmevent.SecuritySourceRef{{Name: "Panik Bett"}}}},
			})

			verbs := make([]hmenum.SecurityVerb, 0, len(reports))
			for i := range reports {
				r := &reports[i]
				verbs = append(verbs, r.Verb)
				if r.Class != hmenum.SecurityClassPanic || r.Retainable || r.IncidentID != -1 || r.ZoneSlug == "" || r.Args["sensor"] != "Panik Bett" {
					t.Errorf("report = %+v, want an unretained panic report of incident -1 that names its button", *r)
				}
			}
			if !slices.Equal(verbs, tc.verbs) {
				t.Errorf("reports = %v, want %v", verbs, tc.verbs)
			}
			if state != 0 {
				t.Errorf("the hidden incident moved %d state events", state)
			}
			after := svc.Snapshot()
			if after.LastAlarm != nil || !reflect.DeepEqual(after.Zones, before.Zones) ||
				!reflect.DeepEqual(after.Classes, before.Classes) || after.Severity != before.Severity {
				t.Errorf("snapshot = %+v, want it unchanged %+v", after, before)
			}
		})
	}
}
