// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

type stubReports struct{ variant string }

func (s *stubReports) List(context.Context, string, string, string) ([]hmapi.DiagnosticReportHead, error) {
	return []hmapi.DiagnosticReportHead{}, nil
}

func (s *stubReports) Get(_ context.Context, id, variant string) (hmapi.DiagnosticReport, bool, error) {
	s.variant = variant
	if id != "ccu-1" {
		return hmapi.DiagnosticReport{}, false, nil
	}
	return hmapi.DiagnosticReport{ID: "ccu-1", Kind: "ccu-reachability", Variant: variant}, true, nil
}

func (s *stubReports) CutNow(_ context.Context, req *hmapi.DiagnosticReportCutRequest) (hmapi.DiagnosticReport, error) {
	if req.Kind != "" && req.Kind != "ccu-reachability" && req.Kind != "command" {
		return hmapi.DiagnosticReport{}, diagnosis.ErrInvalidCut
	}
	if req.Central != "ccu" {
		return hmapi.DiagnosticReport{}, diagnosis.ErrUnknownCentral
	}
	return hmapi.DiagnosticReport{ID: "ccu-2"}, nil
}

func serveReports(svc handlers.DiagnosticReportsService, method, target, body string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Get("/diagnostic-reports/{report}", handlers.GetDiagnosticReport(svc))
	r.Post("/diagnostic-reports", handlers.CutDiagnosticReport(svc))
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(rr, req)
	return rr
}

// A report reads public by default, as an attachment, in JSON or as
// Markdown; an unknown id is 404 and an unknown variant 400. A cut of an
// unknown central is 404.
func TestDiagnosticReportRoutes(t *testing.T) {
	t.Parallel()
	svc := &stubReports{}
	rr := serveReports(svc, http.MethodGet, "/diagnostic-reports/ccu-1", "")
	if rr.Code != http.StatusOK || svc.variant != hmapi.ReportVariantPublic ||
		!strings.Contains(rr.Header().Get("Content-Disposition"), "ccu-reachability-ccu-1-public.json") {
		t.Fatalf("default get: %d variant %q disposition %q", rr.Code, svc.variant, rr.Header().Get("Content-Disposition"))
	}
	rr = serveReports(svc, http.MethodGet, "/diagnostic-reports/ccu-1?variant=full&format=markdown", "")
	if rr.Code != http.StatusOK || svc.variant != hmapi.ReportVariantFull || !strings.HasPrefix(rr.Header().Get("Content-Type"), "text/markdown") {
		t.Fatalf("markdown get: %d variant %q type %q", rr.Code, svc.variant, rr.Header().Get("Content-Type"))
	}
	if rr := serveReports(svc, http.MethodGet, "/diagnostic-reports/gone", ""); rr.Code != http.StatusNotFound {
		t.Errorf("unknown id: %d", rr.Code)
	}
	if rr := serveReports(svc, http.MethodGet, "/diagnostic-reports/ccu-1?variant=raw", ""); rr.Code != http.StatusBadRequest {
		t.Errorf("unknown variant: %d", rr.Code)
	}
	if rr := serveReports(svc, http.MethodPost, "/diagnostic-reports", `{"central":"nope"}`); rr.Code != http.StatusNotFound {
		t.Errorf("cut of an unknown central: %d", rr.Code)
	}
	if rr := serveReports(svc, http.MethodPost, "/diagnostic-reports", `{}`); rr.Code != http.StatusBadRequest {
		t.Errorf("cut without a central: %d", rr.Code)
	}
	if rr := serveReports(svc, http.MethodPost, "/diagnostic-reports", `{"central":"ccu"}`); rr.Code != http.StatusOK {
		t.Errorf("cut: %d %s", rr.Code, rr.Body)
	}
	if rr := serveReports(svc, http.MethodPost, "/diagnostic-reports", `{"central":"ccu","kind":"nonsense"}`); rr.Code != http.StatusBadRequest {
		t.Errorf("cut of an unknown kind: %d", rr.Code)
	}
}
