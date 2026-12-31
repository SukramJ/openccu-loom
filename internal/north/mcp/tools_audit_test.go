// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// serveMCPAs mounts the real Streamable-HTTP handler behind a middleware
// that attaches id to every request — the shape the daemon's resolve
// chain produces at the mount — and returns a connected client session.
// Going through the HTTP transport is the point: it is what proves the
// identity survives into the tool handler at all.
func serveMCPAs(t *testing.T, id auth.Identity, deps mcp.Deps) *mcpsdk.ClientSession {
	t.Helper()

	handler := mcp.Handler(deps)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), id)))
	}))
	t.Cleanup(srv.Close)

	c := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcpsdk.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// TestListAudit_DeniedForViewer pins the boundary REST draws explicitly:
// GET /audit is mounted With(admin) because the change-log names which
// operator changed which credential-bearing section. The MCP mount gates
// the whole tool set at viewer (operator once writes are allowed), so
// without the tool's own role check a read-only token enumerates the
// entire configuration change history.
func TestListAudit_DeniedForViewer(t *testing.T) {
	buf := audit.NewBuffer(10)
	buf.Record(audit.Entry{Action: audit.ActionDataPointWrite, DeviceAddress: "ADDR001", User: "admin"})
	devs, _, _ := makeDeviceFixture()

	cs := serveMCPAs(t, auth.Identity{Subject: "watcher", Role: auth.RoleViewer, Scheme: auth.SchemeBasic}, mcp.Deps{
		Centrals: &fakeCentrals{names: []string{"ccu1"}},
		Devices:  devs,
		Audit:    buf,
	})

	res := callTool(t, cs, "list_audit", map[string]any{})
	if !res.IsError {
		t.Fatalf("list_audit answered a viewer identity: %+v", res.StructuredContent)
	}
}

// TestListAudit_ReevaluatesTheCallersIdentityPerRequest pins that the
// admin gate answers the identity of the request that calls the tool, not
// the one that opened the connection.
//
// The transport keeps a session alive across HTTP requests, so a handler
// context captured at initialize time would keep reporting the identity that
// established it: an operator reusing an admin's session id, or an admin
// demoted mid-session, would keep reading the change-log. The middleware here
// swaps the identity between the handshake and the call, which is exactly the
// distinction a single-identity test cannot make.
func TestListAudit_ReevaluatesTheCallersIdentityPerRequest(t *testing.T) {
	buf := audit.NewBuffer(10)
	buf.Record(audit.Entry{Action: audit.ActionDataPointWrite, DeviceAddress: "ADDR001", User: "admin"})
	devs, _, _ := makeDeviceFixture()

	var current atomic.Pointer[auth.Identity]
	current.Store(&auth.Identity{Subject: "boss", Role: auth.RoleAdmin, Scheme: auth.SchemeBasic})

	handler := mcp.Handler(mcp.Deps{
		Centrals: &fakeCentrals{names: []string{"ccu1"}},
		Devices:  devs,
		Audit:    buf,
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), *current.Load())))
	}))
	t.Cleanup(srv.Close)

	c := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcpsdk.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	// The connection was established by an admin; the caller is not one.
	current.Store(&auth.Identity{Subject: "watcher", Role: auth.RoleViewer, Scheme: auth.SchemeBasic})

	res := callTool(t, cs, "list_audit", map[string]any{})
	if !res.IsError {
		t.Fatalf("list_audit answered the connection's identity instead of the caller's: %+v", res.StructuredContent)
	}
}

// TestWriteToolsRecordTheCallersIdentity pins that the audit rows the two
// MCP write tools record carry the resolved per-request identity as User.
// The mount resolves it before the tool runs (callerHasRole reads it for
// list_audit), so an empty User here is the producer dropping the actor —
// and "who changed this?" becomes unanswerable for assistant-driven writes.
func TestWriteToolsRecordTheCallersIdentity(t *testing.T) {
	buf := audit.NewBuffer(10)
	devs, _, _ := makeDeviceFixture()
	h, _ := makeHubWithProgram("ccu1", "prog-42")
	hubs := newFakeHubs()
	hubs.add("ccu1", h)

	cs := serveMCPAs(t, auth.Identity{Subject: "assistant-op", Role: auth.RoleOperator, Scheme: auth.SchemeBearer}, mcp.Deps{
		Centrals:    &fakeCentrals{names: []string{"ccu1"}},
		Devices:     devs,
		Writer:      &fakeWriter{},
		Hubs:        hubs,
		Audit:       buf,
		AllowWrites: true,
	})

	if res := callTool(t, cs, "set_datapoint", map[string]any{
		"central_name": "ccu1", "address": "ADDR001", "parameter": "STATE", "value": true,
	}); res.IsError {
		t.Fatalf("set_datapoint: %v", res.Content)
	}
	if res := callTool(t, cs, "trigger_program", map[string]any{
		"central_name": "ccu1", "program_id": "prog-42",
	}); res.IsError {
		t.Fatalf("trigger_program: %v", res.Content)
	}

	// Exactly ONE row, and it is set_datapoint's: trigger_program must not
	// record its own entry. Program runs are audited once, by the
	// ProgramExecutedEvent subscriber in the composition root
	// (cmd/openccu-loom/program_execute_audit.go), which attributes the MCP
	// route through the "mcp:program-trigger" source stamp — a second row
	// here made every MCP-triggered run look like it ran twice.
	entries := buf.List(10)
	if len(entries) != 1 {
		t.Fatalf("expected 1 audit row (set_datapoint only), got %d", len(entries))
	}
	if e := entries[0]; e.User != "assistant-op" {
		t.Errorf("audit row %s: User=%q, want the resolved caller %q", e.Action, e.User, "assistant-op")
	}
}

// TestListInterfaces_HidesTheHostFromAViewer pins that the address of the CCU is
// for administrators over MCP as over REST.
func TestListInterfaces_HidesTheHostFromAViewer(t *testing.T) {
	for role, want := range map[auth.Role]string{auth.RoleViewer: "", auth.RoleAdmin: "192.0.2.7"} {
		deps := fleetDeps()
		deps.Interfaces = &fakeInterfaceLister{interfaces: []hmapi.InterfaceState{{ID: "a", Host: "192.0.2.7"}}}
		cs := serveMCPAs(t, auth.Identity{Subject: "x", Role: role, Scheme: auth.SchemeBasic}, deps)
		var out struct {
			Interfaces []hmapi.InterfaceState `json:"interfaces"`
		}
		unmarshalStructured(t, callTool(t, cs, "list_interfaces", map[string]any{}), &out)
		if len(out.Interfaces) != 1 || out.Interfaces[0].Host != want {
			t.Errorf("%s: %+v, want the host %q", role, out.Interfaces, want)
		}
	}
}
