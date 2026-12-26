// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package security

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/model/security"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// zoneIncident is one running alarm incident as the zone view needs it. A
// zone runs an intrusion and a hazard or panic incident side by side, so
// one source list per zone would lose the sources of the first as soon as
// the second reports.
type zoneIncident struct {
	id int64
	// alwaysOn marks a hazard or panic incident. It belongs to the key as
	// well, because incidents that could not be stored share the id 0.
	alwaysOn bool
	sources  []hmevent.SecuritySourceRef
	// keys names the panic keys, which are no data points and so never
	// among the sources.
	keys []string
	// sinceMS is when the incident was first seen.
	sinceMS int64
}

// recordIncident stores what a trigger event says about its incident and
// returns what was known before. The caller holds the lock.
func (a *aggregate) recordIncident(zoneID string, in zoneIncident) (before zoneIncident) {
	a.panicKeyUsed = a.panicKeyUsed || len(in.keys) > 0
	list := a.incidents[zoneID]
	for i := range list {
		if list[i].id == in.id && list[i].alwaysOn == in.alwaysOn {
			before = list[i]
			in.sinceMS = before.sinceMS
			list[i] = in
			return before
		}
	}
	a.incidents[zoneID] = append(list, in)
	return zoneIncident{}
}

// runs reports whether the incident is among the running ones of the zone.
// The caller holds the lock.
func (a *aggregate) runs(zoneID string, id int64, alwaysOn bool) bool {
	return slices.ContainsFunc(a.incidents[zoneID], func(in zoneIncident) bool {
		return in.id == id && in.alwaysOn == alwaysOn
	})
}

// dropIncidents forgets the ended incidents of a zone. The caller holds
// the lock.
func (a *aggregate) dropIncidents(zoneID string, ended []hmevent.AlarmIncidentEnd) {
	list := slices.DeleteFunc(a.incidents[zoneID], func(in zoneIncident) bool {
		return slices.ContainsFunc(ended, func(end hmevent.AlarmIncidentEnd) bool {
			return end.IncidentID == in.id && engine.AlwaysOnCause(end.Cause) == in.alwaysOn
		})
	})
	if len(list) == 0 {
		delete(a.incidents, zoneID)
		return
	}
	a.incidents[zoneID] = list
}

// projectIncidents fills the incident half of a zone view: every source of
// every running incident once, oldest first, and the id of the incident the
// alarm panel names, which is the intrusion if there is one. The caller
// holds the lock.
func (a *aggregate) projectIncidents(z *security.ZoneState) {
	z.Sources, z.ByClass, z.IncidentID = nil, nil, 0
	seen := map[string]bool{}
	named := false
	list := a.incidents[z.ID]
	for i := range list {
		if !named || !list[i].alwaysOn {
			z.IncidentID = list[i].id
			named = true
		}
		sources := a.classify(list[i].sources)
		for j := range sources {
			if ref := &sources[j]; !seen[ref.Ref] {
				seen[ref.Ref] = true
				z.Sources = append(z.Sources, *ref)
			}
		}
	}
	sort.SliceStable(z.Sources, func(i, j int) bool { return z.Sources[i].AtMS < z.Sources[j].AtMS })
	z.ByClass = groupByClass(z.Sources)
}

// runningPanic returns the panic half of the running incidents: whether
// there is one, since when, and its sources. Nothing else tells how long a
// panic lasts: a button never releases, a contact may be let go at once,
// and a key is no data point. The caller holds the lock.
func (a *aggregate) runningPanic() (sources []hmevent.SecuritySourceRef, sinceMS int64, running bool) {
	note := func(atMS int64) {
		if !running || atMS < sinceMS {
			sinceMS = atMS
		}
		running = true
	}
	for id := range a.incidents {
		list := a.incidents[id]
		for i := range list {
			if !list[i].alwaysOn {
				continue
			}
			if len(list[i].keys) > 0 {
				note(list[i].sinceMS)
			}
			refs := a.classify(list[i].sources)
			for j := range refs {
				src, known := a.sources[refs[j].Ref]
				if refs[j].Class != hmenum.SecurityClassPanic || (known && (!src.relevant || a.withheld(src))) {
					continue
				}
				note(refs[j].AtMS)
				sources = append(sources, refs[j])
			}
		}
	}
	return sources, sinceMS, running
}

// panicChange settles the start time of the panic class after the running
// incidents changed, and returns the event that announces the change, nil
// when the class still shows what it showed before. The caller holds the
// lock.
func (a *aggregate) panicChange(before security.ClassState) *hmevent.SecurityClassChangedEvent {
	a.settleSince(hmenum.SecurityClassPanic)
	st := a.classState(hmenum.SecurityClassPanic)
	if st.Active == before.Active && slices.Equal(st.Sources, before.Sources) {
		return nil
	}
	return &hmevent.SecurityClassChangedEvent{
		Base:  hmevent.NewBaseAt(time.Now()),
		Class: st.Class, Active: st.Active, Sources: st.Sources, Centrals: st.Centrals, SinceMS: st.SinceMS,
	}
}

// intrusionRunning reports whether an intrusion incident is still running
// in any zone. A zone that shows triggered without a recorded incident
// counts: its trigger event fell before this domain listened, and nothing
// says it was no intrusion. The caller holds the lock.
//
// The intrusion timeline is global while the zone state machine is per
// zone, so a global timeline may only be released once every zone is
// through with its intrusion.
func (a *aggregate) intrusionRunning() bool {
	for id := range a.zones {
		if a.zones[id].State != hmenum.AlarmZoneStateTriggered {
			continue
		}
		list := a.incidents[id]
		if len(list) == 0 || slices.ContainsFunc(list, func(in zoneIncident) bool { return !in.alwaysOn }) {
			return true
		}
	}
	return false
}

// classify returns refs with the class this domain files each source
// under. The engine leaves a hazard sensor without one, because telling
// smoke from water takes the device model. The caller holds the lock.
func (a *aggregate) classify(refs []hmevent.SecuritySourceRef) []hmevent.SecuritySourceRef {
	out := slices.Clone(refs)
	for i := range out {
		if src, ok := a.sources[out[i].Ref]; ok {
			out[i].Class = src.class
		}
	}
	return out
}

// classReport is what one report about a hazard or panic incident covers.
type classReport struct {
	class   hmenum.SecurityClass
	sources []hmevent.SecuritySourceRef
	// trigger names the panic keys when there is no source.
	trigger string
}

// alwaysOnReports returns the reports the engine's events have to supply
// for a hazard or panic incident, one per class. A source that reports its
// own activation and release through its data point is left out, because
// a second report would announce the same smoke twice. What remains are
// the push buttons, which have no release, a panic key, which is no data
// point at all, and a hazard sensor this domain cannot place.
//
// before is what an earlier event of the incident named. The caller holds
// the lock.
func (a *aggregate) alwaysOnReports(in, before zoneIncident, zoneName string) []classReport {
	var out []classReport
	for j := range in.sources {
		ref := &in.sources[j]
		if slices.ContainsFunc(before.sources, func(b hmevent.SecuritySourceRef) bool { return b.Ref == ref.Ref }) {
			continue
		}
		if src, ok := a.sources[ref.Ref]; ok && (!src.relevant || src.reportsItself() || a.withheld(src)) {
			continue
		}
		class := ref.Class
		if !class.Hazard() {
			class = hmenum.SecurityClassIntrusion
		}
		i := slices.IndexFunc(out, func(r classReport) bool { return r.class == class })
		if i < 0 {
			i = len(out)
			out = append(out, classReport{class: class})
		}
		out[i].sources = append(out[i].sources, *ref)
	}
	keys := slices.DeleteFunc(slices.Clone(in.keys), func(k string) bool { return slices.Contains(before.keys, k) })
	if len(keys) == 0 || slices.ContainsFunc(out, func(r classReport) bool { return r.class == hmenum.SecurityClassPanic }) {
		return out
	}
	named := slices.DeleteFunc(keys, func(k string) bool { return k == "" })
	return append(out, classReport{
		class: hmenum.SecurityClassPanic, trigger: triggerName(strings.Join(named, ", "), zoneName),
	})
}
