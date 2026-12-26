// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/diagreport"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/i18n"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
)

// A node start that fails leaves no node to keep its report: go-fabric
// hands the startup report over on the error itself (diagreport.ReportOf;
// go-fabric node/diagreport_startup.go newFailed and finishStart), and the
// failed node is stopped or never existed. The daemon keeps that report
// here and serves it beside the node's own, so the store lock holder, the
// port in use or the missing multicast interface are on the Diagnostics
// page, the report routes and the assistant's tools exactly when no node
// runs. ErrStartIncomplete is not such a failure: that node runs and keeps
// its startup report itself.

// matterFailedStart is the startup report a failed node.New or Node.Start
// carries, nil when err carries none (a failure before go-fabric records a
// start, or no failure).
func matterFailedStart(err error) *diagreport.Report {
	if err == nil {
		return nil
	}
	r, ok := diagreport.ReportOf(err)
	if !ok {
		return nil
	}
	return r
}

// matterStartReports is the node's report source as the daemon serves it:
// the node's own reports (fabricui.NodeReports over the node switch) and
// the startup reports of the starts that failed, which no node keeps.
// Reads list both, newest first; a diagnosis is the node's to cut.
type matterStartReports struct {
	node   fabricui.DiagnosticReportSource
	failed *fabricui.MemoryReports
}

var _ fabricui.DiagnosticReportSource = matterStartReports{}

// newMatterStartReports is the source over the node switch nodes and the
// failed starts' keeper failed.
func newMatterStartReports(nodes *fabricui.NodeSwitch, failed *fabricui.MemoryReports) matterStartReports {
	return matterStartReports{node: fabricui.NodeReports(nodes), failed: failed}
}

func (s matterStartReports) kept() fabricui.DiagnosticReportSource {
	return fabricui.DiagnosticReportsOf(s.failed, nil)
}

// Reports lists the node's reports and the failed starts', newest first by
// start time — the order both keepers list in (go-fabric
// internal/diagrecord/keep.go Summaries, go-fabric-ui MemoryReports
// DiagnosticReports).
func (s matterStartReports) Reports(kind string) []fabricui.ReportSummary {
	out := append(s.node.Reports(kind), s.kept().Reports(kind)...)
	slices.SortStableFunc(out, func(a, b fabricui.ReportSummary) int { return b.Start.Compare(a.Start) })
	return out
}

func (s matterStartReports) Report(id string) (fabricui.ReportDocument, bool) {
	if doc, ok := s.node.Report(id); ok {
		return doc, true
	}
	return s.kept().Report(id)
}

// Diagnose is the node's: a failed start is recorded, never cut on demand.
// While no node runs the switch refuses every cut (fabricui.ErrNodePending).
func (s matterStartReports) Diagnose(ctx context.Context, req fabricui.DiagnoseRequest) (fabricui.ReportDocument, error) {
	return s.node.Diagnose(ctx, req)
}

func (s matterStartReports) OnReport(fn func(ctx context.Context, s fabricui.ReportSummary)) (unsubscribe func()) {
	un1 := s.node.OnReport(fn)
	un2 := s.kept().OnReport(fn)
	return func() { un1(); un2() }
}

// matterStartFailedPending is the node pages' pending state after a boot
// whose node did not start: the reason names the report's diagnosis, in the
// operator's language, so the status page says why, and ReportID names the
// failed start's report, which the status carries as pending_report and the
// status page links to (go-fabric-ui fabricui.NodePending).
func matterStartFailedPending(r *diagreport.Report, catalogs *i18n.Catalogs, locale string) fabricui.NodePending {
	head := r.Summary()
	why := head.Summary
	if why == "" {
		why = r.Error
	}
	reason := "The Matter bridge did not start: " + why
	if catalogs != nil {
		if w := catalogs.T(locale, "matter.start_failed.reason"); w != "" && w != "matter.start_failed.reason" {
			reason = w + ": " + why
		}
	}
	since := r.End
	if since.IsZero() {
		since = time.Now()
	}
	return fabricui.NodePending{Reason: reason, Since: since, ReportID: head.ID}
}

// matterStartFailedWiring is what the node pages and the assistant's tools
// reach after a boot whose node did not start: a pending node switch whose
// reason is the report's diagnosis, the configuration the node was to run
// with, and the failed start's report as the node's report source.
func matterStartFailedWiring(ctx context.Context, r *diagreport.Report, mc config.NorthMatter, catalogs *i18n.Catalogs, locale string, logger *slog.Logger) (fabricui.Options, mcp.MatterDiagnostics) {
	kept := fabricui.NewMemoryReports()
	kept.Keep(ctx, r)
	nodes := fabricui.NewPendingNodeSwitch(matterStartFailedPending(r, catalogs, locale))
	reports := newMatterStartReports(nodes, kept)
	return fabricui.Options{
		Node:        nodes,
		NodeReports: reports,
		NodeConfig:  matterNodeConfigView(mc),
		IssueURL:    matterIssueURL,
		Logger:      logger,
	}, newMatterDiagnostics(reports)
}
