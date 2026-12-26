// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
)

// fakeMatterDiagnostics records what the tools hand the seam.
type fakeMatterDiagnostics struct {
	mu       sync.Mutex
	kind     string
	full     bool
	markdown bool
	req      mcp.MatterDiagnosis
}

func (f *fakeMatterDiagnostics) MatterReports(kind string) []mcp.MatterReportSummary {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kind = kind
	return []mcp.MatterReportSummary{{ID: "r1", Kind: "startup", Outcome: "succeeded"}}
}

func (f *fakeMatterDiagnostics) MatterReport(id string, full, markdown bool) (text string, found bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.full, f.markdown = full, markdown
	if id != "r1" {
		return "", false, nil
	}
	return "# report r1", true, nil
}

func (f *fakeMatterDiagnostics) DiagnoseMatter(_ context.Context, req mcp.MatterDiagnosis) (mcp.MatterReportSummary, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.req = req
	return mcp.MatterReportSummary{ID: "r2", Kind: req.Kind}, "# report r2", nil
}

var matterAdmin = auth.Identity{Subject: "admin", Role: auth.RoleAdmin, Scheme: auth.SchemeBasic}

// TestMatterDiagnosticReportToolsAreAdminOnly: the REST twins are admin
// routes, and the mount gates the tool set at viewer (operator with
// writes), so each tool re-checks. An operator is refused by all three;
// the admin call that follows on the same seam is the control.
func TestMatterDiagnosticReportToolsAreAdminOnly(t *testing.T) {
	t.Parallel()
	fake := &fakeMatterDiagnostics{}
	deps := mcp.Deps{MatterDiagnostics: fake, AllowWrites: true}
	op := serveMCPAs(t, auth.Identity{Subject: "op", Role: auth.RoleOperator, Scheme: auth.SchemeBasic}, deps)
	for name, args := range map[string]map[string]any{
		"list_matter_diagnostic_reports": {},
		"get_matter_diagnostic_report":   {"id": "r1"},
		"trigger_matter_diagnosis":       {"kind": "startup"},
	} {
		if res := callTool(t, op, name, args); !res.IsError {
			t.Errorf("%s answered an operator", name)
		}
	}
	admin := serveMCPAs(t, matterAdmin, deps)
	var out struct {
		Reports []mcp.MatterReportSummary `json:"reports"`
	}
	res := callTool(t, admin, "list_matter_diagnostic_reports", map[string]any{"kind": "startup"})
	if res.IsError {
		t.Fatalf("admin list refused: %+v", res.Content)
	}
	unmarshalStructured(t, res, &out)
	if len(out.Reports) != 1 || out.Reports[0].ID != "r1" || fake.kind != "startup" {
		t.Errorf("list = %+v with kind %q, want r1 for kind startup", out.Reports, fake.kind)
	}
}

// TestMatterDiagnosticReportToolsPassTheirArguments pins the argument
// mapping: the report's variant and format, and a diagnosis' members.
func TestMatterDiagnosticReportToolsPassTheirArguments(t *testing.T) {
	t.Parallel()
	fake := &fakeMatterDiagnostics{}
	cs := serveMCPAs(t, matterAdmin, mcp.Deps{MatterDiagnostics: fake, AllowWrites: true})

	var got struct {
		Found  bool   `json:"found"`
		Report string `json:"report"`
	}
	unmarshalStructured(t, callTool(t, cs, "get_matter_diagnostic_report", map[string]any{"id": "r1"}), &got)
	if !got.Found || got.Report != "# report r1" || fake.full || !fake.markdown {
		t.Errorf("default get = %+v full=%v markdown=%v, want the public Markdown", got, fake.full, fake.markdown)
	}
	callTool(t, cs, "get_matter_diagnostic_report", map[string]any{"id": "r1", "variant": "full", "format": "json"})
	if !fake.full || fake.markdown {
		t.Errorf("full json get reached the seam as full=%v markdown=%v", fake.full, fake.markdown)
	}
	if res := callTool(t, cs, "get_matter_diagnostic_report", map[string]any{"id": "r1", "variant": "secret"}); !res.IsError {
		t.Error("an unknown variant was accepted")
	}
	unmarshalStructured(t, callTool(t, cs, "get_matter_diagnostic_report", map[string]any{"id": "gone"}), &got)
	if got.Found {
		t.Error("a report id the seam does not keep was reported found")
	}

	since := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	res := callTool(t, cs, "trigger_matter_diagnosis", map[string]any{
		"kind": "command", "endpoint": 7, "since": since.Format(time.RFC3339), "fabric_index": 2, "node_id_hex": "00AB",
	})
	if res.IsError {
		t.Fatalf("diagnosis refused: %+v", res.Content)
	}
	r := fake.req
	if r.Kind != "command" || r.Endpoint == nil || *r.Endpoint != 7 || !r.Since.Equal(since) || r.FabricIndex != 2 || r.NodeIDHex != "00AB" {
		t.Errorf("diagnosis reached the seam as %+v", r)
	}
	if res := callTool(t, cs, "trigger_matter_diagnosis", map[string]any{"kind": "command", "endpoint": 70000}); !res.IsError {
		t.Error("an endpoint beyond 65534 was accepted")
	}
}

// TestTriggerMatterDiagnosisNeedsWrites: a diagnosis keeps a report and
// can push the oldest out, so without AllowWrites the tool is absent
// while the reads stay.
func TestTriggerMatterDiagnosisNeedsWrites(t *testing.T) {
	t.Parallel()
	cs := serveMCPAs(t, matterAdmin, mcp.Deps{MatterDiagnostics: &fakeMatterDiagnostics{}})
	var names []string
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		names = append(names, tool.Name)
	}
	has := func(n string) bool {
		for _, x := range names {
			if x == n {
				return true
			}
		}
		return false
	}
	if has("trigger_matter_diagnosis") || !has("list_matter_diagnostic_reports") || !has("get_matter_diagnostic_report") {
		t.Errorf("read-only catalogue = %v, want the two reads and no trigger_matter_diagnosis", names)
	}
}
