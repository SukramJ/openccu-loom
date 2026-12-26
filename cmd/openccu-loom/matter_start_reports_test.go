// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"

	gendiagdef "thingfabric.dev/go-fabric/cluster/spec/generaldiagnostics"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/node"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
)

// failedBootRuntime wires the Matter runtime through wireMatterRuntime on a
// listen address another socket already holds, so the node's Start fails
// on its network step as a second instance on one host does.
func failedBootRuntime(t *testing.T) matterWiring {
	t.Helper()
	held, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("hold a UDP port: %v", err)
	}
	t.Cleanup(func() { _ = held.Close() })

	const central = "ccu-start-failed"
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.PreferIPv4 = true
	cfg.North.Matter.Listen = held.LocalAddr().String()
	cfg.North.Matter.Commissioning.Passcode = 20202021
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: central, Host: "127.0.0.1"}}

	ctx, cancel := context.WithCancel(context.Background())
	mw, closers, teardown := wireMatterRuntime(
		ctx, cfg, buildTestRegistry(t, central), openTestLoomDB(t), nil, health.NewTracker(), nil, nil, nil,
		slog.New(slog.DiscardHandler), ws.NewHub(), nil, nil,
	)
	t.Cleanup(func() {
		cancel()
		for _, c := range closers {
			c()
		}
		if teardown != nil {
			teardown()
		}
	})
	return mw
}

// TestMatterBootStartFailureKeepsTheStartupReport pins the composition
// root's hand-over of a failed start's report: go-fabric returns the
// startup report on the error of a Start that failed (diagreport.ReportOf),
// and no node is left to keep it. Without the hand-over the bridge looks
// disabled — status enabled false, no report tools — and the operator
// learns only from one log line that another process holds the port.
func TestMatterBootStartFailureKeepsTheStartupReport(t *testing.T) {
	mw := failedBootRuntime(t)

	if mw.diagnostics == nil {
		t.Fatal("a boot whose node did not start wires no report tools: the startup report go-fabric handed over was dropped")
	}
	heads := mw.diagnostics.MatterReports(string(diagreport.KindStartup))
	if len(heads) != 1 {
		t.Fatalf("the report tools list %d startup reports after a failed start, want 1: %+v", len(heads), heads)
	}
	head := heads[0]
	if head.Outcome != string(diagreport.OutcomeFailed) || head.Code != string(diagreport.CodePortInUse) {
		t.Errorf("startup report = outcome %q code %q, want failed / %s", head.Outcome, head.Code, diagreport.CodePortInUse)
	}
	public, found, err := mw.diagnostics.MatterReport(head.ID, false, true)
	if err != nil || !found || !strings.Contains(public, string(diagreport.CodePortInUse)) {
		t.Errorf("the public report %s: found %v err %v, does not name %s:\n%s", head.ID, found, err, diagreport.CodePortInUse, public)
	}

	// The node pages serve the node as pending, with the diagnosis as the
	// reason, rather than as a bridge nobody enabled.
	api := newNodeAPI(t, mw.nodeUI)
	rec := serveNodeAPIOn(t, api, http.MethodGet, "/api/v1/node/status", "")
	var status struct {
		Enabled       bool   `json:"enabled"`
		State         string `json:"state"`
		PendingReason string `json:"pending_reason"`
		PendingReport string `json:"pending_report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("GET /node/status = %d %s: %v", rec.Code, rec.Body.String(), err)
	}
	if !status.Enabled || status.State != "pending" || !strings.Contains(status.PendingReason, head.Summary) {
		t.Errorf("GET /node/status = enabled %v state %q reason %q, want pending with the diagnosis %q", status.Enabled, status.State, status.PendingReason, head.Summary)
	}
	if status.PendingReport != head.ID {
		t.Errorf("GET /node/status pending_report = %q, want the failed start's report %s, so the status page links to it", status.PendingReport, head.ID)
	}

	// The report routes serve a pending node's host source (go-fabric-ui
	// v0.27.0, thingfabric/go-fabric-ui#139): the failed start is listed.
	rec = serveNodeAPIOn(t, api, http.MethodGet, "/api/v1/node/diagnostic-reports?kind=startup", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), head.ID) {
		t.Errorf("GET /node/diagnostic-reports on a pending node = %d %s, want the failed start %s listed", rec.Code, rec.Body.String(), head.ID)
	}
}

// failedStartReport is a real startup report of a failed start, from a
// boot on a held port, as the pages' keeper holds it.
func failedStartReport(t *testing.T) *diagreport.Report {
	t.Helper()
	src, ok := failedBootRuntime(t).nodeUI.NodeReports.(matterStartReports)
	if !ok {
		t.Fatal("the failed boot's pages read no matterStartReports")
	}
	heads := src.failed.DiagnosticReports(diagreport.KindStartup)
	if len(heads) != 1 {
		t.Fatalf("the failed boot kept %d startup reports, want 1", len(heads))
	}
	r, _ := src.failed.DiagnosticReport(heads[0].ID)
	return r
}

// TestMatterEraseKeepsTheReportOfANodeThatDidNotStart drives an erase into
// a new node whose build fails with a startup report on the error, in the
// shape go-fabric's New returns it (node/diagreport_startup.go newFailed).
// The runtime keeps the stopped node and the failed start's report.
func TestMatterEraseKeepsTheReportOfANodeThatDidNotStart(t *testing.T) {
	report := failedStartReport(t)

	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = "127.0.0.1:0"
	cfg.North.Matter.Commissioning.Passcode = 20202021
	cfg.DataDir = t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	bundle, failed := startMatterBridge(ctx, cfg, buildTestRegistry(t, "ccu-erase-fails"), openTestLoomDB(t), nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		cancel()
		t.Fatalf("the bridge did not start (report %v)", failed)
	}
	t.Cleanup(func() { cancel(); bundle.stop() })

	bundle.rt.newNode = func(context.Context, gendiagdef.BootReasonEnum) (*node.Node, error) {
		return nil, &diagreport.Error{ReportID: report.ID, Err: errors.New("listen udp4: address already in use"), Report: report}
	}
	if err := bundle.rt.Erase(ctx); err == nil {
		t.Fatal("an erase whose new node failed to build reported success")
	}
	src := newMatterStartReports(bundle.rt.nodes, bundle.rt.failedStarts)
	if _, ok := src.Report(report.ID); !ok {
		t.Errorf("after an erase whose node did not start, the node's report source does not hold the failed start %s", report.ID)
	}
}

// TestMatterNodeRoutesServeTheRuntimesFailedStarts pins the running
// bridge's half through wireMatterRuntime: the report routes read the
// keeper the runtime keeps failed starts in, beside the node's own reports.
func TestMatterNodeRoutesServeTheRuntimesFailedStarts(t *testing.T) {
	report := failedStartReport(t)
	mw, api, _, _ := eraseRuntime(t, "ccu-routes-failed")
	src, ok := mw.nodeUI.NodeReports.(matterStartReports)
	if !ok {
		t.Fatalf("wireMatterRuntime hands the node routes %T, not the source over the node and its failed starts", mw.nodeUI.NodeReports)
	}
	src.failed.Keep(t.Context(), report)

	rec := serveNodeAPIOn(t, api, http.MethodGet, "/api/v1/node/diagnostic-reports?kind=startup", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), report.ID) {
		t.Errorf("GET /node/diagnostic-reports = %d %s, want the failed start %s listed", rec.Code, rec.Body.String(), report.ID)
	}
	if heads := mw.diagnostics.MatterReports(string(diagreport.KindStartup)); !slices.ContainsFunc(heads, func(h mcp.MatterReportSummary) bool { return h.ID == report.ID }) {
		t.Errorf("the report tools do not list the failed start %s the routes list", report.ID)
	}
}
