// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/datatype"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/store/matterendpoint"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// TestMatterCommandReportCarriesTheCCUSection pins the CCU section of a
// Matter command report through the composition root: the node
// wireMatterRuntime brings up, given the daemon's report service, cuts a
// command report for a bridged device whose section names that device,
// the write the central's recorder saw, and refers to a report of the
// daemon's own that the service keeps and serves. Without the section
// source on the node the report carries no section; without the
// synchronous keep the reference names a report the service does not
// hold.
func TestMatterCommandReportCarriesTheCCUSection(t *testing.T) {
	t.Parallel()

	const (
		centralName = "ccu-section"
		deviceAddr  = "0001SEC0000001"
	)
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = "127.0.0.1:0"
	cfg.North.Matter.Commissioning.Passcode = 20202021
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: centralName, Host: "127.0.0.1"}}

	reg := buildTestRegistry(t, centralName)
	unit, ok := reg.Get(centralName)
	if !ok || unit.Diagnoses == nil {
		t.Fatal("the test registry holds no central with a diagnosis recorder; without one this pin asserts nothing")
	}
	unit.ModelRegistry.Put(switchDeviceWithUnnamedChannel(deviceAddr, "Bücherregal", 3))

	ctx, cancel := context.WithCancel(context.Background())
	db := openTestLoomDB(t)
	logger := slog.New(slog.DiscardHandler)
	ledger := audit.NewBuffer(4)
	ccuReports := wireDiagnosticReports(ctx, db, &reportEnv{cfg: cfg, reg: reg}, ledger, logger)
	if ccuReports == nil {
		t.Fatal("the daemon's report service did not start")
	}
	wiring, closers, teardown := wireMatterRuntime(
		ctx, cfg, reg, db, nil, health.NewTracker(), nil, nil, nil,
		logger, nil, nil, ccuReports,
	)
	t.Cleanup(func() {
		cancel()
		for _, c := range closers {
			c()
		}
		if teardown != nil {
			teardown()
		}
		ccuReports.Close()
	})
	n, ok := pagesNode(wiring.nodeUI)
	if !ok || n.Node == nil || wiring.exposureStore == nil {
		t.Fatal("the matter runtime handed out no node or no endpoint store; without them this pin asserts nothing")
	}

	ep := exposeBridgedDevice(ctx, t, &wiring, centralName, deviceAddr)

	// The write the central's interface-client hook hands the recorder.
	unit.Diagnoses.ObserveWrite(diagnosis.Write{
		InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Method: "setValue",
		Params:  []any{deviceAddr + ":3", "STATE", true},
		Started: time.Now().Add(-time.Second), Duration: 2 * time.Millisecond,
		Err: hmerr.ErrReplyLost, Surface: hmenum.SurfaceMatter,
	})

	report, err := n.DiagnoseCommand(ctx, ep, time.Time{})
	if err != nil {
		t.Fatalf("DiagnoseCommand(endpoint %d): %v", ep, err)
	}
	var attrs map[string]string
	var refID, refPath string
	for _, sec := range report.Sections {
		if sec.Source != matterSectionSource {
			continue
		}
		attrs = map[string]string{}
		for _, a := range sec.Attrs {
			attrs[a.Key] = a.Value
		}
		if sec.Ref != nil {
			refID, refPath = sec.Ref.ID, sec.Ref.Path
		}
	}
	if attrs == nil {
		t.Fatalf("the command report for endpoint %d carries no %s section: %+v", ep, matterSectionSource, report.Sections)
	}
	for key, want := range map[string]string{
		"central": centralName, "device": deviceAddr, "model": "HmIP-PS",
		"writes": "1", "outcome": string(diagnosis.OutcomeReplyLost),
	} {
		if attrs[key] != want {
			t.Errorf("section attr %s = %q, want %q (attrs %v)", key, attrs[key], want, attrs)
		}
	}
	if refID == "" || refPath != "api/v1/diagnostic-reports/"+refID {
		t.Fatalf("section ref = %q at %q, want the daemon's report and its REST path", refID, refPath)
	}
	kept, found, err := ccuReports.Get(ctx, refID, hmapi.ReportVariantFull)
	if err != nil || !found {
		t.Fatalf("the report service does not hold the referenced report %s (found %v, err %v)", refID, found, err)
	}
	if kept.Kind != diagnosis.KindCommand || kept.Trigger != hmapi.ReportTriggerMatter || len(kept.Commands) != 1 {
		t.Errorf("kept report = kind %s trigger %s with %d writes, want command / matter / 1", kept.Kind, kept.Trigger, len(kept.Commands))
	}

	// The command section above was cut by the bridge, not by a person: it
	// leaves no entry, and a report somebody asks for leaves one.
	if rows := ledger.List(4); len(rows) != 0 {
		t.Errorf("a report nobody asked for was recorded: %+v", rows)
	}
	if _, err := ccuReports.CutNow(ctx, &hmapi.DiagnosticReportCutRequest{Central: centralName}); err != nil {
		t.Fatalf("CutNow: %v", err)
	}
	if rows := ledger.List(4); len(rows) != 1 || rows[0].Action != audit.ActionDiagnosticReport || rows[0].Central != centralName {
		t.Errorf("entries = %+v, want one diagnostic_report of %s", rows, centralName)
	}
}

// exposeBridgedDevice exposes the first source the node pages list, the
// way an operator does, and waits for the bridged endpoint of deviceAddr.
func exposeBridgedDevice(ctx context.Context, t *testing.T, wiring *matterWiring, centralName, deviceAddr string) datatype.EndpointNumber {
	t.Helper()
	api := newNodeAPI(t, wiring.nodeUI)
	rec := serveNodeAPIOn(t, api, http.MethodGet, "/api/v1/node/exposure", "")
	var list struct {
		Items []struct {
			Key string `json:"key"`
		} `json:"items"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Items) == 0 {
		t.Fatalf("GET /node/exposure = %d %s", rec.Code, rec.Body.String())
	}
	body := fmt.Sprintf(`{"items":[{"key":%q,"enabled":true}]}`, list.Items[0].Key)
	if rec := serveNodeAPIOn(t, api, http.MethodPut, "/api/v1/node/exposure", body); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("PUT /node/exposure = %d %s", rec.Code, rec.Body.String())
	}
	var ep datatype.EndpointNumber
	deadline := time.Now().Add(5 * time.Second)
	for ep == 0 {
		recs, err := wiring.exposureStore.ListEndpoints(ctx, centralName)
		if err != nil {
			t.Fatalf("ListEndpoints: %v", err)
		}
		for i := range recs {
			if k, ok := recs[i].Key.(matterendpoint.SourceKey); ok && k.DeviceAddress == deviceAddr {
				ep = recs[i].EndpointID
			}
		}
		if ep == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the exposed device got no bridged endpoint")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return ep
}
