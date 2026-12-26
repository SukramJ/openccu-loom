// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
)

func TestNodeWritesAreRecordedWithTheirAuthor(t *testing.T) {
	t.Parallel()
	for path, route := range nodeAuditRoutes {
		for _, tc := range []struct {
			method string
			status int
			want   int
		}{
			{http.MethodPost, http.StatusOK, 1},
			{http.MethodPost, http.StatusAccepted, 1},
			{http.MethodPost, http.StatusConflict, 0},
			{http.MethodPost, http.StatusInternalServerError, 0},
			{http.MethodGet, http.StatusOK, 0},
		} {
			buf := audit.NewBuffer(4)
			h := auditNodeWrites(buf, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.status) }))
			req := httptest.NewRequest(tc.method, path, http.NoBody)
			h.ServeHTTP(httptest.NewRecorder(), req.WithContext(audit.WithActor(req.Context(), audit.Actor{User: "anna"})))
			rows := buf.List(4)
			if len(rows) != tc.want {
				t.Errorf("%s %s answered %d: %d entries, want %d", tc.method, path, tc.status, len(rows), tc.want)
				continue
			}
			if tc.want == 1 && (rows[0].Action != route.action || rows[0].Note != route.note || rows[0].User != "anna") {
				t.Errorf("%s: entry = %+v, want %s %q by anna", path, rows[0], route.action, route.note)
			}
		}
	}
}
