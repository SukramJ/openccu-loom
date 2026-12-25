// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// DiagnosticReportsService is the CCU diagnostic report service (ADR 0098)
// as the REST surface reads it.
type DiagnosticReportsService interface {
	List(ctx context.Context, central, kind, code string) ([]hmapi.DiagnosticReportHead, error)
	Get(ctx context.Context, id, variant string) (hmapi.DiagnosticReport, bool, error)
	CutNow(ctx context.Context, req *hmapi.DiagnosticReportCutRequest) (hmapi.DiagnosticReport, error)
}

// ListDiagnosticReports serves GET /diagnostic-reports.
func ListDiagnosticReports(svc DiagnosticReportsService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		items, err := svc.List(r.Context(), q.Get("central"), q.Get("kind"), q.Get("code"))
		if err != nil {
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Report list failed", err)
			return
		}
		JSON(w, http.StatusOK, hmapi.DiagnosticReportList{Items: items})
	}
}

// GetDiagnosticReport serves GET /diagnostic-reports/{report}.
func GetDiagnosticReport(svc DiagnosticReportsService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		variant := q.Get("variant")
		if variant == "" {
			variant = hmapi.ReportVariantPublic
		}
		format := q.Get("format")
		if format == "" {
			format = "json"
		}
		if (variant != hmapi.ReportVariantPublic && variant != hmapi.ReportVariantFull) || (format != "json" && format != "markdown") {
			problem.Write(w, http.StatusBadRequest, problem.New(problem.TypeValidation, r, "Invalid query", "variant is public or full, format is json or markdown"))
			return
		}
		id := chi.URLParam(r, "report")
		rep, ok, err := svc.Get(r.Context(), id, variant)
		if err != nil {
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Report read failed", err)
			return
		}
		if !ok {
			problem.Write(w, http.StatusNotFound, problem.New(problem.TypeNotFound, r, "Report not found", "the daemon keeps no report "+id))
			return
		}
		name := fmt.Sprintf("%s-%s-%s", rep.Kind, rep.ID, variant)
		if format == "markdown" {
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.md"`)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(diagnosis.Markdown(&rep))) //nolint:gosec // G705: served as a text/markdown attachment, never rendered as HTML
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		JSON(w, http.StatusOK, rep)
	}
}

// CutDiagnosticReport serves POST /diagnostic-reports.
func CutDiagnosticReport(svc DiagnosticReportsService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req hmapi.DiagnosticReportCutRequest
		if err := DecodeJSON(r, &req); err != nil {
			problem.Write(w, DecodeJSONStatus(err), problem.New(problem.TypeValidation, r, "Invalid request body", err.Error()))
			return
		}
		if req.Central == "" {
			problem.Write(w, http.StatusBadRequest, problem.New(problem.TypeValidation, r, "Invalid body", "central is required"))
			return
		}
		rep, err := svc.CutNow(r.Context(), &req)
		switch {
		case errors.Is(err, diagnosis.ErrInvalidCut):
			problem.Write(w, http.StatusBadRequest, problem.New(problem.TypeValidation, r, "Invalid body", err.Error()))
			return
		case errors.Is(err, diagnosis.ErrUnknownCentral), errors.Is(err, diagnosis.ErrUnknownInterface):
			problem.Write(w, http.StatusNotFound, problem.New(problem.TypeNotFound, r, "Not found", err.Error()))
			return
		case err != nil:
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Report cut failed", err)
			return
		}
		JSON(w, http.StatusOK, rep)
	}
}
