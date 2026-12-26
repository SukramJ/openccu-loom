// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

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
	// ReportTriggerMatter is a cut of kind command for the device behind a
	// Matter endpoint, made when the Matter bridge cut its own command
	// report for that endpoint; the bridge's report refers to it.
	ReportTriggerMatter = "matter"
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
	// Target is the device a report of kind `command` is about, as the
	// device model saw it at the cut; absent for other kinds.
	Target *ReportTarget `json:"target,omitempty"`
	// Commands are the writes to the target in the report's window, oldest
	// first; absent for other kinds.
	Commands []ReportCommand `json:"commands,omitempty"`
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
	// Refused lists the peers whose connections the allowed callback
	// sources refused on this listener in the window, newest first. The
	// listeners close a refused connection before it names a central, so
	// the list is the same in every central's report.
	Refused []ReportRefusedPeer `json:"refused,omitempty"`
}

// ReportRefusedPeer is one peer the allowed callback sources refused.
type ReportRefusedPeer struct {
	// Peer is the peer's address; empty when it was not an IP address. The
	// public variant replaces it with a host token.
	Peer string `json:"peer"`
	// Count is the number of refused connections in the window.
	Count int `json:"count"`
	// Last is when the newest of them was refused.
	Last time.Time `json:"last"`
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

// ReportTarget is the device of a `command` report at the cut.
type ReportTarget struct {
	// Address is the device or channel address the report was cut for.
	Address     string `json:"address"`
	InterfaceID string `json:"interface_id,omitempty"`
	// Known is false when the central's device model does not hold the
	// device; the flags below are then unset.
	Known bool   `json:"known"`
	Model string `json:"model,omitempty"`
	// RxMode is the RX_MODE bit set of the device description (1 ALWAYS,
	// 2 BURST, 4 CONFIG, 8 WAKEUP, 16 LAZY_CONFIG).
	RxMode        int  `json:"rx_mode"`
	Unreach       bool `json:"unreach"`
	ConfigPending bool `json:"config_pending"`
	// DutyCycle is DUTY_CYCLE on channel 0; absent when the device has none.
	DutyCycle *bool `json:"duty_cycle,omitempty"`
	// Phase is the central's readiness phase at the cut.
	Phase string `json:"phase,omitempty"`
}

// ReportCommand is one write in a `command` report: what was written,
// through which surface, what the CCU answered and what followed.
type ReportCommand struct {
	At          time.Time `json:"at"`
	DurationMS  float64   `json:"duration_ms"`
	InterfaceID string    `json:"interface_id"`
	Address     string    `json:"address"`
	// Method is `set_value` or `put_paramset`.
	Method string `json:"method"`
	// Paramset is `values`, `master` or `link`; ParamsetKey is the key on
	// the wire (a link partner's address for `link`).
	Paramset    string `json:"paramset"`
	ParamsetKey string `json:"paramset_key"`
	// Parameters are the parameter names written, never their values.
	Parameters []string `json:"parameters"`
	// RxMode is the receive mode passed with the call; empty when none.
	RxMode string `json:"rx_mode,omitempty"`
	// Surface is the north-bound surface the write came from, `unknown`
	// when its ingress did not say.
	Surface string `json:"surface"`
	// Outcome is how the call ended: the signal record's outcome, or
	// `cancelled` / `error` for an end the record has no value for.
	Outcome      string `json:"outcome"`
	FaultCode    *int   `json:"fault_code,omitempty"`
	FaultMessage string `json:"fault_message,omitempty"`
	Error        string `json:"error,omitempty"`
	// Confirmation is `confirmed`, `contradicted` (an event carried
	// another value), `unconfirmed` (the optimistic window closed without
	// one), `pending` (no event settled it yet) or `none`.
	Confirmation  string `json:"confirmation"`
	Unreach       bool   `json:"unreach"`
	ConfigPending bool   `json:"config_pending"`
	// Code is the catalogue code of the write; empty when it raised none.
	Code string `json:"code,omitempty"`
}

// DiagnosticReportList is the body of the report list.
type DiagnosticReportList struct {
	Items []DiagnosticReportHead `json:"items"`
}

// DiagnosticReportCutRequest is the body of an on-demand cut.
type DiagnosticReportCutRequest struct {
	Central     string `json:"central"`
	InterfaceID string `json:"interface_id,omitempty"`
	// Kind is the report kind: `ccu-reachability` (the default) or
	// `command`.
	Kind string `json:"kind,omitempty"`
	// Address is the device or channel address a `command` report is cut
	// for; required for that kind.
	Address string `json:"address,omitempty"`
	// WindowSeconds is how far back a `command` report reaches; 0 means
	// the default of 600.
	WindowSeconds int `json:"window_seconds,omitempty"`
}
