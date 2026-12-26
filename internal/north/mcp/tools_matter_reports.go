// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/audit"
)

// MatterDiagnostics is the narrow facade the Matter diagnostic-report
// tools read and cut through. The composition root implements it over the
// report source the node routes serve (GET/POST
// /api/v1/node/diagnostic-reports), so both surfaces answer the same
// kinds with the same refusals.
type MatterDiagnostics interface {
	// MatterReports lists the kept reports' heads, newest first; kind ""
	// is every kind.
	MatterReports(kind string) []MatterReportSummary
	// MatterReport renders the kept report id in the full variant (every
	// identifier) or the public one (every identifier replaced), as
	// Markdown or as the report's JSON; false for an id not kept.
	MatterReport(id string, full, markdown bool) (string, bool, error)
	// DiagnoseMatter cuts a report now, keeps it, and returns its head
	// and its Markdown in the full variant.
	DiagnoseMatter(ctx context.Context, req MatterDiagnosis) (MatterReportSummary, string, error)
}

// MatterReportSummary is a kept report's head: what it is about, how the
// attempt ended and what the classifier read from it.
type MatterReportSummary struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"`
	Role           string    `json:"role"`
	Start          time.Time `json:"start"`
	End            time.Time `json:"end"`
	Outcome        string    `json:"outcome"`
	Code           string    `json:"code,omitempty"`
	Responsibility string    `json:"responsibility,omitempty"`
	Summary        string    `json:"summary,omitempty"`
	Trigger        string    `json:"trigger,omitempty"`
	FabricIndex    uint8     `json:"fabric_index,omitempty"`
	Endpoint       *uint16   `json:"endpoint,omitempty"`
}

// MatterDiagnosis is an on-demand diagnosis: its kind and the members the
// kind takes.
type MatterDiagnosis struct {
	Kind        string
	FabricIndex uint8
	Endpoint    *uint16
	Since       time.Time
	NodeIDHex   string
}

type listMatterDiagnosticReportsIn struct {
	Kind string `json:"kind,omitempty" jsonschema:"optional report kind (pairing, reachability, composition, command, ota, startup); omit for every kind"`
}

type listMatterDiagnosticReportsOut struct {
	Reports []MatterReportSummary `json:"reports"`
}

type getMatterDiagnosticReportIn struct {
	ID      string `json:"id" jsonschema:"the report id as list_matter_diagnostic_reports names it"`
	Variant string `json:"variant,omitempty" jsonschema:"public (default): every identifier replaced, fit for a public issue; full: as recorded, every identifier"`
	Format  string `json:"format,omitempty" jsonschema:"markdown (default): the issue text; json: the report of schema go-fabric.diagreport/v1"`
}

type getMatterDiagnosticReportOut struct {
	Found  bool   `json:"found"`
	Report string `json:"report,omitempty"`
}

type triggerMatterDiagnosisIn struct {
	Kind        string `json:"kind" jsonschema:"reachability, composition, command, update or startup"`
	FabricIndex uint8  `json:"fabric_index,omitempty" jsonschema:"the fabric a reachability report is about (required there), and the fabric of an update's requestor"`
	Endpoint    *int   `json:"endpoint,omitempty" jsonschema:"the endpoint a command report is about (required there)"`
	Since       string `json:"since,omitempty" jsonschema:"RFC3339; a command report covers the requests since then, omit for the whole record"`
	NodeIDHex   string `json:"node_id_hex,omitempty" jsonschema:"update: a requestor of the bridge's own OTA provider, with fabric_index; omit for the bridge's own update"`
}

type triggerMatterDiagnosisOut struct {
	Report MatterReportSummary `json:"report"`
	// Markdown is the report's issue text in the full variant.
	Markdown string `json:"markdown"`
}

// registerMatterDiagnosticReportReads implements
// `list_matter_diagnostic_reports` and `get_matter_diagnostic_report`.
// Both REST twins are admin routes, so both tools re-check the role the
// mount gates the read surface at.
func registerMatterDiagnosticReportReads(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "list_matter_diagnostic_reports",
		Description: "List the diagnostic reports the Matter bridge keeps, newest first: commissioning attempts, " +
			"a fabric's reachability, composition changes, the commands an endpoint answered, software updates and starts " +
			"(a start that failed among them, also while no node runs), " +
			"each with its outcome and the classifier's code and summary. Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in listMatterDiagnosticReportsIn) (*mcpsdk.CallToolResult, listMatterDiagnosticReportsOut, error) {
		if !callerIsAdmin(ctx) {
			return nil, listMatterDiagnosticReportsOut{}, errors.New("matter diagnostic reports are admin-only")
		}
		reports := d.MatterDiagnostics.MatterReports(strings.TrimSpace(in.Kind))
		if reports == nil {
			reports = []MatterReportSummary{}
		}
		return nil, listMatterDiagnosticReportsOut{Reports: reports}, nil
	})
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "get_matter_diagnostic_report",
		Description: "Read one Matter diagnostic report: its diagnosis, who acts on it, the guided steps and the evidence. " +
			"The public variant replaces every identifier and is fit for a public issue; the full variant keeps them. " +
			"Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in getMatterDiagnosticReportIn) (*mcpsdk.CallToolResult, getMatterDiagnosticReportOut, error) {
		if !callerIsAdmin(ctx) {
			return nil, getMatterDiagnosticReportOut{}, errors.New("matter diagnostic reports are admin-only")
		}
		id := strings.TrimSpace(in.ID)
		if id == "" {
			return nil, getMatterDiagnosticReportOut{}, errors.New("id is required")
		}
		var full, markdown bool
		switch strings.TrimSpace(in.Variant) {
		case "", "public":
		case "full":
			full = true
		default:
			return nil, getMatterDiagnosticReportOut{}, errors.New("variant must be public or full")
		}
		switch strings.TrimSpace(in.Format) {
		case "", "markdown":
			markdown = true
		case "json":
		default:
			return nil, getMatterDiagnosticReportOut{}, errors.New("format must be markdown or json")
		}
		body, ok, err := d.MatterDiagnostics.MatterReport(id, full, markdown)
		if err != nil {
			return nil, getMatterDiagnosticReportOut{}, err
		}
		return nil, getMatterDiagnosticReportOut{Found: ok, Report: body}, nil
	})
}

// registerTriggerMatterDiagnosis implements `trigger_matter_diagnosis`. A
// diagnosis keeps the report it cuts, and the bridge keeps a bounded
// number per kind, so a cut can push the oldest out: it sits behind the
// write gate, and its REST twin is an admin route.
func registerTriggerMatterDiagnosis(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "trigger_matter_diagnosis",
		Description: "Cut a Matter diagnostic report now and keep it: reachability of a fabric (fabric_index), the composition, " +
			"the commands of an endpoint (endpoint, optionally since), the bridge's software update (or, with node_id_hex and " +
			"fabric_index, that requestor's update from the bridge's OTA provider), or a startup self-test. Returns the report's " +
			"head and its text in the full variant. Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in triggerMatterDiagnosisIn) (*mcpsdk.CallToolResult, triggerMatterDiagnosisOut, error) {
		if !callerIsAdmin(ctx) {
			return nil, triggerMatterDiagnosisOut{}, errors.New("matter diagnoses are admin-only")
		}
		req := MatterDiagnosis{
			Kind:        strings.TrimSpace(in.Kind),
			FabricIndex: in.FabricIndex,
			NodeIDHex:   strings.TrimSpace(in.NodeIDHex),
		}
		if req.Kind == "" {
			return nil, triggerMatterDiagnosisOut{}, errors.New("kind is required")
		}
		if in.Endpoint != nil {
			if *in.Endpoint < 0 || *in.Endpoint > 0xFFFE {
				return nil, triggerMatterDiagnosisOut{}, errors.New("endpoint must be 0..65534")
			}
			ep := uint16(*in.Endpoint)
			req.Endpoint = &ep
		}
		if since := strings.TrimSpace(in.Since); since != "" {
			t, err := time.Parse(time.RFC3339, since)
			if err != nil {
				return nil, triggerMatterDiagnosisOut{}, errors.New("since must be RFC3339")
			}
			req.Since = t
		}
		head, markdown, err := d.MatterDiagnostics.DiagnoseMatter(ctx, req)
		if err != nil {
			return nil, triggerMatterDiagnosisOut{}, err
		}
		audit.RecordFrom(ctx, d.Audit, audit.Entry{
			User: callerSubject(ctx), Action: audit.ActionDiagnosticReport, Note: audit.SourceNote(ctx, "matter kind="+req.Kind),
		})
		return nil, triggerMatterDiagnosisOut{Report: head, Markdown: markdown}, nil
	})
}
