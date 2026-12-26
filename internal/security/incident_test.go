// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package security

import (
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// indexSource puts one source into the index, as an index build does, and
// returns the reference the alarm engine sends for it: without a class,
// unless the sensor role decides one.
func indexSource(svc *Service, channel, parameter string, src *indexedSource) hmevent.SecuritySourceRef {
	engineRef := hmevent.NewSecuritySourceRef("home", "HmIP-RF", channel, parameter)
	engineRef.Name = channel
	if src.class == hmenum.SecurityClassPanic {
		engineRef.Class = src.class
	}
	src.ref = engineRef
	src.ref.Class = src.class
	svc.mu.Lock()
	svc.agg.sources[engineRef.Ref] = src
	svc.mu.Unlock()
	return engineRef
}

func press(svc *Service, ref hmevent.SecuritySourceRef) {
	svc.onDataPoint("home", hmevent.DataPointValueChangedEvent{
		Base: hmevent.NewBase(),
		Key: hmtypes.DataPointKey{
			InterfaceID: ref.InterfaceID, ChannelAddress: ref.ChannelAddress, Parameter: ref.Parameter,
		},
		NewValue: hmtypes.BoolValue(true),
	})
}

// told renders reports as "verb class sensors".
func told(reports []hmevent.SecurityNotificationEvent) []string {
	out := make([]string, 0, len(reports))
	for i := range reports {
		r := &reports[i]
		out = append(out, string(r.Verb)+" "+string(r.Class)+" "+r.Args["sensors"])
	}
	return out
}

func wantTold(t *testing.T, reports []hmevent.SecurityNotificationEvent, want ...string) {
	t.Helper()
	if got := told(reports); !slices.Equal(got, want) {
		t.Errorf("reports = %q, want %q", got, want)
	}
}

// TestAnAlwaysOnIncidentIsReportedOncePerSource opens and ends hazard and
// panic incidents. A source that reports itself through its data point is
// not announced again by the engine's events; every other one is announced
// by them, once at each end, in its own class.
func TestAnAlwaysOnIncidentIsReportedOncePerSource(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		cause string
		// src is nil for a panic key, which is no data point.
		src       *indexedSource
		parameter string
		want      []string
	}{
		{
			"button", "panic",
			&indexedSource{class: hmenum.SecurityClassPanic, relevant: true, momentary: true, alwaysOn: true}, "PRESS_SHORT",
			[]string{"triggered panic A:1", "cleared panic A:1"},
		},
		{"panic key", "panic", nil, "", []string{"triggered panic Fernbedienung", "cleared panic Fernbedienung"}},
		{"smoke detector", "hazard", &indexedSource{class: hmenum.SecurityClassSmoke, relevant: true}, "STATE", nil},
		{"panic contact", "panic", &indexedSource{class: hmenum.SecurityClassPanic, relevant: true}, "STATE", nil},
		{
			"hazard the domain cannot place", "hazard", &indexedSource{class: hmenum.SecurityClassIntrusion, relevant: true}, "STATE",
			[]string{"triggered intrusion A:1", "cleared intrusion A:1"},
		},
		{"excluded button", "panic", &indexedSource{class: hmenum.SecurityClassPanic, momentary: true, alwaysOn: true}, "PRESS_SHORT", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc, _ := newTestService(t)
			reports := collectNotifications(t, svc)
			var sources []hmevent.SecuritySourceRef
			var keys []string
			if tc.src != nil {
				sources = append(sources, indexSource(svc, "A:1", tc.parameter, tc.src))
			} else {
				keys = append(keys, "Fernbedienung")
			}
			svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{
				ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: 1, Cause: tc.cause, Sources: sources, PanicKeys: keys,
			})
			svc.onAlarmStateChanged(hmevent.AlarmStateChangedEvent{
				ZoneID: "eg", ZoneName: "Erdgeschoss", From: hmenum.AlarmZoneStateTriggered, To: hmenum.AlarmZoneStateDisarmed,
				Ended: []hmevent.AlarmIncidentEnd{{IncidentID: 1, Cause: tc.cause, Sources: sources, PanicKeys: keys}},
			})
			wantTold(t, *reports, tc.want...)
		})
	}
}

// TestAJoiningSourceIsReportedAlone lets two buttons join a smoke alarm.
// Every trigger event lists all sources again, but only the new button is
// news.
func TestAJoiningSourceIsReportedAlone(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)
	reports := collectNotifications(t, svc)
	sources := []hmevent.SecuritySourceRef{
		indexSource(svc, "S:1", "STATE", &indexedSource{class: hmenum.SecurityClassSmoke, relevant: true}),
		indexSource(svc, "A:1", "PRESS_SHORT", &indexedSource{class: hmenum.SecurityClassPanic, relevant: true, momentary: true, alwaysOn: true}),
		indexSource(svc, "B:1", "PRESS_SHORT", &indexedSource{class: hmenum.SecurityClassPanic, relevant: true, momentary: true, alwaysOn: true}),
	}
	for n := 1; n <= len(sources); n++ {
		svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{
			ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: 1, Cause: "hazard", Sources: sources[:n],
		})
	}
	wantTold(t, *reports, "triggered panic A:1", "triggered panic B:1")
}

// TestAJoiningKeyIsReportedAlone lets two panic keys join a smoke alarm,
// one with a name and one without, for which the zone stands in. The end
// is one report about the panic, whoever raised it.
func TestAJoiningKeyIsReportedAlone(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)
	reports := collectNotifications(t, svc)
	smoke := []hmevent.SecuritySourceRef{
		indexSource(svc, "S:1", "STATE", &indexedSource{class: hmenum.SecurityClassSmoke, relevant: true}),
	}
	keys := []string{"Fernbedienung", ""}
	for n := 0; n <= len(keys); n++ {
		svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{
			ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: 1, Cause: "hazard", Sources: smoke, PanicKeys: keys[:n],
		})
	}
	svc.onAlarmStateChanged(hmevent.AlarmStateChangedEvent{
		ZoneID: "eg", ZoneName: "Erdgeschoss", From: hmenum.AlarmZoneStateTriggered, To: hmenum.AlarmZoneStateDisarmed,
		Ended: []hmevent.AlarmIncidentEnd{{IncidentID: 1, Cause: "hazard", Sources: smoke, PanicKeys: keys}},
	})
	wantTold(t, *reports, "triggered panic Fernbedienung", "triggered panic Erdgeschoss", "cleared panic Fernbedienung")
}

// TestTheZoneViewHoldsEveryRunningIncident runs a smoke and an intrusion
// alarm in one zone. The later one must not push the sources of the first
// out of the view, the intrusion gives the view its incident id as on the
// alarm panel, and an incident that ends takes only its own sources along.
func TestTheZoneViewHoldsEveryRunningIncident(t *testing.T) {
	t.Parallel()
	smokeEnd := hmevent.AlarmIncidentEnd{IncidentID: 1, Cause: "hazard"}
	intrusionEnd := hmevent.AlarmIncidentEnd{IncidentID: 2, Cause: "sensor"}
	for _, tc := range []struct {
		name  string
		to    hmenum.AlarmZoneState
		ended []hmevent.AlarmIncidentEnd
		want  []string
		id    int64
	}{
		{"both run", hmenum.AlarmZoneStateTriggered, nil, []string{"smoke S:1", "intrusion D:1"}, 2},
		{"the intrusion ended", hmenum.AlarmZoneStateTriggered, []hmevent.AlarmIncidentEnd{intrusionEnd}, []string{"smoke S:1"}, 1},
		{"both ended", hmenum.AlarmZoneStateDisarmed, []hmevent.AlarmIncidentEnd{intrusionEnd, smokeEnd}, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc, _ := newTestService(t)
			smoke := indexSource(svc, "S:1", "STATE", &indexedSource{class: hmenum.SecurityClassSmoke, relevant: true})
			door := indexSource(svc, "D:1", "STATE", &indexedSource{class: hmenum.SecurityClassIntrusion, relevant: true})
			for _, e := range []hmevent.AlarmTriggeredEvent{
				{IncidentID: 1, Cause: "hazard", Sources: []hmevent.SecuritySourceRef{smoke}},
				{IncidentID: 2, Cause: "sensor", Sources: []hmevent.SecuritySourceRef{door}},
				// The smoke alarm speaks up again; the door has to stay.
				{IncidentID: 1, Cause: "hazard", Sources: []hmevent.SecuritySourceRef{smoke}},
			} {
				e.ZoneID, e.ZoneName, e.Mode = "eg", "Erdgeschoss", hmenum.AlarmModeFull
				svc.onAlarmTriggered(e)
			}
			svc.onAlarmStateChanged(hmevent.AlarmStateChangedEvent{
				ZoneID: "eg", ZoneName: "Erdgeschoss", From: hmenum.AlarmZoneStateTriggered, To: tc.to, Ended: tc.ended,
			})
			z := svc.Snapshot().Zones["erdgeschoss"]
			got := make([]string, 0, len(z.Sources))
			for i := range z.Sources {
				got = append(got, string(z.Sources[i].Class)+" "+z.Sources[i].Name)
			}
			if !slices.Equal(got, tc.want) || z.IncidentID != tc.id || len(z.ByClass) != len(tc.want) {
				t.Errorf("zone = %q incident %d by class %v, want %q incident %d", got, z.IncidentID, z.ByClass, tc.want, tc.id)
			}
		})
	}
}

// TestSmokeStartsNoIntrusionTimeline runs a smoke alarm before and after an
// intrusion. It must neither date an intrusion back to its own start nor
// keep the start time of one that is over.
func TestSmokeStartsNoIntrusionTimeline(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)
	since := func() int64 { return svc.agg.classSince[hmenum.SecurityClassIntrusion] }
	svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: 1, Cause: "hazard"})
	if got := since(); got != 0 {
		t.Errorf("a smoke alarm started the intrusion timeline at %d", got)
	}
	svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{ZoneID: "eg", ZoneName: "Erdgeschoss", IncidentID: 2, Cause: "sensor"})
	if since() == 0 {
		t.Fatal("an intrusion started no timeline; the check below would be vacuous")
	}
	svc.onAlarmStateChanged(hmevent.AlarmStateChangedEvent{
		ZoneID: "eg", ZoneName: "Erdgeschoss", From: hmenum.AlarmZoneStateTriggered, To: hmenum.AlarmZoneStateTriggered,
		Ended: []hmevent.AlarmIncidentEnd{{IncidentID: 2, Cause: "sensor"}},
	})
	if got := since(); got != 0 {
		t.Errorf("the ended intrusion left its start time %d behind", got)
	}
}

// TestAPanicKeyKeepsTheClassPublished uses a panic key in an installation
// without any panic sensor. The class appears with the panic and stays, so
// that its end reads as inactive instead of as a class that is gone.
func TestAPanicKeyKeepsTheClassPublished(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)
	if _, shown := svc.Snapshot().Classes[hmenum.SecurityClassPanic]; shown {
		t.Fatal("the panic class shows without a sensor or a key")
	}
	svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{ZoneID: "eg", IncidentID: 1, Cause: "panic", PanicKeys: []string{""}})
	if st := svc.Snapshot().Classes[hmenum.SecurityClassPanic]; !st.Active || st.SinceMS == 0 {
		t.Errorf("panic class during the panic = %+v, want it active with a start time", st)
	}
	svc.onAlarmStateChanged(hmevent.AlarmStateChangedEvent{
		ZoneID: "eg", From: hmenum.AlarmZoneStateTriggered, To: hmenum.AlarmZoneStateDisarmed,
		Ended: []hmevent.AlarmIncidentEnd{{IncidentID: 1, Cause: "panic", PanicKeys: []string{""}}},
	})
	if st, shown := svc.Snapshot().Classes[hmenum.SecurityClassPanic]; !shown || st.Active || st.SinceMS != 0 {
		t.Errorf("panic class after the panic = %+v (shown %v), want it inactive", st, shown)
	}
}

// TestAShownIncidentKeepsWithheldSourcesOut runs a shown incident with a
// button in it that must not move the class: one marked as silent since,
// and one the operator excluded.
func TestAShownIncidentKeepsWithheldSourcesOut(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]*indexedSource{
		"silent":   {class: hmenum.SecurityClassPanic, relevant: true, momentary: true, silentPanic: true},
		"excluded": {class: hmenum.SecurityClassPanic, momentary: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			svc, _ := newTestService(t)
			svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{
				ZoneID: "eg", IncidentID: 1, Cause: "panic",
				Sources: []hmevent.SecuritySourceRef{indexSource(svc, "A:1", "PRESS_SHORT", src)},
			})
			if st := svc.Snapshot().Classes[hmenum.SecurityClassPanic]; st.Active || len(st.Sources) != 0 {
				t.Errorf("panic class = %+v, want it inactive", st)
			}
		})
	}
}

// TestADeletedZoneEndsItsPanic deletes a zone while a panic runs in it. No
// state event tells of the end then.
func TestADeletedZoneEndsItsPanic(t *testing.T) {
	t.Parallel()
	svc, _ := newTestService(t)
	var changes []bool
	t.Cleanup(svc.Bus().Subscribe(func(e hmevent.SecurityClassChangedEvent) { changes = append(changes, e.Active) }))
	svc.onAlarmTriggered(hmevent.AlarmTriggeredEvent{ZoneID: "eg", IncidentID: 1, Cause: "panic", PanicKeys: []string{""}})
	svc.onAlarmPanelChanged(hmevent.AlarmPanelChangedEvent{ZoneID: "eg", Removed: true})
	if !slices.Equal(changes, []bool{true, false}) {
		t.Errorf("class changes = %v, want the panic to begin and to end", changes)
	}
}

// TestAPressReportsAndNeverLatches presses buttons twice. A button has no
// release, so the first press must not hold its class active. The domain
// reports a press itself only where the alarm engine does not.
func TestAPressReportsAndNeverLatches(t *testing.T) {
	t.Parallel()
	const loud = "triggered panic A:1"
	for _, tc := range []struct {
		name             string
		engine, alwaysOn bool
		silent           bool
		visibility       hmenum.DuressVisibility
		want             []string
		retainable       bool
	}{
		{name: "engine reports it", engine: true, alwaysOn: true},
		{name: "engine ignores it while disarmed", engine: true, want: []string{loud, loud}, retainable: true},
		{name: "no engine", alwaysOn: true, want: []string{loud, loud}, retainable: true},
		{name: "silent, no engine", alwaysOn: true, silent: true, want: []string{loud, loud}},
		{name: "silent, no engine, hidden", alwaysOn: true, silent: true, visibility: hmenum.DuressVisibilityHidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc, _ := newTestService(t, func(d *Deps) {
				d.Settings.DuressVisibility = tc.visibility
				d.AlarmBus = nil
				if tc.engine {
					d.AlarmBus = events.NewBus()
				}
			})
			reports := collectNotifications(t, svc)
			ref := indexSource(svc, "A:1", "PRESS_SHORT", &indexedSource{
				class: hmenum.SecurityClassPanic, relevant: true, momentary: true, alwaysOn: tc.alwaysOn, silentPanic: tc.silent,
			})
			press(svc, ref)
			press(svc, ref)
			wantTold(t, *reports, tc.want...)
			for i := range *reports {
				if (*reports)[i].Retainable != tc.retainable {
					t.Errorf("report retainable = %v, want %v", (*reports)[i].Retainable, tc.retainable)
				}
			}
			if st := svc.Snapshot().Classes[hmenum.SecurityClassPanic]; st.Active || st.Known != 1 {
				t.Errorf("panic class = %+v, want it known and inactive", st)
			}
		})
	}
}
