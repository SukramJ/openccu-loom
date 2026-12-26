// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
)

// stubMatterDiagnostics answers the diagnostic-report tools with one
// report, so the pin can tell the seam it handed the mount from none.
type stubMatterDiagnostics struct{}

func (stubMatterDiagnostics) MatterReports(string) []mcp.MatterReportSummary {
	return []mcp.MatterReportSummary{{ID: "mounted"}}
}

func (stubMatterDiagnostics) MatterReport(string, bool, bool) (text string, found bool, err error) {
	return "", false, nil
}

func (stubMatterDiagnostics) DiagnoseMatter(context.Context, mcp.MatterDiagnosis) (mcp.MatterReportSummary, string, error) {
	return mcp.MatterReportSummary{}, "", nil
}

// bearerTransport adds a bearer token to every request of the MCP client.
type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// TestMountMCPCarriesTheMatterDiagnosticsSeam pins the handover of the
// Matter runtime's diagnostics seam to the MCP tool set through mountMCP:
// an admin connected over the real mount sees the three report tools and
// reads the report the seam it was handed answers.
func TestMountMCPCarriesTheMatterDiagnosticsSeam(t *testing.T) {
	t.Parallel()
	tokens := auth.NewMemoryTokenStore(map[string]auth.Identity{
		"admin": {Subject: "test-admin", Role: auth.RoleAdmin},
	})
	authMw := auth.NewMiddleware(nil, tokens)
	d := restMountDeps{
		reg:         central.NewRegistry(),
		authMw:      authMw,
		restResolve: authMw.Resolve,
		matter:      matterWiring{diagnostics: stubMatterDiagnostics{}},
	}
	cfg := config.Default()
	cfg.North.MCP.Enabled = true
	cfg.North.MCP.AllowWrites = true
	srv := httptest.NewServer(mountMCP(cfg, d, http.NotFoundHandler(), nil, slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)

	c := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "pin", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcpsdk.StreamableClientTransport{
		Endpoint:   srv.URL + cfg.North.MCP.MountPath(),
		HTTPClient: &http.Client{Transport: bearerTransport{token: "admin"}},
	}, nil)
	if err != nil {
		t.Fatalf("connect to the mounted MCP surface: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	var names []string
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		names = append(names, tool.Name)
	}
	for _, want := range []string{"list_matter_diagnostic_reports", "get_matter_diagnostic_report", "trigger_matter_diagnosis"} {
		if !slices.Contains(names, want) {
			t.Errorf("the mounted catalogue lacks %s: the mount did not hand the seam on", want)
		}
	}
	res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "list_matter_diagnostic_reports", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_matter_diagnostic_reports over the mount: err=%v result=%+v", err, res)
	}
	out, _ := res.StructuredContent.(map[string]any)
	reports, _ := out["reports"].([]any)
	if len(reports) != 1 {
		t.Fatalf("reports over the mount = %v, want the seam's one report", out)
	}
	if first, _ := reports[0].(map[string]any); first["id"] != "mounted" {
		t.Errorf("report over the mount = %v, want the seam's id \"mounted\"", first)
	}
}
