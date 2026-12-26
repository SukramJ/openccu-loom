// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// DiagnosticReportRow is one kept CCU diagnostic report: its head as
// columns, its full variant as JSON.
type DiagnosticReportRow struct {
	ID      string
	Central string
	Kind    string
	// Scope is the report's interface id, "" for the central.
	Scope   string
	Code    string
	Trigger string
	Outcome string
	Start   time.Time
	End     time.Time
	Pinned  bool
	Compact bool
	Body    []byte
}

// DiagnosticReportFilter narrows a list; an empty field matches all.
type DiagnosticReportFilter struct {
	Central string
	Kind    string
	Code    string
}

// DiagnosticReportsStore persists the CCU diagnostic reports (table
// diagnostic_reports). It shares the daemon database and does not own the
// handle.
type DiagnosticReportsStore struct {
	db *sql.DB
}

// NewDiagnosticReportsStore returns a store over db.
func NewDiagnosticReportsStore(db *sql.DB) *DiagnosticReportsStore {
	return &DiagnosticReportsStore{db: db}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Put inserts row or replaces the row of the same id.
func (s *DiagnosticReportsStore) Put(ctx context.Context, row *DiagnosticReportRow) error {
	_, err := s.db.ExecContext(ctx, `
        INSERT INTO diagnostic_reports
            (id, central_name, kind, scope, code, trigger_name, outcome, start_at, end_at, pinned, compact, body)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(id) DO UPDATE SET
            code = excluded.code, trigger_name = excluded.trigger_name, outcome = excluded.outcome,
            start_at = excluded.start_at, end_at = excluded.end_at, pinned = excluded.pinned,
            compact = excluded.compact, body = excluded.body
    `, row.ID, row.Central, row.Kind, row.Scope, row.Code, row.Trigger, row.Outcome,
		row.Start.UnixMilli(), row.End.UnixMilli(), boolInt(row.Pinned), boolInt(row.Compact), row.Body)
	if err != nil {
		return fmt.Errorf("diagnostic_reports.Put: %w", err)
	}
	return nil
}

// Prune deletes the unpinned reports of (central, kind, scope) beyond the
// newest keep, and reports how many it deleted.
func (s *DiagnosticReportsStore) Prune(ctx context.Context, central, kind, scope string, keep int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
        DELETE FROM diagnostic_reports
         WHERE central_name = ? AND kind = ? AND scope = ? AND pinned = 0
           AND id NOT IN (
               SELECT id FROM diagnostic_reports
                WHERE central_name = ? AND kind = ? AND scope = ?
                ORDER BY end_at DESC, id DESC
                LIMIT ?)
    `, central, kind, scope, central, kind, scope, keep)
	if err != nil {
		return 0, fmt.Errorf("diagnostic_reports.Prune: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// UnpinAll clears every pin: at boot no diagnosis is open.
func (s *DiagnosticReportsStore) UnpinAll(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE diagnostic_reports SET pinned = 0 WHERE pinned = 1`); err != nil {
		return fmt.Errorf("diagnostic_reports.UnpinAll: %w", err)
	}
	return nil
}

// List returns the heads matching f, newest first; Body stays nil.
func (s *DiagnosticReportsStore) List(ctx context.Context, f DiagnosticReportFilter) ([]DiagnosticReportRow, error) {
	rows, err := s.db.QueryContext(ctx, `
        SELECT id, central_name, kind, scope, code, trigger_name, outcome, start_at, end_at, pinned, compact
          FROM diagnostic_reports
         WHERE (? = '' OR central_name = ?) AND (? = '' OR kind = ?) AND (? = '' OR code = ?)
         ORDER BY end_at DESC, id DESC
    `, f.Central, f.Central, f.Kind, f.Kind, f.Code, f.Code)
	if err != nil {
		return nil, fmt.Errorf("diagnostic_reports.List: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []DiagnosticReportRow{}
	for rows.Next() {
		r, err := scanReportHead(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("diagnostic_reports.List: %w", err)
	}
	return out, nil
}

// Get returns the report of id with its body; ok is false when it is not
// kept.
func (s *DiagnosticReportsStore) Get(ctx context.Context, id string) (DiagnosticReportRow, bool, error) {
	row := s.db.QueryRowContext(ctx, `
        SELECT id, central_name, kind, scope, code, trigger_name, outcome, start_at, end_at, pinned, compact, body
          FROM diagnostic_reports WHERE id = ?`, id)
	var (
		r              DiagnosticReportRow
		start, end     int64
		pinned, compct int
	)
	err := row.Scan(&r.ID, &r.Central, &r.Kind, &r.Scope, &r.Code, &r.Trigger, &r.Outcome, &start, &end, &pinned, &compct, &r.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return DiagnosticReportRow{}, false, nil
	}
	if err != nil {
		return DiagnosticReportRow{}, false, fmt.Errorf("diagnostic_reports.Get: %w", err)
	}
	r.Start, r.End = time.UnixMilli(start).UTC(), time.UnixMilli(end).UTC()
	r.Pinned, r.Compact = pinned == 1, compct == 1
	return r, true, nil
}

func scanReportHead(rows *sql.Rows) (DiagnosticReportRow, error) {
	var (
		r              DiagnosticReportRow
		start, end     int64
		pinned, compct int
	)
	if err := rows.Scan(&r.ID, &r.Central, &r.Kind, &r.Scope, &r.Code, &r.Trigger, &r.Outcome, &start, &end, &pinned, &compct); err != nil {
		return r, fmt.Errorf("diagnostic_reports scan: %w", err)
	}
	r.Start, r.End = time.UnixMilli(start).UTC(), time.UnixMilli(end).UTC()
	r.Pinned, r.Compact = pinned == 1, compct == 1
	return r, nil
}
