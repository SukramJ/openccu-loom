// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmapi

import "time"

// Diagnosis is one diagnosis of a central (ADR 0098): a condition with a
// lifecycle, keyed by (central, kind, scope), with one primary code from
// the shared diagnosis catalogue. It carries no text: a consumer renders
// the code through the catalogue, falling back along Parent to the nearest
// code it knows. It is the item of `GET /diagnoses` and the payload of the
// `diagnosis.changed` broadcast.
type Diagnosis struct {
	// Key identifies the condition; it is stable for as long as the
	// condition holds, across code changes.
	Key  string `json:"key"`
	Code string `json:"code"`
	// Parent is the ancestor chain of Code, nearest first.
	Parent         []string `json:"parent"`
	Kind           string   `json:"kind"`
	Severity       string   `json:"severity"`
	Responsibility string   `json:"responsibility"`
	Shared         []string `json:"shared"`
	// Likely marks an inferred verdict: the daemon could not observe the
	// cause directly.
	Likely bool           `json:"likely"`
	Scope  DiagnosisScope `json:"scope"`
	// Placeholders are the values the catalogue texts of Code take.
	Placeholders map[string]string `json:"placeholders"`
	// ReportID names the report that proves the diagnosis, when there is
	// one.
	ReportID string `json:"report_id,omitempty"`
	// State is `open` or `cleared`.
	State string `json:"state"`
	// Since is when the condition opened with this code.
	Since time.Time `json:"since"`
}

// DiagnosisScope says what a diagnosis is about.
type DiagnosisScope struct {
	Central     string `json:"central"`
	InterfaceID string `json:"interface_id,omitempty"`
	Device      string `json:"device,omitempty"`
}

// DiagnosisList is the body of `GET /diagnoses`: the open set.
type DiagnosisList struct {
	Items []Diagnosis `json:"items"`
}
