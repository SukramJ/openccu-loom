// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"sync"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

type timelineRows struct {
	mu   sync.Mutex
	rows []reliability.IncidentRecord
}

func (r *timelineRows) RecordIncident(_ context.Context, inc reliability.IncidentRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, inc)
	return nil
}

// TestDiagnosisTimelineWritesOneRowPerTransition drives the timeline with
// the changes a recorder publishes: an opening, a placeholder update, a
// change of code on the same key and a clearing. Detaching flushes, so the
// rows are complete when it returns.
func TestDiagnosisTimelineWritesOneRowPerTransition(t *testing.T) {
	u, err := central.New(central.Config{Name: "c1"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	rec := &timelineRows{}
	detach := AttachDiagnosisTimeline(context.Background(), u, rec, nil)
	if detach == nil {
		t.Fatal("no timeline attached")
	}
	scope := hmevent.DiagnosisScope{CentralName: "c1", InterfaceID: "c1-HmIP-RF"}
	publish := func(code, report string, state hmevent.DiagnosisState, ph map[string]string) {
		u.EventBus.Publish(hmevent.DiagnosisChangedEvent{Diagnosis: hmevent.Diagnosis{
			Key: "c1/ccu-reachability/c1-HmIP-RF", Code: code, Severity: "error", Scope: scope,
			ReportID: report, State: state, Placeholders: ph,
		}})
	}
	publish("ccu-not-answering", "r1", hmevent.DiagnosisOpen, map[string]string{"host": "a"})
	publish("ccu-not-answering", "r1", hmevent.DiagnosisOpen, map[string]string{"host": "b"})
	publish("ccu-unreachable", "r2", hmevent.DiagnosisOpen, nil)
	publish("ccu-unreachable", "r2", hmevent.DiagnosisCleared, nil)
	detach()

	type row struct {
		typ    hmenum.IncidentType
		code   string
		report string
		sev    hmenum.IncidentSeverity
	}
	want := []row{
		{hmenum.IncidentTypeDiagnosisOpened, "ccu-not-answering", "r1", hmenum.IncidentSeverityError},
		{hmenum.IncidentTypeDiagnosisCleared, "ccu-not-answering", "r1", hmenum.IncidentSeverityInfo},
		{hmenum.IncidentTypeDiagnosisOpened, "ccu-unreachable", "r2", hmenum.IncidentSeverityError},
		{hmenum.IncidentTypeDiagnosisCleared, "ccu-unreachable", "r2", hmenum.IncidentSeverityInfo},
	}
	if len(rec.rows) != len(want) {
		t.Fatalf("rows = %+v, want %d", rec.rows, len(want))
	}
	for i, w := range want {
		g := rec.rows[i]
		if g.Type != w.typ || g.Code != w.code || g.ReportID != w.report || g.Severity != w.sev ||
			g.CentralName != "c1" || g.InterfaceID != "c1-HmIP-RF" || g.Message == "" {
			t.Errorf("row %d = %+v, want %+v", i, g, w)
		}
	}
}

// TestDiagnosisTimelineSeedsTheOpenSet: a diagnosis already open when the
// timeline attaches is written as opened, so a central whose bring-up ran
// ahead of the wiring keeps its first outage on the timeline.
func TestDiagnosisTimelineSeedsTheOpenSet(t *testing.T) {
	tl := &diagnosisTimeline{
		central: "c1", summary: func(*hmevent.Diagnosis) string { return "" },
		open: map[string]hmevent.Diagnosis{}, seen: map[string]bool{"k2": true}, wake: make(chan struct{}, 1),
	}
	tl.seed([]hmevent.Diagnosis{
		{Key: "k1", Code: "circuit-open", Severity: "warning"},
		{Key: "k2", Code: "ccu-unreachable", Severity: "error"},
	})
	if len(tl.queue) != 1 || tl.queue[0].Code != "circuit-open" ||
		tl.queue[0].Type != hmenum.IncidentTypeDiagnosisOpened || tl.queue[0].Severity != hmenum.IncidentSeverityWarning ||
		tl.queue[0].Message != "circuit-open" {
		t.Errorf("seeded rows = %+v, want one opening of circuit-open (k2 was reached by a change)", tl.queue)
	}
}
