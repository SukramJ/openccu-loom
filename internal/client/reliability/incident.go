// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package reliability

import (
	"context"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// IncidentRecorder is the contract the incident timeline writes through.
// The daemon's implementation is the SQLite store wrapped so a stored row
// is also published (adapter.PublishingIncidentRecorder); the diagnosis
// timeline (adapter.AttachDiagnosisTimeline) is its writer.
//
// The call is synchronous; an implementation may still store the record later.
type IncidentRecorder interface {
	// RecordIncident persists one incident. The implementation is
	// expected to handle deduplication (e.g. SQLite BumpIfRecent).
	// The caller logs a returned error and goes on — incidents are
	// best-effort.
	RecordIncident(ctx context.Context, inc IncidentRecord) error
}

// IncidentRecord is the wire-format-neutral payload an
// [IncidentRecorder] consumes.
type IncidentRecord struct {
	CentralName string
	InterfaceID string
	Type        hmenum.IncidentType
	Severity    hmenum.IncidentSeverity
	Message     string
	Details     string
	// Code is the diagnosis code of a timeline row; empty for a row no
	// diagnosis stands behind.
	Code string
	// ReportID names the report that proves the row's diagnosis.
	ReportID string
}
