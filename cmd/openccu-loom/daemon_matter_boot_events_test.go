// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"log/slog"
	"testing"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/im"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
)

// Wire identities of the two events a controller reads out-of-band right
// after CASE. Spelled out rather than imported so the pin fails if a cluster
// constant is renumbered underneath it.
const (
	basicInformationClusterID     datatype.ClusterID = 0x0028
	basicInformationStartUpEvent  datatype.EventID   = 0x0000
	generalDiagnosticsClusterID   datatype.ClusterID = 0x0033
	generalDiagnosticsBootReasonE datatype.EventID   = 0x0003
)

// TestMatterBootEventsAreReadableAfterWiring asserts the effect of the
// boot-lifecycle emit rather than its presence: after the Matter runtime is
// wired, a read of BasicInformation StartUp and GeneralDiagnostics BootReason
// answers with an event, through the same [im.NewEventReports] path the
// receive dispatcher uses for a controller's ReadRequest.
//
// Apple Home's MTRDevice waits for these Critical events as part of its
// Subscribe-Initial state machine; without them the controller transitions
// Subscribing → Unsubscribed and surfaces the bridge as "added but not
// supported". Nothing else in the repository notices when they go missing:
// the emit happens once at boot from the composition root, so a unit test of
// the cluster server proves only that EmitStartUp works when something calls
// it. The failure was found by the nightly chip-tool suite, four days after
// it shipped.
//
// Two ways this has broken, both of which this pin catches:
//
//   - The emit is not reached — the cluster servers' event emitters are bound
//     during topology assembly, so an emit ordered before the first
//     reassemble silently no-ops.
//   - The events are emitted and then evicted before anyone can read them,
//     because ordinary traffic shares their priority class in the event
//     buffer.
func TestMatterBootEventsAreReadableAfterWiring(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = "127.0.0.1:0"
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-boot-events", Host: "127.0.0.1"}}

	reg := buildTestRegistry(t, "ccu-boot-events")
	ctx, cancel := context.WithCancel(context.Background())

	wiring, closers, teardown := wireMatterRuntime(
		ctx, cfg, reg, openTestLoomDB(t), nil, health.NewTracker(), nil, nil, nil,
		slog.New(slog.DiscardHandler), nil, nil,
	)
	// Cancel here rather than in a t.Cleanup of its own. Cleanups run LIFO, and
	// openTestLoomDB registers its close-and-remove between this call and the
	// cancel: a separately registered cancel would therefore fire *after* the
	// database directory was already being removed, leaving ctx-bound
	// goroutines writing into it and failing the test with
	// "TempDir RemoveAll cleanup: directory not empty".
	t.Cleanup(func() {
		cancel()
		for _, c := range closers {
			c()
		}
		if teardown != nil {
			teardown()
		}
	})

	n, ok := pagesNode(wiring.nodeUI)
	if !ok || n.Node == nil {
		t.Fatalf("matter runtime did not hand the node page family a node (%T); without it this pin asserts nothing", wiring.nodeUI.Node)
	}
	bridge := n.Bridge()

	for _, tc := range []struct {
		name    string
		cluster datatype.ClusterID
		event   datatype.EventID
	}{
		{"BasicInformation.StartUp", basicInformationClusterID, basicInformationStartUpEvent},
		{"GeneralDiagnostics.BootReason", generalDiagnosticsClusterID, generalDiagnosticsBootReasonE},
	} {
		path := im.ConcreteEventPath{
			HasEndpoint: true, Endpoint: 0,
			HasCluster: true, Cluster: tc.cluster,
			HasEvent: true, Event: tc.event,
		}
		_, reports := im.NewEventReports(context.Background(), commissionerEventRead(bridge.Dispatcher()), bridge.EventLog(), []im.ConcreteEventPath{path}, nil)
		if len(reports) == 0 {
			t.Errorf("%s: read-event returned no report after boot — a controller reads an empty EventReportIBs list here", tc.name)
			continue
		}
		if got := reports[0].Priority; got != im.EventPriorityCritical {
			t.Errorf("%s: priority = %v, want Critical (matter.js: both events are declared critical)", tc.name, got)
		}
	}
}

// TestMatterBootEventsSurviveAnInterfaceFlap is the second half: the events
// are still readable after the volume of traffic that used to displace them.
//
// A CCU interface flap forces every bridged device unavailable and back, and
// each flip fires a BridgedDeviceBasicInformation ReachableChanged event. On
// a 36-device central that is 72 events from one flap. While those were
// emitted as Critical into a 64-entry critical class, they pushed out the two
// boot events — which is exactly how this broke in production.
func TestMatterBootEventsSurviveAnInterfaceFlap(t *testing.T) {
	t.Parallel()

	log := im.NewEventLog()
	log.AppendRecord(im.EventRecord{Priority: im.EventPriorityCritical, Endpoint: 0, Cluster: basicInformationClusterID, EventID: basicInformationStartUpEvent})
	log.AppendRecord(im.EventRecord{Priority: im.EventPriorityCritical, Endpoint: 0, Cluster: generalDiagnosticsClusterID, EventID: generalDiagnosticsBootReasonE})

	// Two flips per device, on the scale of a large central — well past the
	// buffer's harvesting threshold, so this measures retention and not
	// headroom.
	for range 5000 {
		log.AppendRecord(im.EventRecord{Priority: im.EventPriorityInfo, Endpoint: 1, Cluster: 0x0039, EventID: 0x0003})
	}

	for _, tc := range []struct {
		name    string
		cluster datatype.ClusterID
		event   datatype.EventID
	}{
		{"BasicInformation.StartUp", basicInformationClusterID, basicInformationStartUpEvent},
		{"GeneralDiagnostics.BootReason", generalDiagnosticsClusterID, generalDiagnosticsBootReasonE},
	} {
		path := im.ConcreteEventPath{
			HasEndpoint: true, Endpoint: 0,
			HasCluster: true, Cluster: tc.cluster,
			HasEvent: true, Event: tc.event,
		}
		if _, reports := im.NewEventReports(context.Background(), commissionerEventRead(nil), log, []im.ConcreteEventPath{path}, nil); len(reports) == 0 {
			t.Errorf("%s: evicted by ReachableChanged traffic", tc.name)
		}
	}
}

// commissionerEventRead is the read authority of a commissioner on its PASE
// session: it reads every event that is not fabric-sensitive, which both
// boot events are, so the ACL verdict that [im.NewEventReports] runs keeps
// these assertions about retention and not about grants. checker is the
// bridge's dispatcher where one is wired, nil for a bare log.
func commissionerEventRead(checker any) im.EventReadAuthorizer {
	auth := im.EventReadAuthorizer{Subject: contract.Subject{AuthMode: datatype.AuthModePASE}}
	if c, ok := checker.(im.ACLChecker); ok {
		auth.Checker = c
	}
	return auth
}
