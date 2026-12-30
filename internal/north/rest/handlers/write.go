// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package handlers is the per-resource REST handler set. Each
// handler file declares a narrow facade interface for the domain it
// touches; the router wires the concrete central/hub/device
// objects on startup.
package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"

	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// maxRequestBodyBytes is the ceiling applied to every JSON request
// body by [DecodeJSON]. 1 MiB covers all legitimate operator
// payloads; exceeding it causes [DecodeJSON] to return a
// *http.MaxBytesError that callers surface as a 413 problem
// ([DecodeJSONStatus]) rather than allocating unbounded heap.
const maxRequestBodyBytes = 1 << 20 // 1 MiB

// IsBodyTooLargeError reports whether err was produced by
// http.MaxBytesReader when the body exceeded [maxRequestBodyBytes].
// Handlers that want to return 413 instead of the generic 400 can
// check with this predicate before calling problem.Write.
func IsBodyTooLargeError(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// DecodeJSONStatus maps a [DecodeJSON] error to the HTTP status a
// handler should report: 413 when the body exceeded
// [maxRequestBodyBytes] ([IsBodyTooLargeError]), 400 for every other
// decode failure (malformed JSON, unknown field, validation-only nil
// error). Handlers pass this instead of a hard-coded
// http.StatusBadRequest so an oversized payload is reported as a
// memory-safety rejection rather than a generic client error.
func DecodeJSONStatus(err error) int {
	if IsBodyTooLargeError(err) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// writeServerError logs the real failure via slog.Default() (never
// surfaced to the caller) and writes a problem+json body carrying
// only the static title as detail. Every 5xx problem response must go
// through this helper instead of embedding err.Error() directly:
// driver-specific SQL text, filesystem paths, and internal stack
// context are operator-only diagnostics, not something an
// unauthenticated or lower-privileged caller should see. 4xx
// validation failures are unaffected — those details stay put.
func writeServerError(w http.ResponseWriter, r *http.Request, status int, pType problem.Type, title string, err error) {
	// A refusal naming a missing feature is the caller's answer, not a
	// server fault: 422 with the feature, whatever status the call site
	// would have used for an unexpected error.
	if problem.WriteFeatureUnavailable(w, r, err) {
		return
	}
	// A device no central's model holds never reached the CCU: the caller
	// named an address that is gone (or never existed), which is its own
	// answer and not a server fault. The detail is the caller's own input
	// plus the sentinel text, the same shape as the "Channel not found"
	// answer of the assignment handlers.
	if errors.Is(err, interfaces.ErrDeviceNotFound) {
		problem.Write(w, http.StatusNotFound, problem.New(problem.TypeNotFound, r, "Device not found", err.Error()))
		return
	}
	// A newer write to the same parameter went out instead of this one: the
	// CCU has the newer value and is not at fault.
	if errors.Is(err, hmerr.ErrSuperseded) {
		problem.Write(w, http.StatusConflict,
			problem.New(problem.TypeConflict, r, "Superseded by a newer write", ""))
		return
	}
	// A string the CCU transports cannot carry is refused before any RPC is
	// issued: the caller's payload, not an upstream failure. The detail is
	// the sentinel text alone, because the wrapped error names the backend
	// host.
	if errors.Is(err, hmerr.ErrUnencodableString) {
		detail := hmerr.ErrUnencodableString
		if errors.Is(err, hmerr.ErrScriptText) {
			detail = hmerr.ErrScriptText
		}
		problem.Write(w, http.StatusBadRequest,
			problem.New(problem.TypeValidation, r, "Unencodable string", detail.Error()))
		return
	}
	// The raw error stays out of the response body by design (see
	// TestWriteServerErrorOmitsRawErrorFromBody — driver/path-carrying
	// error strings must never reach a caller); operators read the full
	// reason from the log viewer, which renders error attrs verbatim.
	slog.Default().ErrorContext(r.Context(), title, "error", err, "method", r.Method, "path", r.URL.Path)
	problem.Write(w, status, problem.New(pType, r, title, ""))
}

// ContentDispositionAttachment builds a `Content-Disposition:
// attachment; filename=...` header value for filename via
// [mime.FormatMediaType]. Handlers that stream a download must use
// this instead of hand-splicing the filename into the header string:
// an unescaped quote or semicolon in filename (backup/capture ids and
// device models ultimately trace back to CCU- or caller-influenced
// data) would let the value break out of the filename parameter and
// inject additional Content-Disposition directives.
func ContentDispositionAttachment(filename string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": filename})
}

// JSON renders v as JSON with an explicit status code.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// DecodeJSON parses the request body into v, returning an error when
// the payload is malformed or exceeds [maxRequestBodyBytes].
// Caller is responsible for calling `r.Body.Close()` via the
// framework; this helper only reads.
//
// Oversized bodies return *http.MaxBytesError; use [IsBodyTooLargeError]
// to detect that case and emit a 413 response.
func DecodeJSON(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
