// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
)

// These guards hold the change log complete: whoever adds a way to change
// something decides what the log keeps of it, or writes down why nothing.
// They read the ways from the router and the registries themselves, so a way
// cannot be added past them. That the named entry is really written is the
// business of the test next to its producer, and for the handlers of
// [TestRouterChangesLeaveTheirEntry].

func TestEveryRESTChangeIsAudited(t *testing.T) {
	t.Parallel()
	checkWays(t, mutatingRESTRoutes(t), auditedRESTWays, "auditedRESTWays")
}

func TestEveryWSChangeIsAudited(t *testing.T) {
	t.Parallel()
	checkWays(t, append(ws.WriteCommands(), "paramset.determine"), auditedWSWays, "auditedWSWays")
}

func TestEveryMCPChangeIsAudited(t *testing.T) {
	t.Parallel()
	deps := auditMCPDeps(t)
	all := mcpToolNames(t, deps)
	deps.AllowWrites = false
	reads := mcpToolNames(t, deps)
	writes := slices.DeleteFunc(all, func(name string) bool { return slices.Contains(reads, name) })
	checkWays(t, writes, auditedMCPWays, "auditedMCPWays")
}

// checkWays compares the ways that exist with the ways that are classified.
func checkWays(t *testing.T, ways []string, table map[string]auditedWay, name string) {
	t.Helper()
	if len(ways) < 10 {
		t.Fatalf("found %d ways, so this checks nothing: %v", len(ways), ways)
	}
	for _, way := range ways {
		entry, ok := table[way]
		switch {
		case !ok:
			t.Errorf("%q changes something and is not in %s (audit_ways_test.go): record it and name the action, or give the reason why the change log leaves it out", way, name)
		case (entry.action == "") == (strings.TrimSpace(entry.exempt) == ""):
			t.Errorf("%s[%q] needs either an action or a reason: %+v", name, way, entry)
		}
	}
	for way := range table {
		if !slices.Contains(ways, way) {
			t.Errorf("%s[%q] names a way that does not exist", name, way)
		}
	}
}

// mutatingRESTRoutes walks the router for every route under /api/v1 that is
// not a read. The node pages are one mounted handler the walk cannot see
// into; their routes come from the OpenAPI document, which
// node_contract_sync_test.go holds to that handler.
func mutatingRESTRoutes(t *testing.T) []string {
	t.Helper()
	writes := []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	found := map[string]bool{}
	err := chi.Walk(rest.NewRouter(fullyWiredRouterDeps()), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path, api := strings.CutPrefix(route, "/api/v1")
		// The event socket is mounted under every method; it is one GET.
		if api && slices.Contains(writes, method) && path != "/node/*" && path != "/events" {
			found[method+" "+path] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	node := 0
	for path, item := range loadOpenAPISpec(t).Paths.Map() {
		if !strings.HasPrefix(path, "/node/") {
			continue
		}
		for method := range item.Operations() {
			if slices.Contains(writes, method) {
				found[method+" "+path] = true
				node++
			}
		}
	}
	if node == 0 {
		t.Fatal("the OpenAPI document has no node route that writes")
	}
	return slices.Sorted(maps.Keys(found))
}

// auditMCPDeps is a tool server with every seam wired. A seam left nil hides
// its tools, so a new one has to be added here first.
func auditMCPDeps(t *testing.T) mcp.Deps {
	t.Helper()
	deps := fullyWiredMCPDeps()
	deps.Projection = fakeDeviceProjector{}
	deps.EditLocks = handlers.NewEditSessions()
	deps.ChannelTypes = plainChannelTypes{}
	deps.Features = central.NewRegistry()
	deps.ParamsetApply = mcpNoopParamsetApply{}
	deps.ConfigRepair = mcpNoopConfigRepair{}
	deps.ConfigCache = mcpNoopConfigCache{}
	deps.RSSIMatrix = mcpNoopRSSIMatrix{}
	deps.RFInterface = mcpNoopRFInterface{}
	v := reflect.ValueOf(deps)
	for i := range v.NumField() {
		if f := v.Field(i); f.Kind() == reflect.Interface && f.IsNil() {
			t.Errorf("mcp.Deps.%s is not wired here, so its tools are not checked", v.Type().Field(i).Name)
		}
	}
	return deps
}

type plainChannelTypes struct{}

func (plainChannelTypes) ChannelTypeLabel(channelType string) string { return channelType }

// TestRouterChangesLeaveTheirEntry sends the changes that are recorded in
// their handler and nowhere else through the production router and wants the
// one entry the table above promises, by the account that asked.
func TestRouterChangesLeaveTheirEntry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ way, path, body string }{
		{"PATCH /users/{subject}", "/users/bert", `{"role":"viewer"}`},
		{"PATCH /auth/me/password", "/auth/me/password", `{"current_password":"old-password","new_password":"new-password-1"}`},
		{"DELETE /config/sections/{section}", "/config/sections/north.mqtt", ``},
		{"PUT /centrals/{name}", "/centrals/ccu", `{"host":"192.0.2.1","enabled":true,"interfaces":[{"name":"HmIP-RF"}]}`},
		{"PUT /diagnostics/log-levels/{path}", "/diagnostics/log-levels/north", `{"level":"debug"}`},
		{"DELETE /diagnostics/log-levels/{path}", "/diagnostics/log-levels/north", ``},
		{"PUT /diagnostics/log-level", "/diagnostics/log-level", `{"level":"debug"}`},
		{"POST /diagnostics/capture", "/diagnostics/capture", `{"duration_seconds":60}`},
		{"POST /diagnostics/capture/{id}/stop", "/diagnostics/capture/1/stop", ``},
		{"POST /diagnostics/rpc-recording", "/diagnostics/rpc-recording", `{}`},
		{"POST /diagnostics/rpc-recording/stop", "/diagnostics/rpc-recording/stop", ``},
		{"PUT /system/startup-capture", "/system/startup-capture", `{"enabled":true}`},
		{"PUT /measurements/recording", "/measurements/recording", `{"central":"ccu","interface_id":"HmIP-RF","channel":"A:1","parameter":"STATE","record":true}`},
		{"POST /areas", "/areas", `{"name":"Upstairs"}`},
		{"POST /rooms", "/rooms", `{"name":"Bath"}`},
		{"DELETE /incidents", "/incidents", ``},
	} {
		t.Run(tc.way, func(t *testing.T) {
			t.Parallel()
			want := auditedRESTWays[tc.way].action
			if want == "" {
				t.Fatalf("%s names no action in auditedRESTWays", tc.way)
			}
			buf := audit.NewBuffer(4)
			deps := fullyWiredRouterDeps()
			deps.AuditRecorder = buf
			deps.AuthResolve = func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					id := auth.Identity{Subject: "anna", Scheme: auth.SchemeSession, Role: auth.RoleAdmin}
					next.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), id)))
				})
			}
			method, _, _ := strings.Cut(tc.way, " ")
			req := httptest.NewRequest(method, "/api/v1"+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			rest.NewRouter(deps).ServeHTTP(rec, req)
			rows := buf.List(4)
			if rec.Code >= 300 || len(rows) != 1 || rows[0].Action != want || rows[0].User != "anna" {
				t.Errorf("status %d %.200s, entries %+v; want one %s by anna", rec.Code, rec.Body.String(), rows, want)
			}
		})
	}
}
