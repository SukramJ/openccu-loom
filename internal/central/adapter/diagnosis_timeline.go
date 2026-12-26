// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// AttachDiagnosisTimeline makes the incident journal of u a timeline of its
// diagnoses (ADR 0098): every diagnosis that opens, changes its code or
// clears writes one row through rec, carrying the code and the id of the
// report that proves it. It returns what detaches it, or nil when there is
// nothing to attach.
//
// Rows are written on a worker of their own, in the order the changes
// arrived: the recorder publishes under its lock, so a store write on the
// bus's path would hold every signal of the central until SQLite answers.
// Nothing is dropped; detaching writes what is queued before it returns.
// The rows are written under ctx's values but not its cancellation, so a
// daemon shutting down still records the diagnoses its last changes
// closed.
func AttachDiagnosisTimeline(ctx context.Context, u *central.Unit, rec reliability.IncidentRecorder, logger *slog.Logger) func() {
	if u == nil || u.EventBus == nil || rec == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	t := &diagnosisTimeline{
		ctx:     context.WithoutCancel(ctx),
		central: u.Name(),
		rec:     rec,
		summary: u.Diagnoses.Summary,
		logger:  logger,
		open:    map[string]hmevent.Diagnosis{},
		seen:    map[string]bool{},
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
		exited:  make(chan struct{}),
	}
	go t.run()
	unsubscribe := u.EventBus.Subscribe(func(e hmevent.DiagnosisChangedEvent) {
		t.observe(e.Diagnosis)
	})
	// The central's bring-up can start before the timeline attaches, so a
	// diagnosis can already be open: it is written as opened now. A key a
	// change has reached since the subscription is skipped, because that
	// change is newer than the open set read here.
	t.seed(u.Diagnoses.Open())
	return func() {
		unsubscribe()
		close(t.done)
		<-t.exited
	}
}

// diagnosisTimeline turns the diagnosis changes of one central into
// journal rows.
type diagnosisTimeline struct {
	ctx     context.Context
	central string
	rec     reliability.IncidentRecorder
	summary func(*hmevent.Diagnosis) string
	logger  *slog.Logger

	mu sync.Mutex
	// open is the diagnosis each key last opened with, so a change of
	// code also closes the code it replaces.
	open  map[string]hmevent.Diagnosis
	seen  map[string]bool
	queue []reliability.IncidentRecord

	wake   chan struct{}
	done   chan struct{}
	exited chan struct{}
}

// observe maps one change onto the rows it writes.
func (t *diagnosisTimeline) observe(d hmevent.Diagnosis) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.seen[d.Key] = true
	prev, had := t.open[d.Key]
	if d.State == hmevent.DiagnosisCleared {
		delete(t.open, d.Key)
		t.enqueueLocked(t.row(&d, hmenum.IncidentTypeDiagnosisCleared))
		return
	}
	if had && prev.Code == d.Code {
		// Only a placeholder moved; the timeline already has the opening.
		t.open[d.Key] = d
		return
	}
	if had {
		t.enqueueLocked(t.row(&prev, hmenum.IncidentTypeDiagnosisCleared))
	}
	t.open[d.Key] = d
	t.enqueueLocked(t.row(&d, hmenum.IncidentTypeDiagnosisOpened))
}

// seed writes the diagnoses open when the timeline attached.
func (t *diagnosisTimeline) seed(open []hmevent.Diagnosis) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range open {
		d := open[i]
		if t.seen[d.Key] {
			continue
		}
		t.open[d.Key] = d
		t.enqueueLocked(t.row(&d, hmenum.IncidentTypeDiagnosisOpened))
	}
}

// row is the journal row of d under typ. An opening carries the
// catalogue's severity of the code, a clearing is informational.
func (t *diagnosisTimeline) row(d *hmevent.Diagnosis, typ hmenum.IncidentType) reliability.IncidentRecord {
	sev := hmenum.IncidentSeverityInfo
	if typ == hmenum.IncidentTypeDiagnosisOpened {
		sev = incidentSeverityOf(d.Severity)
	}
	msg := t.summary(d)
	if msg == "" {
		msg = d.Code
	}
	centralName := d.Scope.CentralName
	if centralName == "" {
		centralName = t.central
	}
	return reliability.IncidentRecord{
		CentralName: centralName,
		InterfaceID: d.Scope.InterfaceID,
		Type:        typ,
		Severity:    sev,
		Message:     msg,
		Code:        d.Code,
		ReportID:    d.ReportID,
	}
}

// incidentSeverityOf maps a catalogue severity onto the journal's scale,
// which shares its vocabulary; an unknown one reads as a warning.
func incidentSeverityOf(s string) hmenum.IncidentSeverity {
	switch sev := hmenum.IncidentSeverity(s); sev {
	case hmenum.IncidentSeverityInfo, hmenum.IncidentSeverityWarning,
		hmenum.IncidentSeverityError, hmenum.IncidentSeverityCritical:
		return sev
	default:
		return hmenum.IncidentSeverityWarning
	}
}

func (t *diagnosisTimeline) enqueueLocked(r reliability.IncidentRecord) {
	t.queue = append(t.queue, r)
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// run writes queued rows until the timeline detaches, then writes what is
// left and exits.
func (t *diagnosisTimeline) run() {
	defer close(t.exited)
	for {
		select {
		case <-t.wake:
			t.flush()
		case <-t.done:
			t.flush()
			return
		}
	}
}

func (t *diagnosisTimeline) flush() {
	t.mu.Lock()
	rows := t.queue
	t.queue = nil
	t.mu.Unlock()
	for i := range rows {
		// A store failure only costs the row.
		if err := t.rec.RecordIncident(t.ctx, rows[i]); err != nil {
			t.logger.Warn("incident.timeline.write_failed",
				slog.String("central", rows[i].CentralName),
				slog.String("code", rows[i].Code),
				slog.Any("error", err))
		}
	}
}
