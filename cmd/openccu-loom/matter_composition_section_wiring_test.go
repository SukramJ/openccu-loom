// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/diagreport"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestMatterCompositionReportCarriesTheCCUSection pins the CCU section of
// a Matter composition report through the composition root: a bridged
// device the CCU reports unreachable flips its endpoint's Reachable on the
// node wireMatterRuntime brings up, and the composition report the node
// then cuts carries a section that names the device and the change with
// what moved it, read from the central's recorder. Without the section
// source on the node the report carries no section; without the device
// history on the central's bus the section lists no availability change.
func TestMatterCompositionReportCarriesTheCCUSection(t *testing.T) {
	t.Parallel()

	const (
		centralName = "ccu-composition"
		deviceAddr  = "0001CMP0000001"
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
	if !ok || unit.Diagnoses == nil || unit.EventBus == nil {
		t.Fatal("the test registry holds no central with a diagnosis recorder and a bus; without them this pin asserts nothing")
	}
	unit.ModelRegistry.Put(switchDeviceWithUnnamedChannel(deviceAddr, "Bücherregal", 3))

	ctx, cancel := context.WithCancel(context.Background())
	db := openTestLoomDB(t)
	logger := slog.New(slog.DiscardHandler)
	ccuReports := wireDiagnosticReports(ctx, db, &reportEnv{cfg: cfg, reg: reg}, nil, logger)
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

	// The CCU reports the device unreachable.
	unit.EventBus.Publish(hmevent.DeviceLifecycleEvent{
		Base: hmevent.NewBase(), CentralName: centralName, InterfaceID: "HmIP-RF", Address: deviceAddr,
		Subtype: hmenum.DeviceLifecycleSubtypeAvailabilityChanged, Available: false, Cause: hmenum.AvailabilityCauseDevice,
	})

	var attrs map[string]string
	var sections []diagreport.Section
	deadline := time.Now().Add(5 * time.Second)
	for {
		report, err := n.DiagnoseComposition(ctx)
		if err != nil {
			t.Fatalf("DiagnoseComposition: %v", err)
		}
		sections = report.Sections
		for i := range report.Sections {
			if report.Sections[i].Source == matterSectionSource {
				attrs = sectionAttrs(&report.Sections[i])
			}
		}
		if attrs != nil && attrs["history.0.reason"] != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the composition report names no availability change of endpoint %d in a %s section: %+v", ep, matterSectionSource, sections)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for key, want := range map[string]string{
		"central": centralName, "device": deviceAddr, "kind": "reachable",
		"history.0.event": "availability", "history.0.state": "unreachable", "history.0.reason": "device",
	} {
		if attrs[key] != want {
			t.Errorf("section attr %s = %q, want %q (attrs %v)", key, attrs[key], want, attrs)
		}
	}
	if attrs["endpoint"] == "" || attrs["endpoint"] != strconv.Itoa(int(ep)) {
		t.Errorf("section endpoint = %q, want %d", attrs["endpoint"], ep)
	}
}
