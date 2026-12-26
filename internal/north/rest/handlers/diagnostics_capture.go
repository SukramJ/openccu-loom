// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/diagnostics"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// CaptureService is the narrow facade the capture endpoints depend
// on. *diagnostics.Manager satisfies it.
type CaptureService interface {
	Start(opts diagnostics.StartOptions) (diagnostics.Summary, error)
	Stop(id string) (diagnostics.Summary, error)
	List() []diagnostics.Summary
	Get(id string) (diagnostics.Summary, error)
	OpenArchive(id string) ([]byte, error)
}

// CaptureStartRequest is the body of `POST /api/v1/diagnostics/capture`.
type CaptureStartRequest struct {
	DurationSeconds int               `json:"duration_seconds,omitempty"`
	LogLevels       map[string]string `json:"log_levels,omitempty"`
	Anonymise       *bool             `json:"anonymise,omitempty"`
}

// StartCapture begins a new capture session. Returns 202 + summary;
// the operator polls `GET .../capture/{id}` to follow progress.
func StartCapture(svc CaptureService, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "capture service unwired", ""))
			return
		}
		var req CaptureStartRequest
		if r.ContentLength != 0 {
			// The body is optional; see StartRPCRecording for the -1.
			if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
				problem.Write(w, DecodeJSONStatus(err),
					problem.New(problem.TypeBadRequest, r, "invalid body", err.Error()))
				return
			}
		}
		anon := true
		if req.Anonymise != nil {
			anon = *req.Anonymise
		}
		// Attribute the capture to the authenticated caller so
		// Manager.Start honours the explicit Anonymise choice above. Its
		// gate force-anonymises whenever Triggered is empty, which is what
		// keeps an unauthenticated or auto/scheduled capture from ever
		// leaking raw device addresses: only a real authenticated subject
		// (not the "anonymous" audit fallback) sets Triggered here, so an
		// unauthenticated Anonymise=false request is still anonymised.
		triggered := ""
		if id, ok := auth.IdentityFrom(r.Context()); ok && id.Subject != "" {
			triggered = id.Subject
		}
		opts := diagnostics.StartOptions{
			Duration:          time.Duration(req.DurationSeconds) * time.Second,
			LogLevelOverrides: req.LogLevels,
			Anonymise:         anon,
			Triggered:         triggered,
		}
		summary, err := svc.Start(opts)
		if err != nil {
			switch {
			case errors.Is(err, diagnostics.ErrCaptureBusy):
				problem.Write(w, http.StatusConflict,
					problem.New(problem.TypeConflict, r, "capture already running", ""))
			case errors.Is(err, diagnostics.ErrCaptureDurationTooLong):
				problem.Write(w, http.StatusBadRequest,
					problem.New(problem.TypeBadRequest, r, "duration exceeds 30-minute cap", ""))
			default:
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "capture start failed", err)
			}
			return
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   identityFromCtx(r.Context()),
				Action: audit.ActionDiagnosticsCaptureStart,
				Note:   summary.ID,
			})
		}
		JSON(w, http.StatusAccepted, summary)
	}
}

// StopCapture stops the active capture (or the supplied id) and
// finalises the archive.
func StopCapture(svc CaptureService, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "capture service unwired", ""))
			return
		}
		id := chi.URLParam(r, "id")
		summary, err := svc.Stop(id)
		if err != nil {
			switch {
			case errors.Is(err, diagnostics.ErrCaptureNotActive):
				problem.Write(w, http.StatusConflict,
					problem.New(problem.TypeConflict, r, "no active capture", ""))
			case errors.Is(err, diagnostics.ErrCaptureNotFound):
				problem.Write(w, http.StatusNotFound,
					problem.New(problem.TypeNotFound, r, "capture id not found", id))
			default:
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "capture stop failed", err)
			}
			return
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   identityFromCtx(r.Context()),
				Action: audit.ActionDiagnosticsCaptureStop,
				Note:   summary.ID,
			})
		}
		JSON(w, http.StatusOK, summary)
	}
}

// ListCaptures lists every known capture (active + archived).
func ListCaptures(svc CaptureService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			JSON(w, http.StatusOK, []diagnostics.Summary{})
			return
		}
		JSON(w, http.StatusOK, svc.List())
	}
}

// GetCapture returns a single capture's status.
func GetCapture(svc CaptureService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "capture service unwired", ""))
			return
		}
		id := chi.URLParam(r, "id")
		summary, err := svc.Get(id)
		if err != nil {
			problem.Write(w, http.StatusNotFound,
				problem.New(problem.TypeNotFound, r, "capture id not found", id))
			return
		}
		JSON(w, http.StatusOK, summary)
	}
}

// DownloadCapture streams the tar.gz archive for a finished capture.
func DownloadCapture(svc CaptureService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "capture service unwired", ""))
			return
		}
		id := chi.URLParam(r, "id")
		data, err := svc.OpenArchive(id)
		if err != nil {
			switch {
			case errors.Is(err, diagnostics.ErrCaptureNotFound):
				problem.Write(w, http.StatusNotFound,
					problem.New(problem.TypeNotFound, r, "capture id not found", id))
			case errors.Is(err, diagnostics.ErrCaptureNotActive):
				problem.Write(w, http.StatusConflict,
					problem.New(problem.TypeConflict, r, "capture still running", ""))
			default:
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "capture archive unavailable", err)
			}
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", ContentDispositionAttachment(id+".tar.gz"))
		// data is a gzip-wrapped tar produced by the diagnostics
		// manager; never reflects user-controlled HTML. The gosec
		// XSS warning is a false positive on a binary download.
		_, _ = w.Write(data) //nolint:gosec // tar.gz binary, not user-controlled HTML
	}
}
