// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package security

import (
	"slices"
	"sort"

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
}

// recordIncident stores the sources of a trigger event and returns the
// ones the incident had before. The caller holds the lock.
func (a *aggregate) recordIncident(zoneID string, in zoneIncident) (before []hmevent.SecuritySourceRef) {
	list := a.incidents[zoneID]
	for i := range list {
		if list[i].id == in.id && list[i].alwaysOn == in.alwaysOn {
			before = list[i].sources
			list[i].sources = in.sources
			return before
		}
	}
	a.incidents[zoneID] = append(list, in)
	return nil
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
		for j := range list[i].sources {
			if ref := &list[i].sources[j]; !seen[ref.Ref] {
				seen[ref.Ref] = true
				z.Sources = append(z.Sources, *ref)
			}
		}
	}
	sort.SliceStable(z.Sources, func(i, j int) bool { return z.Sources[i].AtMS < z.Sources[j].AtMS })
	z.ByClass = groupByClass(z.Sources)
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
	// trigger names the panic key when there is no source.
	trigger string
}

// alwaysOnReports returns the reports the engine's events have to supply
// for a hazard or panic incident, one per class. A source that reports its
// own activation and release through its data point is left out, because
// a second report would announce the same smoke twice. What remains are
// the push buttons, which have no release, a panic key, which is no data
// point at all, and a hazard sensor this domain cannot place.
//
// trigger is what the opening trigger was called, and before holds the
// sources an earlier event of the incident named. The caller holds the
// lock.
func (a *aggregate) alwaysOnReports(trigger string, sources, before []hmevent.SecuritySourceRef) []classReport {
	if len(sources) == 0 {
		return []classReport{{class: hmenum.SecurityClassPanic, trigger: trigger}}
	}
	var out []classReport
	for j := range sources {
		ref := &sources[j]
		if slices.ContainsFunc(before, func(b hmevent.SecuritySourceRef) bool { return b.Ref == ref.Ref }) {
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
	return out
}
