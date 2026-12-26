// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
)

// TestNodePageWritesAreAudited drives the node page's writes through the
// daemon's router over the daemon's bridge. The pages belong to
// go-fabric-ui, so only the real handler shows that the routes, the status
// codes and the entries still meet.
func TestNodePageWritesAreAudited(t *testing.T) {
	mw, pages, _, _ := eraseRuntime(t, "ccu-node-audit")
	setExposure(t, pages, true) // a node without an endpoint cannot be paired
	buf := audit.NewBuffer(10)
	admin := auth.Identity{Subject: "anna", Scheme: auth.SchemeSession, Role: auth.RoleAdmin}
	router := rest.NewRouter(rest.Deps{
		StartedAt: time.Now(), NodeUI: mw.nodeUI, AuditRecorder: buf,
		AuthResolve: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), admin)))
			})
		},
		IsAdmin: func(*http.Request) bool { return true },
	})
	read := 0
	for _, tc := range []struct {
		path, body string
		action     audit.Action // "" for an attempt that must leave nothing
	}{
		{"pairing/window", `{"duration_seconds":180}`, audit.ActionMatterShare},
		{"pairing/window", `{"duration_seconds":180}`, ""}, // one is open already
		{"pairing/window/close", "", audit.ActionMatterShare},
		{"maintenance/factory-reset", `{}`, ""}, // not confirmed
		{"maintenance/factory-reset", `{"confirm":"remove-all-fabrics"}`, audit.ActionMatterFactoryReset},
		{"maintenance/erase", `{}`, ""}, // not confirmed
		{"maintenance/erase", `{"confirm":"erase-node"}`, audit.ActionMatterErase},
	} {
		rec := serveNodeAPIOn(t, router, http.MethodPost, "/api/v1/node/"+tc.path, tc.body)
		if ok := rec.Code < 300; ok != (tc.action != "") {
			t.Fatalf("POST %s %s = %d %s", tc.path, tc.body, rec.Code, rec.Body.String())
		}
		rows := buf.List(10)
		rows, read = rows[:len(rows)-read], len(rows)
		if tc.action == "" {
			if len(rows) != 0 {
				t.Errorf("a refused %s left %+v", tc.path, rows)
			}
			continue
		}
		if len(rows) != 1 || rows[0].Action != tc.action || rows[0].User != "anna" {
			t.Errorf("POST %s left %+v, want one %s by anna", tc.path, rows, tc.action)
		}
	}
}

// TestReassemblyIsAuditedWithItsAuthor covers the button of the node page.
// The daemon re-assembles by itself too, and that is nobody's change.
func TestReassemblyIsAuditedWithItsAuthor(t *testing.T) {
	t.Parallel()
	buf := audit.NewBuffer(4)
	reassemble := matterReassembler(func(context.Context) error { return nil }, buf, slog.New(slog.DiscardHandler))
	if err := reassemble(t.Context()); err != nil || buf.Len() != 0 {
		t.Fatalf("err = %v with %d entries, want none without a caller", err, buf.Len())
	}
	if err := reassemble(auth.ContextWithIdentity(t.Context(), auth.Identity{Subject: "anna"})); err != nil {
		t.Fatal(err)
	}
	if rows := buf.List(4); len(rows) != 1 || rows[0].Action != audit.ActionMatterForceSync || rows[0].User != "anna" {
		t.Errorf("entries = %+v, want one matter_force_sync by anna", rows)
	}
}
