// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

type fakeReports struct {
	variant, central, iface, kind, address string
}

func (f *fakeReports) List(context.Context, string, string, string) ([]hmapi.DiagnosticReportHead, error) {
	return []hmapi.DiagnosticReportHead{{ID: "ccu-1", Code: "ccu-booting"}}, nil
}

func (f *fakeReports) Get(_ context.Context, id, variant string) (hmapi.DiagnosticReport, bool, error) {
	f.variant = variant
	if id != "ccu-1" {
		return hmapi.DiagnosticReport{}, false, nil
	}
	return hmapi.DiagnosticReport{
		ID: "ccu-1", Kind: "ccu-reachability", Variant: variant,
		Diagnosis: &hmapi.ReportDiagnosis{Code: "ccu-booting", Summary: "The CCU is still starting up."},
		Findings:  []hmapi.ReportFinding{{Probe: "rega-ready", Result: hmapi.FindingResultFail}},
	}, true, nil
}

func (f *fakeReports) CutNow(_ context.Context, req *hmapi.DiagnosticReportCutRequest) (hmapi.DiagnosticReport, error) {
	f.central, f.iface, f.kind, f.address = req.Central, req.InterfaceID, req.Kind, req.Address
	return hmapi.DiagnosticReport{ID: "ccu-2", Kind: "ccu-reachability"}, nil
}

// The CCU report tools answer an admin only, read the public variant by
// default and explain from the full one; the cut sits behind the write
// gate.
func TestDiagnosticReportToolsAreAdminOnlyAndGated(t *testing.T) {
	t.Parallel()
	fake := &fakeReports{}
	deps := mcp.Deps{DiagnosticReports: fake, AllowWrites: true}
	op := serveMCPAs(t, auth.Identity{Subject: "op", Role: auth.RoleOperator, Scheme: auth.SchemeBasic}, deps)
	for name, args := range map[string]map[string]any{
		"list_diagnostic_reports":   {},
		"get_diagnostic_report":     {"id": "ccu-1"},
		"explain_diagnostic_report": {"id": "ccu-1"},
		"cut_diagnostic_report":     {"central_name": "a"},
	} {
		if res := callTool(t, op, name, args); !res.IsError {
			t.Errorf("%s answered an operator", name)
		}
	}

	admin := serveMCPAs(t, matterAdmin, deps)
	var got struct {
		Found  bool   `json:"found"`
		Report string `json:"report"`
	}
	unmarshalStructured(t, callTool(t, admin, "get_diagnostic_report", map[string]any{"id": "ccu-1"}), &got)
	if !got.Found || fake.variant != hmapi.ReportVariantPublic || !strings.Contains(got.Report, "ccu-booting") {
		t.Errorf("default get = %+v via variant %q, want the public Markdown", got, fake.variant)
	}
	var ex struct {
		Diagnosis *hmapi.ReportDiagnosis `json:"diagnosis"`
		Findings  []hmapi.ReportFinding  `json:"findings"`
	}
	unmarshalStructured(t, callTool(t, admin, "explain_diagnostic_report", map[string]any{"id": "ccu-1"}), &ex)
	if fake.variant != hmapi.ReportVariantFull || ex.Diagnosis == nil || ex.Diagnosis.Code != "ccu-booting" || len(ex.Findings) != 1 {
		t.Errorf("explain = %+v via variant %q", ex, fake.variant)
	}
	if res := callTool(t, admin, "cut_diagnostic_report", map[string]any{"central_name": "a", "interface_id": "a-HmIP-RF"}); res.IsError {
		t.Fatalf("cut refused: %+v", res.Content)
	}
	if fake.central != "a" || fake.iface != "a-HmIP-RF" {
		t.Errorf("cut reached the service as %q %q", fake.central, fake.iface)
	}
	if res := callTool(t, admin, "cut_diagnostic_report", map[string]any{
		"central_name": "a", "kind": "command", "address": "KEQ0000001:1",
	}); res.IsError {
		t.Fatalf("command cut refused: %+v", res.Content)
	}
	if fake.kind != "command" || fake.address != "KEQ0000001:1" {
		t.Errorf("command cut reached the service as kind %q address %q", fake.kind, fake.address)
	}

	ro := serveMCPAs(t, matterAdmin, mcp.Deps{DiagnosticReports: fake})
	var names []string
	for tool, err := range ro.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	if slices.Contains(names, "cut_diagnostic_report") || !slices.Contains(names, "list_diagnostic_reports") {
		t.Errorf("read-only catalogue = %v", names)
	}
}
