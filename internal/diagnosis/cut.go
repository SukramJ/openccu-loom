// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"slices"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// Cut is the recorder's content at one cut: the raw material of a report,
// before the report service adds the host's facts and the probes.
type Cut struct {
	ID string
	// Kind is the report kind; empty is ccu-reachability.
	Kind        string
	Central     string
	InterfaceID string
	Trigger     string
	Outcome     string
	Start, End  time.Time
	// Diagnosis is the diagnosis the cut proves; nil when none held.
	Diagnosis *hmevent.Diagnosis
	// Pinned marks a cut behind an open diagnosis.
	Pinned bool
	// Compact marks a cut without calls and log.
	Compact bool

	Host           string
	AdvertisedHost *string
	Interfaces     []InterfaceTopology
	// Signals are the signal records of the cut's interfaces.
	Signals map[string]Signals
	Steps   []hmapi.ReportStep
	Calls   []hmapi.ReportCall
	Log     []hmapi.ReportLogRecord
	// LastPong is the newest keep-alive round trip per interface.
	LastPong map[string]time.Duration
	// CallsOK counts the successful calls per interface ("" is the web
	// side) since the bring-up generation started.
	CallsOK map[string]int
	// Command is the content of a cut of kind command; nil otherwise.
	Command *CommandCut
}

// ReportSink keeps the cuts the recorder makes on its own. Keep must not
// block: the recorder calls it with its lock held.
type ReportSink interface {
	Keep(c Cut)
}

// newReportID returns a fresh report id.
func newReportID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "ccu-" + hex.EncodeToString(b)
}

// cutLocked assembles a cut of the record for scope iface ("" for the
// whole central). Callers hold r.mu.
func (r *Recorder) cutLocked(id, iface, trigger string, start, end time.Time, d *hmevent.Diagnosis) Cut {
	c := Cut{
		ID:             id,
		Central:        r.central,
		InterfaceID:    iface,
		Trigger:        trigger,
		Start:          start,
		End:            end,
		Host:           r.host,
		AdvertisedHost: r.advertisedHost,
		Signals:        map[string]Signals{},
		LastPong:       map[string]time.Duration{},
		CallsOK:        map[string]int{},
	}
	if d != nil {
		dd := cloneDiagnosis(*d)
		c.Diagnosis = &dd
	}
	for _, it := range r.topology {
		if iface != "" && it.ID != iface {
			continue
		}
		c.Interfaces = append(c.Interfaces, it)
		if s := r.ifaces[it.ID]; s != nil {
			c.Signals[it.ID] = r.signalsOf(s)
		}
	}
	keep := func(id string) bool { return iface == "" || id == "" || id == iface }

	r.capture.mu.Lock()
	defer r.capture.mu.Unlock()
	n := 0
	for _, e := range r.capture.timeline.items() {
		if e.at.Before(start) || !keep(e.iface) {
			continue
		}
		n++
		c.Steps = append(c.Steps, hmapi.ReportStep{
			Number: n, Name: e.name, Start: e.at, DurationMS: e.durationM, Result: e.result, Error: e.err,
		})
	}
	for _, e := range r.capture.calls.items() {
		if !e.call.At.Before(start) && keep(e.iface) {
			c.Calls = append(c.Calls, e.call)
		}
	}
	for _, l := range r.capture.log.items() {
		if !l.At.Before(start) {
			l.Attrs = maps.Clone(l.Attrs)
			c.Log = append(c.Log, l)
		}
	}
	for k, v := range r.capture.lastPong {
		if keep(k) {
			c.LastPong[k] = v
		}
	}
	for k, v := range r.capture.callOK {
		if keep(k) {
			c.CallsOK[k] = v
		}
	}
	return c
}

// Cut cuts a report on demand for iface ("" for the whole central). The
// cut proves the open diagnosis of that scope, if one holds; it pins
// nothing.
func (r *Recorder) Cut(iface string) (Cut, bool) {
	if !r.active() {
		return Cut{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if iface != "" && r.ifaces[iface] == nil {
		return Cut{}, false
	}
	var d *hmevent.Diagnosis
	for _, k := range slices.Sorted(maps.Keys(r.open)) {
		o := r.open[k]
		if o.Scope.InterfaceID != "" && iface != "" && o.Scope.InterfaceID != iface {
			continue
		}
		if d == nil || rank(o.Code) < rank(d.Code) {
			d = &o
		}
	}
	c := r.cutLocked(newReportID(), iface, hmapi.ReportTriggerOnDemand, r.windowStart, r.now(), d)
	c.Outcome = hmapi.ReportOutcomeSucceeded
	if d != nil {
		c.Outcome = hmapi.ReportOutcomeFailed
	}
	return c, true
}

// reportOpenedLocked cuts the report that proves d, which just opened or
// changed its code, and returns its id. Callers hold r.mu.
func (r *Recorder) reportOpenedLocked(d *hmevent.Diagnosis, at time.Time) string {
	if r.sink == nil {
		return ""
	}
	id := newReportID()
	trigger := hmapi.ReportTriggerOffline
	if !r.everReady {
		trigger = hmapi.ReportTriggerStart
	}
	d.ReportID = id
	c := r.cutLocked(id, d.Scope.InterfaceID, trigger, r.windowStart, at, d)
	c.Outcome = hmapi.ReportOutcomeFailed
	c.Pinned = true
	r.reportWindows[id] = reportWindow{start: r.windowStart, trigger: trigger}
	r.sink.Keep(c)
	return id
}

// reportClearedLocked re-cuts the report behind d, which just cleared:
// classified over the whole window, kept compact and no longer pinned.
// Callers hold r.mu.
func (r *Recorder) reportClearedLocked(d *hmevent.Diagnosis, at time.Time) {
	if r.sink == nil || d.ReportID == "" {
		return
	}
	w, ok := r.reportWindows[d.ReportID]
	if !ok {
		return
	}
	delete(r.reportWindows, d.ReportID)
	c := r.cutLocked(d.ReportID, d.Scope.InterfaceID, hmapi.ReportTriggerRecovered, w.start, at, d)
	c.Outcome = hmapi.ReportOutcomeRecovered
	if r.closed {
		c.Outcome = hmapi.ReportOutcomeCancelled
	}
	c.Compact = true
	c.Calls, c.Log = nil, nil
	r.sink.Keep(c)
}

// reportWindow is what the recorder remembers of a pinned report until
// its diagnosis clears.
type reportWindow struct {
	start   time.Time
	trigger string
}
