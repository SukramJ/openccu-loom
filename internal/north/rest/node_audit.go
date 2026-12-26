// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"net/http"

	"github.com/SukramJ/openccu-loom/internal/audit"
)

// nodeAuditRoute is the audit entry of one of the node's write routes.
type nodeAuditRoute struct {
	action audit.Action
	note   string
}

// nodeAuditRoutes are the write routes of the node page family whose change
// nothing behind the handler can record with its author: go-fabric-ui
// answers them itself and hands no request on. The routes that are missing
// here are recorded where they take effect: the exposure in its provider,
// the re-assembly in its hook, a removed controller in the node's event.
//
// A factory reset leaves this entry beside one revocation per controller
// that was paired. Without a paired controller it is the only one.
var nodeAuditRoutes = map[string]nodeAuditRoute{
	"/api/v1/node/pairing/window":            {audit.ActionMatterShare, "pairing window opened"},
	"/api/v1/node/pairing/window/close":      {audit.ActionMatterShare, "pairing window closed"},
	"/api/v1/node/maintenance/factory-reset": {audit.ActionMatterFactoryReset, ""},
	"/api/v1/node/maintenance/erase":         {audit.ActionMatterErase, ""},
	"/api/v1/node/diagnostic-reports":        {audit.ActionDiagnosticReport, "matter"},
}

// auditNodeWrites records the writes of [nodeAuditRoutes] that next
// answered with success.
func auditNodeWrites(rec audit.Recorder, next http.Handler) http.Handler {
	if rec == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := nodeAuditRoutes[r.URL.Path]
		if !ok || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		sw := &nodeStatusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if sw.status < http.StatusOK || sw.status >= http.StatusMultipleChoices {
			return
		}
		audit.RecordFrom(r.Context(), rec, audit.Entry{
			Action: route.action, Note: audit.SourceNote(r.Context(), route.note),
		})
	})
}

// nodeStatusWriter keeps the status next answered with.
type nodeStatusWriter struct {
	http.ResponseWriter
	status int
}

// WriteHeader implements [http.ResponseWriter].
func (w *nodeStatusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap serves [http.ResponseController].
func (w *nodeStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
