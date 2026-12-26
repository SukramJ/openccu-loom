// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// KeepPerScope is how many reports retention keeps per (central, kind,
// scope), go-fabric's count per kind; a pinned report comes on top.
const KeepPerScope = 20

// Errors of an on-demand cut.
var (
	ErrUnknownCentral   = errors.New("diagnosis: unknown central")
	ErrUnknownInterface = errors.New("diagnosis: unknown interface")
	// ErrInvalidCut is a request the cut cannot serve: an unknown kind, a
	// command report without an address, a window out of range.
	ErrInvalidCut = errors.New("diagnosis: invalid cut request")
)

// MaxCommandWindow bounds the window of a command report: the ring keeps
// a bounded number of writes, so a longer window promises what it cannot
// hold.
const MaxCommandWindow = 24 * time.Hour

// ReportStore is the persistence the report service needs.
type ReportStore interface {
	Put(ctx context.Context, row *sqlite.DiagnosticReportRow) error
	Prune(ctx context.Context, central, kind, scope string, keep int) (int64, error)
	UnpinAll(ctx context.Context) error
	List(ctx context.Context, f sqlite.DiagnosticReportFilter) ([]sqlite.DiagnosticReportRow, error)
	Get(ctx context.Context, id string) (sqlite.DiagnosticReportRow, bool, error)
}

// ReportsConfig wires a [Reports] service.
type ReportsConfig struct {
	Store   ReportStore
	Rules   *RedactionRules
	Catalog *Catalog
	// Env returns the host's facts about a central.
	Env func(central string) Env
	// Recorder returns the recorder of a central, for an on-demand cut.
	Recorder func(central string) (*Recorder, bool)
	Logger   *slog.Logger
	// Audit records a report somebody asked for. The cuts the recorders make
	// themselves leave no entry. Nil records nothing.
	Audit audit.Recorder
}

// Reports is the daemon's report service: it renders the recorders' cuts
// into reports, keeps them with retention and pinning, and serves them.
// One per daemon, shared by every central.
type Reports struct {
	cfg   ReportsConfig
	queue chan Cut
	done  chan struct{}
	once  sync.Once
}

// NewReports starts the service: it unpins every kept report (no
// diagnosis is open at boot) and starts the worker that keeps the cuts
// the recorders hand over. [Reports.Close] stops it.
func NewReports(ctx context.Context, cfg *ReportsConfig) (*Reports, error) {
	if cfg.Store == nil || cfg.Rules == nil || cfg.Catalog == nil || cfg.Env == nil {
		return nil, errors.New("diagnosis: reports need a store, rules, a catalogue and an env")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if err := cfg.Store.UnpinAll(ctx); err != nil {
		return nil, err
	}
	s := &Reports{cfg: *cfg, queue: make(chan Cut, 64), done: make(chan struct{})}
	go s.run(context.WithoutCancel(ctx))
	return s, nil
}

// Keep implements [ReportSink]. It never blocks: a cut that finds the
// queue full is dropped and logged.
func (s *Reports) Keep(c Cut) {
	if s == nil {
		return
	}
	select {
	case s.queue <- c:
	default:
		s.cfg.Logger.Warn("diagnosis.report.dropped", slog.String("central", c.Central), slog.String("report", c.ID))
	}
}

// Close stops the worker after it kept every queued cut.
func (s *Reports) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		close(s.queue)
		<-s.done
	})
}

// run keeps the queued cuts. Its lifetime is the service's, not the
// boot context's: it ends when Close closes the queue, so the cuts of the
// centrals' teardown are still kept.
func (s *Reports) run(ctx context.Context) {
	defer close(s.done)
	for c := range s.queue {
		if _, err := s.store(ctx, &c); err != nil {
			s.cfg.Logger.Warn("diagnosis.report.keep_failed", slog.String("central", c.Central),
				slog.String("report", c.ID), slog.String("err", err.Error()))
		}
	}
}

// store renders a cut, keeps it and applies retention.
func (s *Reports) store(ctx context.Context, c *Cut) (hmapi.DiagnosticReport, error) {
	env := s.cfg.Env(c.Central)
	r := Assemble(c, &env, s.cfg.Catalog, s.cfg.Rules.NewSalt())
	Fit(&r, MaxReportBytes)
	body, err := json.Marshal(r)
	if err != nil {
		return r, fmt.Errorf("diagnosis: encode report: %w", err)
	}
	// Retention runs per scope: an interface for the reachability kind, the
	// device for the command kind.
	scope := c.InterfaceID
	if c.Command != nil {
		scope = c.Command.Device
	}
	row := sqlite.DiagnosticReportRow{
		ID: r.ID, Central: c.Central, Kind: r.Kind, Scope: scope, Trigger: r.Trigger,
		Outcome: r.Outcome, Start: r.Start, End: r.End, Pinned: c.Pinned, Compact: c.Compact, Body: body,
	}
	if r.Diagnosis != nil {
		row.Code = r.Diagnosis.Code
	}
	if err := s.cfg.Store.Put(ctx, &row); err != nil {
		return r, err
	}
	if _, err := s.cfg.Store.Prune(ctx, c.Central, r.Kind, scope, KeepPerScope); err != nil {
		return r, err
	}
	return r, nil
}

// CutNow cuts a report on demand, keeps it and returns its full variant:
// of kind ccu-reachability for the central (of one interface when
// InterfaceID is set), or of kind command for the device or channel at
// Address over the window.
func (s *Reports) CutNow(ctx context.Context, req *hmapi.DiagnosticReportCutRequest) (hmapi.DiagnosticReport, error) {
	kind := req.Kind
	if kind == "" {
		kind = KindCCUReachability
	}
	var window time.Duration
	switch kind {
	case KindCCUReachability:
	case KindCommand:
		if req.Address == "" {
			return hmapi.DiagnosticReport{}, fmt.Errorf("%w: a command report needs an address", ErrInvalidCut)
		}
		window = time.Duration(req.WindowSeconds) * time.Second
		if req.WindowSeconds < 0 || window > MaxCommandWindow {
			return hmapi.DiagnosticReport{}, fmt.Errorf("%w: window_seconds must lie in 0..%d", ErrInvalidCut, int(MaxCommandWindow/time.Second))
		}
	default:
		return hmapi.DiagnosticReport{}, fmt.Errorf("%w: unknown kind %q", ErrInvalidCut, kind)
	}
	if s.cfg.Recorder == nil {
		return hmapi.DiagnosticReport{}, ErrUnknownCentral
	}
	rec, ok := s.cfg.Recorder(req.Central)
	if !ok || rec == nil {
		return hmapi.DiagnosticReport{}, ErrUnknownCentral
	}
	var c Cut
	if kind == KindCommand {
		c, ok = rec.CutCommand(req.Address, window)
	} else {
		c, ok = rec.Cut(req.InterfaceID)
	}
	if !ok {
		if kind == KindCCUReachability && req.InterfaceID != "" {
			return hmapi.DiagnosticReport{}, ErrUnknownInterface
		}
		return hmapi.DiagnosticReport{}, ErrUnknownCentral
	}
	rep, err := s.store(ctx, &c)
	if err != nil {
		return rep, err
	}
	audit.RecordFrom(ctx, s.cfg.Audit, audit.Entry{
		Action: audit.ActionDiagnosticReport, Central: req.Central, DeviceAddress: req.Address,
		Note: audit.SourceNote(ctx, "kind="+kind+" id="+rep.ID),
	})
	return rep, nil
}

// CutCommandSpan cuts a report of kind command for the device or channel
// at address on central over the span from start to end (the span
// bounded to [MaxCommandWindow]), keeps it before it returns and returns
// its full variant. It is how another surface's own report refers to the
// daemon's view of the same writes: the reference stays valid because
// the report is kept synchronously, under ctx, not queued.
func (s *Reports) CutCommandSpan(ctx context.Context, central, address string, start, end time.Time, trigger string) (hmapi.DiagnosticReport, error) {
	if address == "" {
		return hmapi.DiagnosticReport{}, fmt.Errorf("%w: a command report needs an address", ErrInvalidCut)
	}
	if s.cfg.Recorder == nil {
		return hmapi.DiagnosticReport{}, ErrUnknownCentral
	}
	rec, ok := s.cfg.Recorder(central)
	if !ok || rec == nil {
		return hmapi.DiagnosticReport{}, ErrUnknownCentral
	}
	if !end.IsZero() && end.Sub(start) > MaxCommandWindow {
		start = end.Add(-MaxCommandWindow)
	}
	c, ok := rec.CutCommandSpan(address, start, end, trigger)
	if !ok {
		return hmapi.DiagnosticReport{}, ErrUnknownCentral
	}
	return s.store(ctx, &c)
}

// DeviceHistory returns what the recorder of central saw of the device
// at address while the daemon ran (see [Recorder.DeviceHistory]); false
// when the central is unknown or its recorder saw nothing of the device.
func (s *Reports) DeviceHistory(central, address string) (DeviceHistory, bool) {
	if s == nil || s.cfg.Recorder == nil {
		return DeviceHistory{}, false
	}
	rec, ok := s.cfg.Recorder(central)
	if !ok || rec == nil {
		return DeviceHistory{}, false
	}
	return rec.DeviceHistory(address)
}

// List returns the heads of the kept reports matching f, newest first.
func (s *Reports) List(ctx context.Context, central, kind, code string) ([]hmapi.DiagnosticReportHead, error) {
	rows, err := s.cfg.Store.List(ctx, sqlite.DiagnosticReportFilter{Central: central, Kind: kind, Code: code})
	if err != nil {
		return nil, err
	}
	out := make([]hmapi.DiagnosticReportHead, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		scope := hmapi.DiagnosisScope{Central: r.Central, InterfaceID: r.Scope}
		if r.Kind == KindCommand {
			scope = hmapi.DiagnosisScope{Central: r.Central, Device: r.Scope}
		}
		out = append(out, hmapi.DiagnosticReportHead{
			ID: r.ID, Kind: r.Kind, Scope: scope,
			Trigger: r.Trigger, Start: r.Start, End: r.End, Outcome: r.Outcome, Code: r.Code,
			Pinned: r.Pinned, Compact: r.Compact,
		})
	}
	return out, nil
}

// Get returns the report of id in variant (full or public); ok is false
// when it is not kept.
func (s *Reports) Get(ctx context.Context, id, variant string) (hmapi.DiagnosticReport, bool, error) {
	row, ok, err := s.cfg.Store.Get(ctx, id)
	if err != nil || !ok {
		return hmapi.DiagnosticReport{}, ok, err
	}
	var r hmapi.DiagnosticReport
	if err := json.Unmarshal(row.Body, &r); err != nil {
		return r, false, fmt.Errorf("diagnosis: decode report %s: %w", id, err)
	}
	if variant == hmapi.ReportVariantPublic {
		r = Public(&r, s.cfg.Rules)
	}
	return r, true, nil
}

// Rules returns the redaction rules the service applies.
func (s *Reports) Rules() *RedactionRules { return s.cfg.Rules }
