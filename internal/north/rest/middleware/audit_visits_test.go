// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
)

// TestAuditVisitsRecordsOneLoginPerVisit sends several requests under each
// scheme. A session was recorded when it was issued, and a token is no login.
func TestAuditVisitsRecordsOneLoginPerVisit(t *testing.T) {
	t.Parallel()
	for scheme, want := range map[auth.Scheme]int{
		auth.SchemeIngress: 1, auth.SchemeOcculite: 1, auth.SchemeBasic: 1,
		auth.SchemeSession: 0, auth.SchemeOIDC: 0, auth.SchemeBearer: 0, auth.SchemeOcculiteToken: 0,
	} {
		buf := audit.NewBuffer(10)
		served := 0
		h := AuditVisits(audit.NewLoginLog(buf, nil))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
		for range 5 {
			req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			h.ServeHTTP(httptest.NewRecorder(), req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{Subject: "anna", Scheme: scheme})))
			h.ServeHTTP(httptest.NewRecorder(), req) // nobody
		}
		rows := buf.List(10)
		if len(rows) != want || served != 10 {
			t.Errorf("%s: %d entries over %d requests, want %d over 10", scheme, len(rows), served, want)
		}
		if want == 1 && len(rows) == 1 && (rows[0].Action != audit.ActionLogin || rows[0].User != "anna") {
			t.Errorf("%s: entry = %+v", scheme, rows[0])
		}
	}
}
