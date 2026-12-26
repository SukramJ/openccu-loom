// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/datatype"

	"github.com/SukramJ/openccu-loom/internal/north/mcp"
)

// matterDiagnosticsAdapter implements [mcp.MatterDiagnostics] over the
// report source the node routes serve (fabricui.Options.NodeReports: the
// node's own reports through the pages' switch, and the startup reports of
// the starts that failed — matterStartReports), so the assistant's tools
// and GET/POST /api/v1/node/diagnostic-reports answer the same kinds with
// the same refusals, and a node an erase brings up is the one the tools
// reach.
type matterDiagnosticsAdapter struct {
	src fabricui.DiagnosticReportSource
}

// newMatterDiagnostics is the adapter over src, nil without one (the
// bridge is off): the tools then stay unregistered.
func newMatterDiagnostics(src fabricui.DiagnosticReportSource) mcp.MatterDiagnostics {
	if src == nil {
		return nil
	}
	return matterDiagnosticsAdapter{src: src}
}

func (a matterDiagnosticsAdapter) MatterReports(kind string) []mcp.MatterReportSummary {
	heads := a.src.Reports(kind)
	out := make([]mcp.MatterReportSummary, 0, len(heads))
	for i := range heads {
		out = append(out, matterReportSummary(&heads[i]))
	}
	return out
}

func (a matterDiagnosticsAdapter) MatterReport(id string, full, markdown bool) (text string, found bool, err error) {
	doc, ok := a.src.Report(id)
	if !ok {
		return "", false, nil
	}
	variant := fabricui.ReportPublic
	if full {
		variant = fabricui.ReportFull
	}
	if markdown {
		return doc.Markdown(variant), true, nil
	}
	body, jerr := doc.JSON(variant)
	if jerr != nil {
		return "", true, fmt.Errorf("render report %s: %w", id, jerr)
	}
	return string(body), true, nil
}

func (a matterDiagnosticsAdapter) DiagnoseMatter(ctx context.Context, req mcp.MatterDiagnosis) (mcp.MatterReportSummary, string, error) {
	dr := fabricui.DiagnoseRequest{
		Kind:        req.Kind,
		FabricIndex: datatype.FabricIndex(req.FabricIndex),
		Since:       req.Since,
	}
	if req.Endpoint != nil {
		ep := datatype.EndpointNumber(*req.Endpoint)
		dr.Endpoint = &ep
	}
	if req.NodeIDHex != "" {
		id, err := strconv.ParseUint(req.NodeIDHex, 16, 64)
		if err != nil {
			return mcp.MatterReportSummary{}, "", errors.New("node_id_hex must be 1 to 16 hex digits")
		}
		dr.Node = datatype.NodeID(id)
	}
	doc, err := a.src.Diagnose(ctx, dr)
	if err != nil {
		return mcp.MatterReportSummary{}, "", fmt.Errorf("matter diagnosis %s: %w", req.Kind, err)
	}
	head := doc.Summary()
	return matterReportSummary(&head), doc.Markdown(fabricui.ReportFull), nil
}

// matterReportSummary is go-fabric-ui's report head as the tools carry it.
func matterReportSummary(s *fabricui.ReportSummary) mcp.MatterReportSummary {
	out := mcp.MatterReportSummary{
		ID:             s.ID,
		Kind:           s.Kind,
		Role:           s.Role,
		Start:          s.Start,
		End:            s.End,
		Outcome:        s.Outcome,
		Code:           s.Code,
		Responsibility: s.Responsibility,
		Summary:        s.Summary,
		Trigger:        s.Trigger,
		FabricIndex:    uint8(s.FabricIndex),
	}
	if s.Endpoint != nil {
		ep := uint16(*s.Endpoint)
		out.Endpoint = &ep
	}
	return out
}
