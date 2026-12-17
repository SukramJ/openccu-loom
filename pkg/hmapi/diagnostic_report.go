// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package hmapi

import "time"

// ReportSchemaID names the frame of a CCU diagnostic report and its
// version (ADR 0098). A reader that finds another value does not read the
// document as this one.
const ReportSchemaID = "openccu-loom.report/v1"

// The variants of a report.
const (
	// ReportVariantFull is the report as recorded: no secret, but every
	// identifier. It stays with the operator or an assistant they trust.
	ReportVariantFull = "full"
	// ReportVariantPublic is the report with every identifier replaced by
	// a per-report token: fit for a public issue.
	ReportVariantPublic = "public"
)

// The triggers that cut a report.
const (
	// ReportTriggerOnDemand is a cut an operator or an assistant asked for.
	ReportTriggerOnDemand = "on-demand"
	// ReportTriggerOffline is a cut when a diagnosis opened on a central
	// that had reached ready before: an interface lost its registration or
	// the CCU stopped answering.
	ReportTriggerOffline = "offline"
	// ReportTriggerStart is a cut when a diagnosis opened before the
	// central's first bring-up reached ready.
	ReportTriggerStart = "start"
	// ReportTriggerRecovered is the re-cut of a kept report once its
	// diagnosis cleared: classified over the whole window, kept compact.
	ReportTriggerRecovered = "recovered"
)

// The outcomes of a report.
const (
	// ReportOutcomeSucceeded is a window with no diagnosis open at its end.
	ReportOutcomeSucceeded = "succeeded"
	// ReportOutcomeFailed is a window with a diagnosis open at its end.
	ReportOutcomeFailed = "failed"
	// ReportOutcomeRecovered is a window whose diagnosis cleared.
	ReportOutcomeRecovered = "recovered"
	// ReportOutcomeCancelled is a window that ended because its central
	// left.
	ReportOutcomeCancelled = "cancelled"
)

// The results of a probe finding and of a step.
const (
	FindingResultPass       = "pass"
	FindingResultFail       = "fail"
	FindingResultProbeNoRun = "probe-not-run"
)

// DiagnosticReport is one CCU diagnostic report (schema
// [ReportSchemaID]): an immutable record of one operation or rolling
// window that proves a diagnosis.
type DiagnosticReport struct {
	Schema  string `json:"schema"`
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Variant string `json:"variant"`
	// Scope is what the report is about; the multi-CCU dimension.
	Scope   DiagnosisScope `json:"scope"`
	Trigger string         `json:"trigger"`
	Start   time.Time      `json:"start"`
	End     time.Time      `json:"end"`
	Outcome string         `json:"outcome"`
	Module  ReportModule   `json:"module"`
	Backend ReportBackend  `json:"backend"`
	// Topology is how the CCU reaches the daemon back.
	Topology ReportTopology `json:"topology"`
	Steps    []ReportStep   `json:"steps"`
	// Calls are the RPC calls of the window: never their parameters.
	Calls []ReportCall `json:"calls"`
	// Log is the debug-level capture of the window, whatever the host's
	// log level.
	Log []ReportLogRecord `json:"log"`
	// Diagnosis is the verdict the report proves; nil when none held.
	Diagnosis *ReportDiagnosis `json:"diagnosis,omitempty"`
	// Findings are the probes' results; a probe that could not run
	// carries [FindingResultProbeNoRun] and its reason, never a pass.
	Findings []ReportFinding `json:"findings"`
	// Compact marks a report whose calls and log were dropped once its
	// diagnosis cleared.
	Compact bool `json:"compact,omitempty"`
	// Truncated names what the size cap cut.
	Truncated []ReportTruncation `json:"truncated,omitempty"`
	// Salt keys the tokens of the public variant: one random value per
	// report. The public variant omits it.
	Salt string `json:"salt,omitempty"`
}

// ReportModule is the software that recorded the report.
type ReportModule struct {
	Version   string `json:"version"`
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

// ReportBackend is the CCU side of the report.
type ReportBackend struct {
	// SystemType is the central's system type (`ccu` or `openccu-lite`).
	SystemType string `json:"system_type"`
	// Host is the central's configured host.
	Host string `json:"host"`
	// Product and Firmware are what the CCU reported; empty when it was
	// not read.
	Product    string            `json:"product,omitempty"`
	Firmware   string            `json:"firmware,omitempty"`
	Interfaces []ReportInterface `json:"interfaces"`
}

// ReportInterface is one configured interface of the central.
type ReportInterface struct {
	// ID is the central-scoped interface id (`<central>-<interface>`).
	ID string `json:"id"`
	// Type is the interface process (`HmIP-RF`, `BidCos-RF`, …).
	Type      string `json:"type"`
	Transport string `json:"transport"`
	TLS       bool   `json:"tls"`
}

// ReportTopology is the callback path of the central.
type ReportTopology struct {
	Listeners []ReportListener `json:"listeners"`
	// AdvertisedHost is the host announced to the CCU; empty when it could
	// not be determined, or when the central needs no callback.
	AdvertisedHost string `json:"advertised_host,omitempty"`
	// AdvertisedHostSource says how it was chosen: `override`, `egress`,
	// `undetermined` or `none` (no callback needed).
	AdvertisedHostSource string `json:"advertised_host_source"`
	// AllowList reports whether the callback source allow-list is on.
	AllowList bool `json:"allow_list"`
	// Deployment is the deployment form: `bare`, `container`, `ha-addon`.
	Deployment string `json:"deployment"`
}

// ReportListener is one callback listener.
type ReportListener struct {
	Protocol string `json:"protocol"`
	// Port is the effective port when bound, else the configured one.
	Port  int    `json:"port,omitempty"`
	Bound bool   `json:"bound"`
	Error string `json:"error,omitempty"`
}

// ReportStep is one step of the window's timeline.
type ReportStep struct {
	Number int       `json:"number"`
	Name   string    `json:"name"`
	Start  time.Time `json:"start"`
	// DurationMS is the step's duration in milliseconds.
	DurationMS int64  `json:"duration_ms"`
	Result     string `json:"result"`
	Error      string `json:"error,omitempty"`
}

// ReportCall is one RPC call; never its parameters.
type ReportCall struct {
	At         time.Time `json:"at"`
	Method     string    `json:"method"`
	Interface  string    `json:"interface,omitempty"`
	DurationMS int64     `json:"duration_ms"`
	// Outcome is `ok`, `fault` or `error`.
	Outcome   string `json:"outcome"`
	FaultCode *int   `json:"fault_code,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ReportLogRecord is one captured log record.
type ReportLogRecord struct {
	At      time.Time         `json:"at"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// ReportDiagnosis is the verdict of a report, with the catalogue's texts
// in the report's language and the evidence that proves it.
type ReportDiagnosis struct {
	Code           string            `json:"code"`
	Parent         []string          `json:"parent"`
	Responsibility string            `json:"responsibility"`
	Shared         []string          `json:"shared"`
	Likely         bool              `json:"likely"`
	Severity       string            `json:"severity"`
	Summary        string            `json:"summary"`
	Steps          []ReportGuideStep `json:"steps"`
	Evidence       []string          `json:"evidence"`
	Placeholders   map[string]string `json:"placeholders"`
}

// ReportGuideStep is one guided step of the catalogue.
type ReportGuideStep struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// ReportFinding is one probe's result.
type ReportFinding struct {
	Probe string `json:"probe"`
	// Result is `pass`, `fail` or `probe-not-run`.
	Result string `json:"result"`
	// Detail is what the probe observed, or why it did not run.
	Detail string `json:"detail,omitempty"`
	// Diagnosis is the catalogue code the failure points at, if any.
	Diagnosis string `json:"diagnosis,omitempty"`
}

// ReportTruncation names one section the size cap shortened and how
// many entries it dropped.
type ReportTruncation struct {
	Section string `json:"section"`
	Dropped int    `json:"dropped"`
}

// DiagnosticReportHead is one entry of the report list.
type DiagnosticReportHead struct {
	ID      string         `json:"id"`
	Kind    string         `json:"kind"`
	Scope   DiagnosisScope `json:"scope"`
	Trigger string         `json:"trigger"`
	Start   time.Time      `json:"start"`
	End     time.Time      `json:"end"`
	Outcome string         `json:"outcome"`
	// Code is the diagnosis code; empty when none held.
	Code string `json:"code,omitempty"`
	// Pinned marks a report behind an open diagnosis: retention keeps it.
	Pinned  bool `json:"pinned"`
	Compact bool `json:"compact,omitempty"`
}

// DiagnosticReportList is the body of the report list.
type DiagnosticReportList struct {
	Items []DiagnosticReportHead `json:"items"`
}

// DiagnosticReportCutRequest is the body of an on-demand cut.
type DiagnosticReportCutRequest struct {
	Central     string `json:"central"`
	InterfaceID string `json:"interface_id,omitempty"`
}
