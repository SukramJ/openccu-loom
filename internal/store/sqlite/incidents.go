// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Default retention limits for IncidentStore helpers.
const (
	// DefaultMaxAgeDays is the default TTL for stored incidents (7 days).
	DefaultMaxAgeDays = 7
	// DefaultMaxPerType is the default per-type incident cap.
	DefaultMaxPerType = 20
)

// Incident is a single row in the incidents table.
type Incident struct {
	ID          int64
	CentralName string
	InterfaceID string
	Type        hmenum.IncidentType
	Severity    hmenum.IncidentSeverity
	Message     string
	Details     string
	// Code is the diagnosis code of a timeline row (ADR 0098); empty for
	// a row no diagnosis stands behind.
	Code string
	// ReportID names the report that proves the row's diagnosis; empty
	// when no report was cut.
	ReportID string
	// JournalExcerpt holds a short excerpt from the diagnostic journal at the
	// time the incident was recorded.
	JournalExcerpt string
	FirstSeen      time.Time
	LastSeen       time.Time
	Count          int
}

// incidentColumns is the column list every read selects, in the order
// [scanIncidents] scans it.
const incidentColumns = `id, COALESCE(interface_id, ''), type, severity, message, COALESCE(details, ''), ` +
	`COALESCE(journal_excerpt, ''), COALESCE(code, ''), COALESCE(report_id, ''), first_seen, last_seen, count`

// scanIncidents reads every row of a query over [incidentColumns] and
// closes rows.
func scanIncidents(rows *sql.Rows, centralName, what string) ([]Incident, error) {
	defer func() { _ = rows.Close() }()
	var out []Incident
	for rows.Next() {
		inc := Incident{CentralName: centralName}
		var typ, sev string
		if err := rows.Scan(&inc.ID, &inc.InterfaceID, &typ, &sev, &inc.Message, &inc.Details,
			&inc.JournalExcerpt, &inc.Code, &inc.ReportID, &inc.FirstSeen, &inc.LastSeen, &inc.Count); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		inc.Type = hmenum.IncidentType(typ)
		inc.Severity = hmenum.IncidentSeverity(sev)
		out = append(out, inc)
	}
	return out, rows.Err()
}

// IncidentStore persists diagnostic incidents.
type IncidentStore struct {
	db *sql.DB
}

// NewIncidentStore returns a store backed by db.
func NewIncidentStore(db *sql.DB) *IncidentStore { return &IncidentStore{db: db} }

// Record inserts a new incident and returns its ID. Deduplication and
// counter-bumping for repeated occurrences is the caller's concern
// (typically a rate-limiter in front of Record).
func (s *IncidentStore) Record(ctx context.Context, inc Incident) (int64, error) {
	const q = `
INSERT INTO incidents (central_name, interface_id, type, severity, message, details, journal_excerpt, code, report_id, first_seen, last_seen, count)
VALUES (?, NULLIF(?, ''), ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 1)`
	res, err := s.db.ExecContext(
		ctx, q,
		inc.CentralName, inc.InterfaceID, string(inc.Type), string(inc.Severity), inc.Message, inc.Details, inc.JournalExcerpt,
		inc.Code, inc.ReportID,
	)
	if err != nil {
		return 0, fmt.Errorf("sqlite: record incident: %w", err)
	}
	return res.LastInsertId()
}

// BumpIfRecent merges a duplicate incident with an existing row whose
// (central, interface, type, severity, message, code, report id) tuple
// matches and
// whose LastSeen is within the supplied window. Returns true when a
// match was found and updated.
func (s *IncidentStore) BumpIfRecent(ctx context.Context, inc Incident, window time.Duration) (bool, error) {
	const q = `
UPDATE incidents
SET last_seen = CURRENT_TIMESTAMP, count = count + 1, details = COALESCE(NULLIF(?, ''), details)
WHERE id = (
    SELECT id FROM incidents
    WHERE central_name = ?
      AND COALESCE(interface_id, '') = ?
      AND type = ?
      AND severity = ?
      AND message = ?
      AND COALESCE(code, '') = ?
      AND COALESCE(report_id, '') = ?
      AND last_seen > datetime('now', ?)
    ORDER BY last_seen DESC
    LIMIT 1
)`
	offset := fmt.Sprintf("-%d seconds", int64(window.Seconds()))
	res, err := s.db.ExecContext(
		ctx, q,
		inc.Details,
		inc.CentralName, inc.InterfaceID, string(inc.Type), string(inc.Severity), inc.Message, inc.Code, inc.ReportID, offset,
	)
	if err != nil {
		return false, fmt.Errorf("sqlite: bump incident: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// GetAllIncidents returns all incidents for central ordered by last_seen
// descending.
func (s *IncidentStore) GetAllIncidents(ctx context.Context, centralName string) ([]Incident, error) {
	q := `
SELECT ` + incidentColumns + `
FROM incidents WHERE central_name = ?
ORDER BY last_seen DESC`
	rows, err := s.db.QueryContext(ctx, q, centralName)
	if err != nil {
		return nil, fmt.Errorf("sqlite: get all incidents: %w", err)
	}
	return scanIncidents(rows, centralName, "sqlite: scan all incident")
}

// GetIncidentsFiltered returns incidents for centralName bounded by
// last_seen (the same column GetAllIncidents/Recent order by), newest
// first. A zero since/until disables that bound; limit<=0 returns every
// matching row. Mirrors the /audit durable-query shape (device/since/
// until/limit pushed to SQL) so GET /incidents can filter without
// pulling every row across every central into memory first.
func (s *IncidentStore) GetIncidentsFiltered(ctx context.Context, centralName string, since, until time.Time, limit int) ([]Incident, error) {
	q := `
SELECT ` + incidentColumns + `
FROM incidents WHERE central_name = ?`
	args := []any{centralName}
	if !since.IsZero() {
		q += " AND last_seen >= ?"
		args = append(args, since.UTC().Format("2006-01-02 15:04:05"))
	}
	if !until.IsZero() {
		q += " AND last_seen < ?"
		args = append(args, until.UTC().Format("2006-01-02 15:04:05"))
	}
	q += " ORDER BY last_seen DESC"
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: get filtered incidents: %w", err)
	}
	return scanIncidents(rows, centralName, "sqlite: scan filtered incident")
}

// GetIncidentsByType returns all incidents of incidentType for central.
func (s *IncidentStore) GetIncidentsByType(ctx context.Context, centralName string, incidentType hmenum.IncidentType) ([]Incident, error) {
	q := `
SELECT ` + incidentColumns + `
FROM incidents WHERE central_name = ? AND type = ?
ORDER BY last_seen DESC`
	rows, err := s.db.QueryContext(ctx, q, centralName, string(incidentType))
	if err != nil {
		return nil, fmt.Errorf("sqlite: get incidents by type: %w", err)
	}
	return scanIncidents(rows, centralName, "sqlite: scan incident by type")
}

// PurgeOld removes incidents older than maxAgeDays for central.
func (s *IncidentStore) PurgeOld(ctx context.Context, centralName string, maxAgeDays int) (int64, error) {
	if maxAgeDays <= 0 {
		maxAgeDays = DefaultMaxAgeDays
	}
	offset := fmt.Sprintf("-%d days", maxAgeDays)
	res, err := s.db.ExecContext(
		ctx,
		`DELETE FROM incidents WHERE central_name = ? AND last_seen < datetime('now', ?)`,
		centralName, offset,
	)
	if err != nil {
		return 0, fmt.Errorf("sqlite: purge old incidents: %w", err)
	}
	return res.RowsAffected()
}

// EnforcePerTypeCap removes the oldest incidents that exceed maxPerType
// for each incident type for central. A single DELETE with a window function
// replaces the previous N+1 query pattern.
func (s *IncidentStore) EnforcePerTypeCap(ctx context.Context, centralName string, maxPerType int) error {
	if maxPerType <= 0 {
		maxPerType = DefaultMaxPerType
	}
	// ROW_NUMBER() OVER (PARTITION BY type ORDER BY last_seen DESC) assigns
	// rank 1 to the most-recent row per type; rows ranked > maxPerType are
	// deleted in one statement regardless of how many distinct types exist.
	const q = `
DELETE FROM incidents
WHERE central_name = ?
  AND id IN (
      SELECT id FROM (
          SELECT id,
                 ROW_NUMBER() OVER (PARTITION BY type ORDER BY last_seen DESC) AS rn
          FROM incidents
          WHERE central_name = ?
      )
      WHERE rn > ?
  )`
	if _, err := s.db.ExecContext(ctx, q, centralName, centralName, maxPerType); err != nil {
		return fmt.Errorf("sqlite: enforce per-type cap: %w", err)
	}
	return nil
}

// GetIncidentsByInterface returns all incidents for the given interface ID.
func (s *IncidentStore) GetIncidentsByInterface(ctx context.Context, centralName, interfaceID string) ([]Incident, error) {
	q := `
SELECT ` + incidentColumns + `
FROM incidents WHERE central_name = ? AND interface_id = ?
ORDER BY last_seen DESC`
	rows, err := s.db.QueryContext(ctx, q, centralName, interfaceID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: get incidents by interface: %w", err)
	}
	return scanIncidents(rows, centralName, "sqlite: scan incident by interface")
}

// IncidentCount returns the total number of incidents stored for central.
func (s *IncidentStore) IncidentCount(ctx context.Context, centralName string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM incidents WHERE central_name = ?`, centralName).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: incident count: %w", err)
	}
	return n, nil
}

// ClearIncidents removes all incident rows for central from the database.
func (s *IncidentStore) ClearIncidents(ctx context.Context, centralName string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM incidents WHERE central_name = ?`, centralName)
	if err != nil {
		return fmt.Errorf("sqlite: clear incidents: %w", err)
	}
	return nil
}

// RecordWithLimits records an incident and applies TTL purge + per-type
// cap in a single convenient call. Suitable for production use where
// both limits should be enforced automatically.
func (s *IncidentStore) RecordWithLimits(ctx context.Context, inc Incident, maxAgeDays, maxPerType int) (int64, error) {
	id, err := s.Record(ctx, inc)
	if err != nil {
		return 0, err
	}
	if _, err := s.PurgeOld(ctx, inc.CentralName, maxAgeDays); err != nil {
		return id, fmt.Errorf("sqlite: post-record purge: %w", err)
	}
	if err := s.EnforcePerTypeCap(ctx, inc.CentralName, maxPerType); err != nil {
		return id, fmt.Errorf("sqlite: post-record cap: %w", err)
	}
	return id, nil
}

// RecordIncidentCtx is a convenience wrapper around [RecordWithLimits] that
// accepts individual fields rather than a full [Incident] struct. Default
// retention limits apply.
func (s *IncidentStore) RecordIncidentCtx(ctx context.Context, centralName, interfaceID string,
	incType hmenum.IncidentType, severity hmenum.IncidentSeverity, message string,
) error {
	inc := Incident{
		CentralName: centralName,
		InterfaceID: interfaceID,
		Type:        incType,
		Severity:    severity,
		Message:     message,
	}
	_, err := s.RecordWithLimits(ctx, inc, DefaultMaxAgeDays, DefaultMaxPerType)
	return err
}

// RecordIncident implements [reliability.IncidentRecorder]. It applies
// BumpIfRecent deduplication within a 5-minute window before falling back to
// a fresh insert so repeated occurrences of the same incident (e.g. circuit
// breaker tripping on every retry burst) do not produce unbounded rows.
// Default retention limits (DefaultMaxAgeDays / DefaultMaxPerType) are
// enforced on every insert path via RecordWithLimits.
//
// Errors are returned to the caller. The writer of the incident timeline
// (internal/central/adapter/diagnosis_timeline.go) logs them and drops the row.
func (s *IncidentStore) RecordIncident(ctx context.Context, inc reliability.IncidentRecord) error {
	row := Incident{
		CentralName: inc.CentralName,
		InterfaceID: inc.InterfaceID,
		Type:        inc.Type,
		Severity:    inc.Severity,
		Message:     inc.Message,
		Details:     inc.Details,
		Code:        inc.Code,
		ReportID:    inc.ReportID,
	}
	// Try deduplication first — within a 5-minute window the same
	// (central, interface, type, severity, message, code, report id) tuple is
	// merged into the existing row rather than generating a new one.
	bumped, err := s.BumpIfRecent(ctx, row, 5*time.Minute)
	if err != nil {
		return fmt.Errorf("sqlite: RecordIncident bump: %w", err)
	}
	if bumped {
		return nil
	}
	_, err = s.RecordWithLimits(ctx, row, DefaultMaxAgeDays, DefaultMaxPerType)
	return err
}

// Recent returns the most recent limit incidents (all severities).
func (s *IncidentStore) Recent(ctx context.Context, centralName string, limit int) ([]Incident, error) {
	q := `
SELECT ` + incidentColumns + `
FROM incidents WHERE central_name = ?
ORDER BY last_seen DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, q, centralName, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlite: recent incidents: %w", err)
	}
	return scanIncidents(rows, centralName, "sqlite: scan incident")
}
