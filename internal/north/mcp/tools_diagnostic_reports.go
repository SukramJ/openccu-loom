// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// DiagnosticReports is the CCU diagnostic report service (ADR 0098) as the
// MCP tools read it; the same service backs /api/v1/diagnostic-reports.
type DiagnosticReports interface {
	List(ctx context.Context, central, kind, code string) ([]hmapi.DiagnosticReportHead, error)
	Get(ctx context.Context, id, variant string) (hmapi.DiagnosticReport, bool, error)
	CutNow(ctx context.Context, req *hmapi.DiagnosticReportCutRequest) (hmapi.DiagnosticReport, error)
}

type listDiagnosticReportsIn struct {
	CentralName string `json:"central_name,omitempty" jsonschema:"only the reports of this CCU"`
	Code        string `json:"code,omitempty" jsonschema:"only the reports whose diagnosis has this catalogue code"`
}

type listDiagnosticReportsOut struct {
	Reports []hmapi.DiagnosticReportHead `json:"reports"`
}

type getDiagnosticReportIn struct {
	ID      string `json:"id" jsonschema:"the report id as list_diagnostic_reports or a diagnosis's report_id names it"`
	Variant string `json:"variant,omitempty" jsonschema:"public (default): identifiers replaced; full: every identifier"`
	Format  string `json:"format,omitempty" jsonschema:"markdown (default): the issue text; json: the report document"`
}

type getDiagnosticReportOut struct {
	Found  bool   `json:"found"`
	Report string `json:"report,omitempty"`
}

type explainDiagnosticReportIn struct {
	ID string `json:"id" jsonschema:"the report id"`
}

type explainDiagnosticReportOut struct {
	Found     bool                   `json:"found"`
	Diagnosis *hmapi.ReportDiagnosis `json:"diagnosis,omitempty"`
	Findings  []hmapi.ReportFinding  `json:"findings,omitempty"`
}

type cutDiagnosticReportIn struct {
	CentralName   string `json:"central_name" jsonschema:"the CCU to cut a report of"`
	InterfaceID   string `json:"interface_id,omitempty" jsonschema:"kind ccu-reachability: cut the record of this interface only (<central>-<interface>)"`
	Kind          string `json:"kind,omitempty" jsonschema:"ccu-reachability (default) or command"`
	Address       string `json:"address,omitempty" jsonschema:"kind command: the device or channel address whose writes the report covers"`
	WindowSeconds int    `json:"window_seconds,omitempty" jsonschema:"kind command: how far back the report reaches; default 600"`
}

type cutDiagnosticReportOut struct {
	ID       string `json:"id"`
	Markdown string `json:"markdown"`
}

// registerDiagnosticReportReads implements `list_diagnostic_reports`,
// `get_diagnostic_report` and `explain_diagnostic_report`. The REST twins
// are admin routes, so the tools re-check the role.
func registerDiagnosticReportReads(s *mcpsdk.Server, d Deps) {
	errAdmin := errors.New("CCU diagnostic reports are admin-only")
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "list_diagnostic_reports",
		Description: "List the CCU diagnostic reports the daemon keeps, newest first: each proves a diagnosis of a CCU's reachability " +
			"(cut when it opened, cut again compact when it cleared, or on demand), with its trigger, outcome, code and whether it is " +
			"pinned behind an open diagnosis. Matter reports are list_matter_diagnostic_reports. Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in listDiagnosticReportsIn) (*mcpsdk.CallToolResult, listDiagnosticReportsOut, error) {
		if !callerIsAdmin(ctx) {
			return nil, listDiagnosticReportsOut{}, errAdmin
		}
		heads, err := d.DiagnosticReports.List(ctx, strings.TrimSpace(in.CentralName), "", strings.TrimSpace(in.Code))
		if err != nil {
			return nil, listDiagnosticReportsOut{}, err
		}
		return nil, listDiagnosticReportsOut{Reports: heads}, nil
	})
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "get_diagnostic_report",
		Description: "Read one CCU diagnostic report: the diagnosis with its guided steps and evidence first, then the probes, the " +
			"backend and callback topology, the timeline, the RPC calls (never their parameters) and the debug log of the window. " +
			"The public variant replaces every identifier and is fit for a public issue. Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in getDiagnosticReportIn) (*mcpsdk.CallToolResult, getDiagnosticReportOut, error) {
		if !callerIsAdmin(ctx) {
			return nil, getDiagnosticReportOut{}, errAdmin
		}
		variant := strings.TrimSpace(in.Variant)
		if variant == "" {
			variant = hmapi.ReportVariantPublic
		}
		if variant != hmapi.ReportVariantPublic && variant != hmapi.ReportVariantFull {
			return nil, getDiagnosticReportOut{}, errors.New("variant must be public or full")
		}
		format := strings.TrimSpace(in.Format)
		if format != "" && format != "markdown" && format != "json" {
			return nil, getDiagnosticReportOut{}, errors.New("format must be markdown or json")
		}
		r, ok, err := d.DiagnosticReports.Get(ctx, strings.TrimSpace(in.ID), variant)
		if err != nil || !ok {
			return nil, getDiagnosticReportOut{Found: ok}, err
		}
		if format == "json" {
			b, err := json.Marshal(r)
			if err != nil {
				return nil, getDiagnosticReportOut{}, fmt.Errorf("encode report: %w", err)
			}
			return nil, getDiagnosticReportOut{Found: true, Report: string(b)}, nil
		}
		return nil, getDiagnosticReportOut{Found: true, Report: diagnosis.Markdown(&r)}, nil
	})
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "explain_diagnostic_report",
		Description: "Explain a CCU diagnostic report: its diagnosis (code, who has to act, whether the verdict is inferred, the " +
			"catalogue's summary and guided steps, the evidence) and the probe findings, where probe-not-run means the probe could " +
			"not decide and is never a pass. Full variant. Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in explainDiagnosticReportIn) (*mcpsdk.CallToolResult, explainDiagnosticReportOut, error) {
		if !callerIsAdmin(ctx) {
			return nil, explainDiagnosticReportOut{}, errAdmin
		}
		r, ok, err := d.DiagnosticReports.Get(ctx, strings.TrimSpace(in.ID), hmapi.ReportVariantFull)
		if err != nil || !ok {
			return nil, explainDiagnosticReportOut{Found: ok}, err
		}
		return nil, explainDiagnosticReportOut{Found: true, Diagnosis: wireDiagnosis(r.Diagnosis), Findings: r.Findings}, nil
	})
}

// registerCutDiagnosticReport implements `cut_diagnostic_report`. A cut
// is kept and retention may push the oldest unpinned report out, so it
// sits behind the write gate; its REST twin is an admin route.
func registerCutDiagnosticReport(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "cut_diagnostic_report",
		Description: "Cut a CCU diagnostic report now and keep it. Kind ccu-reachability (the default) reports the CCU's connection " +
			"from its rolling record (of one interface when interface_id is set). Kind command reports every write to the device or " +
			"channel at address within the window: the surface it came from, the CCU's answer, whether an event confirmed it, the " +
			"device's UNREACH / CONFIG_PENDING flags and the catalogue code of the newest failing write. Returns its id and its text " +
			"in the full variant. Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in cutDiagnosticReportIn) (*mcpsdk.CallToolResult, cutDiagnosticReportOut, error) {
		if !callerIsAdmin(ctx) {
			return nil, cutDiagnosticReportOut{}, errors.New("CCU diagnostic reports are admin-only")
		}
		central := strings.TrimSpace(in.CentralName)
		if central == "" {
			return nil, cutDiagnosticReportOut{}, errors.New("central_name is required")
		}
		r, err := d.DiagnosticReports.CutNow(ctx, &hmapi.DiagnosticReportCutRequest{
			Central:       central,
			InterfaceID:   strings.TrimSpace(in.InterfaceID),
			Kind:          strings.TrimSpace(in.Kind),
			Address:       strings.TrimSpace(in.Address),
			WindowSeconds: in.WindowSeconds,
		})
		if err != nil {
			return nil, cutDiagnosticReportOut{}, err
		}
		return nil, cutDiagnosticReportOut{ID: r.ID, Markdown: diagnosis.Markdown(&r)}, nil
	})
}

// wireDiagnosis fills the lists and the map a report built by hand may
// leave nil: the tool's output schema declares them, never null.
func wireDiagnosis(d *hmapi.ReportDiagnosis) *hmapi.ReportDiagnosis {
	if d == nil {
		return nil
	}
	out := *d
	if out.Parent == nil {
		out.Parent = []string{}
	}
	if out.Shared == nil {
		out.Shared = []string{}
	}
	if out.Steps == nil {
		out.Steps = []hmapi.ReportGuideStep{}
	}
	if out.Evidence == nil {
		out.Evidence = []string{}
	}
	if out.Placeholders == nil {
		out.Placeholders = map[string]string{}
	}
	return &out
}
