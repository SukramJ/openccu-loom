// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/build"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
)

// TestMatterDiagnosticReportsReachThePagesAndTheHub pins the diagnostic
// reports through the composition root: the node wireMatterRuntime brings
// up cuts a startup report on demand that the node routes list, the status
// names the daemon's issue template, and that report reaches the
// WebSocket hub as node.diagnostic_report — the topic the SPA's report
// card refreshes on. The hub is read for the new report's id, which no
// frame can carry unless the bridge carried this report.
func TestMatterDiagnosticReportsReachThePagesAndTheHub(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = "127.0.0.1:0"
	cfg.North.Matter.Commissioning.Passcode = 20202021
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-reports", Host: "127.0.0.1"}}

	reg := buildTestRegistry(t, "ccu-reports")
	ctx, cancel := context.WithCancel(context.Background())
	hub := ws.NewHub()

	wiring, closers, teardown := wireMatterRuntime(
		ctx, cfg, reg, openTestLoomDB(t), nil, health.NewTracker(), nil, nil, nil,
		slog.New(slog.DiscardHandler), hub, nil, nil,
	)
	// One cleanup: see TestMatterCommissioningWindowReachesTheAdminCommissioningCluster.
	t.Cleanup(func() {
		cancel()
		for _, c := range closers {
			c()
		}
		if teardown != nil {
			teardown()
		}
	})
	if n, ok := pagesNode(wiring.nodeUI); !ok || n.Node == nil {
		t.Fatalf("matter runtime did not hand the node page family a node (%T); without it this pin asserts nothing", wiring.nodeUI.Node)
	}
	opts := wiring.nodeUI
	opts.AllowEmptyTopology = true
	mux := newNodeAPI(t, opts)

	rec := serveNodeAPIOn(t, mux, http.MethodGet, "/api/v1/node/status", "")
	var status struct {
		IssueURL string `json:"issue_url"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &status) != nil {
		t.Fatalf("GET /node/status = %d %s", rec.Code, rec.Body.String())
	}
	if status.IssueURL != matterIssueURL {
		t.Errorf("status issue_url = %q, want the daemon's template %q", status.IssueURL, matterIssueURL)
	}
	if want := "title={title}" + url.QueryEscape(" · loom "+build.Version) + "&"; !strings.Contains(status.IssueURL, want) {
		t.Errorf("status issue_url = %q, want the daemon version after the title: %q", status.IssueURL, want)
	}
	// The issue guard closes an issue composed outside the form: the
	// template opens the form and puts the report into its report field.
	for _, want := range []string{"?template=bug_report.yml&", "&report={body}"} {
		if !strings.Contains(status.IssueURL, want) {
			t.Errorf("status issue_url = %q, want the issue form's %q", status.IssueURL, want)
		}
	}
	if strings.Contains(status.IssueURL, "body={body}") {
		t.Errorf("status issue_url = %q opens a free body, which the issue guard closes", status.IssueURL)
	}

	// The id of a report cut on demand is new, so no frame can carry it
	// before the request: the hub is read for that id alone, which the
	// boot's own startup report, kept on the node's goroutine whenever its
	// start ends, cannot satisfy.
	isReport := func(topic string) bool { return topic == nodeTopicDiagnosticReport }
	frameFor := func(id string) bool {
		for _, f := range hub.Replay(0, isReport).Events {
			payload, _ := json.Marshal(f.Payload)
			var head struct{ ID string }
			if json.Unmarshal(payload, &head) == nil && head.ID == id {
				return true
			}
		}
		return false
	}
	rec = serveNodeAPIOn(t, mux, http.MethodPost, "/api/v1/node/diagnostic-reports", `{"kind":"startup"}`)
	var cut struct{ ID string }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &cut) != nil || cut.ID == "" {
		t.Fatalf("POST /node/diagnostic-reports = %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for !frameFor(cut.ID) {
		if time.Now().After(deadline) {
			t.Fatalf("no node.diagnostic_report frame for the report %s cut on demand", cut.ID)
		}
		time.Sleep(10 * time.Millisecond)
	}

	rec = serveNodeAPIOn(t, mux, http.MethodGet, "/api/v1/node/diagnostic-reports?kind=startup", "")
	var list struct {
		Reports []struct{ ID string } `json:"reports"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
		t.Fatalf("GET /node/diagnostic-reports = %d %s", rec.Code, rec.Body.String())
	}
	listed := false
	for _, r := range list.Reports {
		listed = listed || r.ID == cut.ID
	}
	if !listed {
		t.Errorf("report list = %s, want the report %s cut on demand", rec.Body.String(), cut.ID)
	}

	// The assistant's seam reads the same source: it lists the report the
	// route cut, renders it, and a cut of its own is listed by the route.
	if wiring.diagnostics == nil {
		t.Fatal("matter runtime wired no MCP diagnostics seam")
	}
	seen := false
	for _, r := range wiring.diagnostics.MatterReports("startup") {
		seen = seen || r.ID == cut.ID
	}
	if !seen {
		t.Errorf("MCP seam does not list the report %s the route cut", cut.ID)
	}
	if text, ok, err := wiring.diagnostics.MatterReport(cut.ID, false, true); err != nil || !ok || text == "" {
		t.Errorf("MCP seam renders report %s = %q ok=%v err=%v, want its public Markdown", cut.ID, text, ok, err)
	}
	if _, ok, _ := wiring.diagnostics.MatterReport("no-such-report", false, true); ok {
		t.Error("MCP seam found a report id the node does not keep")
	}
	head, markdown, err := wiring.diagnostics.DiagnoseMatter(ctx, mcp.MatterDiagnosis{Kind: "startup"})
	if err != nil || head.ID == "" || markdown == "" {
		t.Fatalf("MCP diagnosis = %+v err=%v", head, err)
	}
	rec = serveNodeAPIOn(t, mux, http.MethodGet, "/api/v1/node/diagnostic-reports/"+head.ID+"?format=json", "")
	if rec.Code != http.StatusOK {
		t.Errorf("GET the MCP-cut report %s through the route = %d %s", head.ID, rec.Code, rec.Body.String())
	}
	if _, _, err := wiring.diagnostics.DiagnoseMatter(ctx, mcp.MatterDiagnosis{Kind: "reachability"}); err == nil {
		t.Error("MCP reachability diagnosis without fabric_index succeeded; the route refuses it")
	}
}
