// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/eligibility"
	"thingfabric.dev/go-fabric/node"
	"thingfabric.dev/go-fabric/surface"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
)

// serveNodeAPI mounts go-fabric-ui's node routes over opts as the router
// does (rest.NodeAPI under /api/v1, with the boot-window replacement),
// with every request admitted as admin, and serves one request. It is the
// test's way to drive a window, a selection or a read the way the
// operator does, through the handler, rather than through a seam of the
// daemon's own.
func serveNodeAPI(t *testing.T, opts fabricui.Options, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return serveNodeAPIOn(t, newNodeAPI(t, opts), method, path, body)
}

// newNodeAPI is the handler serveNodeAPI serves one request on; a test
// that drives several requests against one window keeps it.
func newNodeAPI(t *testing.T, opts fabricui.Options) http.Handler {
	t.Helper()
	opts.Prefix = "/api/v1"
	opts.Admin = func(*http.Request) bool { return true }
	h, err := rest.NodeAPI(opts)
	if err != nil {
		t.Fatalf("mount node API: %v", err)
	}
	return h
}

func serveNodeAPIOn(t *testing.T, mux http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rdr)
	// A loopback host, which go-fabric-ui serves without a listed name
	// (httptest's example.com is refused as host_not_allowed), and the
	// page's request header, without which no request has admin rights.
	req.Host = "127.0.0.1"
	req.Header.Set(fabricui.RequestHeader, "1")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

type recordingAudit struct{ entries []audit.Entry }

func (a *recordingAudit) Record(e audit.Entry)   { a.entries = append(a.entries, e) }
func (a *recordingAudit) List(int) []audit.Entry { return a.entries }

// observedNode is a node the bridge observes: it hands the registered
// observers and report callbacks to the test, which fires the transitions
// and kept reports a node reports. The embedded source is nil: a method
// the bridge reaches beyond these panics, which is the test's way to see
// it.
type observedNode struct {
	fabricui.NodeSource
	window    node.WindowSnapshot
	observers []node.Observers
	reports   []func(context.Context, diagreport.Summary)
}

func (n *observedNode) OnHealthSample(func(context.Context, node.HealthSample)) func() {
	return func() {}
}

func (n *observedNode) OnDiagnosticEvent(func(context.Context, node.DiagnosticEvent)) func() {
	return func() {}
}

func (n *observedNode) OnDiagnosticReport(fn func(context.Context, diagreport.Summary)) func() {
	i := len(n.reports)
	n.reports = append(n.reports, fn)
	return func() { n.reports[i] = nil }
}

func (n *observedNode) Observe(o node.Observers) func() {
	i := len(n.observers)
	n.observers = append(n.observers, o)
	return func() { n.observers[i] = node.Observers{} }
}

func (n *observedNode) Window() node.WindowSnapshot { return n.window }

// TestWireMatterNodeEventsPublishesEveryEventTypeUnderTheNodeTopic pins the
// WebSocket bridge: each of go-fabric-ui's event types reaches the hub as
// `node.<type>` with the stream's payload — the fabric, window and
// surface transitions from the node's own observers, which go-fabric-ui
// does not route through the event source, the endpoint and exposure changes from
// the event source (the daemon reports an operator's exposure change through
// the same sink from the selection itself, pinned by
// TestOperatorSelectionChangeReachesTheWebSocketHub) — and only an
// added and a removed fabric land in the audit ledger.
// The negative control is the unsubscribe: after it, the hub sees nothing.
func TestWireMatterNodeEventsPublishesEveryEventTypeUnderTheNodeTopic(t *testing.T) {
	t.Parallel()
	hub := ws.NewHub()
	src := fabricui.NewEvents()
	n := &observedNode{}
	rec := &recordingAudit{}
	unsub := wireMatterNodeEvents(src, n, hub, rec)
	if len(n.observers) != 1 {
		t.Fatalf("the bridge registered %d node observers, want 1", len(n.observers))
	}
	obs := n.observers[0]

	events := []fabricui.Event{
		{Type: fabricui.EventFabricAdded, Data: fabricui.FabricEvent{FabricIndex: 2, VendorID: 0x1349, VendorName: eligibility.VendorName(0x1349), Label: "Home"}},
		{Type: fabricui.EventWindowOpened, Data: fabricui.WindowEvent{Discriminator: 3840, DurationSeconds: 300}},
		{Type: fabricui.EventWindowClosed, Data: fabricui.WindowEvent{}},
		{Type: fabricui.EventEndpointsChanged, Data: struct{}{}},
		{Type: fabricui.EventExposureChanged, Data: fabricui.ExposureEvent{Keys: []string{"ccu|000A|4|custom|switch"}}},
		{Type: fabricui.EventFabricRemoved, Data: fabricui.FabricEvent{FabricIndex: 2}},
		{Type: fabricui.EventSurfaceChanged, Data: fabricui.SurfaceChangedEvent{Endpoints: []string{"ccu|000A|4"}}},
	}
	obs.OnFabricAdded(t.Context(), node.FabricInfo{FabricIndex: 2, VendorID: 0x1349, Label: "Home"})
	obs.OnWindowTransition(t.Context(), node.WindowSnapshot{Open: true, Discriminator: 3840, Timeout: 300 * time.Second})
	// A repeated snapshot of the same state is no transition.
	obs.OnWindowTransition(t.Context(), node.WindowSnapshot{Open: true, Discriminator: 3840, Timeout: 300 * time.Second})
	obs.OnWindowTransition(t.Context(), node.WindowSnapshot{})
	src.Publish(t.Context(), events[3])
	src.Publish(t.Context(), events[4])
	obs.OnFabricRemoved(t.Context(), node.FabricInfo{FabricIndex: 2})
	obs.OnSurfaceChanged(t.Context(), surface.SurfaceChange{Endpoint: "ccu|000A|4"})
	if len(n.reports) != 1 {
		t.Fatalf("the bridge registered %d report callbacks, want 1", len(n.reports))
	}
	n.reports[0](t.Context(), diagreport.Summary{ID: "r1", Kind: diagreport.KindStartup, Role: diagreport.RoleDevice, Outcome: diagreport.OutcomeSucceeded})
	// The hub's replay ring is what a subscriber resuming from cursor 0
	// reads; it holds every published frame in order.
	got := hub.Replay(0, func(topic string) bool { return strings.HasPrefix(topic, nodeTopicPrefix) }).Events
	if len(got) != len(events)+1 {
		t.Fatalf("hub holds %d node frames, want %d: %+v", len(got), len(events)+1, got)
	}
	// The kept report is go-fabric-ui's report head, as GET
	// /node/diagnostic-reports lists it.
	report := got[len(events)]
	reportPayload, _ := json.Marshal(report.Payload)
	var head struct{ ID, Kind, Role, Outcome string }
	if err := json.Unmarshal(reportPayload, &head); err != nil {
		t.Fatalf("decode report head %s: %v", reportPayload, err)
	}
	if report.Topic != nodeTopicDiagnosticReport || head.ID != "r1" || head.Kind != "startup" || head.Outcome == "" {
		t.Errorf("report frame = %q %s, want %q with the head of r1", report.Topic, reportPayload, nodeTopicDiagnosticReport)
	}
	for i, ev := range events {
		want := nodeTopicPrefix + ev.Type
		frame := got[i]
		if frame.Topic != want || frame.Type != want {
			t.Errorf("frame %d topic/type = %q/%q, want %q", i, frame.Topic, frame.Type, want)
		}
		if frame.When.IsZero() {
			t.Errorf("frame %d carries no timestamp", i)
		}
		if frame.Audience != nodeTopics[ev.Type].audience {
			t.Errorf("%s audience = %q, want the table's %q", want, frame.Audience, nodeTopics[ev.Type].audience)
		}
		gotPayload, _ := json.Marshal(frame.Payload)
		wantPayload, _ := json.Marshal(ev.Data)
		if !bytes.Equal(gotPayload, wantPayload) {
			t.Errorf("%s payload = %s, want the stream's %s", want, gotPayload, wantPayload)
		}
	}
	want := []audit.Action{audit.ActionMatterCommissioning, audit.ActionMatterFabricRevoke}
	if len(rec.entries) != len(want) {
		t.Fatalf("audit = %+v, want %v", rec.entries, want)
	}
	for i, e := range rec.entries {
		if e.Action != want[i] || e.User != nodeAuditActor || e.Note != "fabric_index=2" {
			t.Errorf("audit[%d] = %+v, want %s by %q for fabric 2", i, e, want[i], nodeAuditActor)
		}
	}

	unsub()
	src.Publish(t.Context(), fabricui.Event{Type: fabricui.EventEndpointsChanged, Data: struct{}{}})
	if n.observers[0].OnFabricAdded != nil {
		t.Fatal("the unsubscribe left the node observer registered")
	}
	if n.reports[0] != nil {
		t.Fatal("the unsubscribe left the report callback registered")
	}
	if after := hub.Replay(0, nil).Events; len(after) != len(events)+1 {
		t.Fatalf("a frame reached the hub after the unsubscribe: %d frames, want %d", len(after), len(events)+1)
	}
}

// TestWireMatterNodeEventsWithoutASourceIsANoop: a disabled bridge has no
// event source and no node; the bridge must not dereference either.
func TestWireMatterNodeEventsWithoutASourceIsANoop(t *testing.T) {
	t.Parallel()
	wireMatterNodeEvents(nil, nil, ws.NewHub(), nil)()
}
