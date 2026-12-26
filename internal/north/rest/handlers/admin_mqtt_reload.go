// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// MQTTReloadService is the DI surface for POST /api/v1/admin/mqtt/reload.
// The daemon binds this to an adapter that reads the current config
// snapshot and calls mqttSupervisor.Swap. The router does not mount the
// route for a nil service.
type MQTTReloadService interface {
	// Reload rebuilds the MQTT stack from the current config. Returns the
	// wall-clock duration of the rebuild on success or an error when the
	// new stack failed to connect. The previous stack then keeps running,
	// unless old and new share a non-empty client_id: it had to stop
	// first, and no stack is left.
	Reload(ctx context.Context) (took time.Duration, err error)
}

// MQTTReloadResponse is the JSON body returned on success.
type MQTTReloadResponse struct {
	Reloaded bool  `json:"reloaded"`
	TookMS   int64 `json:"took_ms"`
}

// MQTTReload handles POST /admin/mqtt/reload. Rebuilds the MQTT stack from
// the live config. Returns 503 when the rebuild fails, 200 with a small
// JSON body on success. No request body is required, and every call
// reconnects.
func MQTTReload(svc MQTTReloadService, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		took, err := svc.Reload(r.Context())
		if err != nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeInternal, r, "MQTT reload failed", err.Error()))
			return
		}
		actor := identityFromCtx(r.Context())
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   actor,
				Action: audit.ActionConfigSectionUpdate,
				Note:   "mqtt.reload",
			})
		}
		JSON(w, http.StatusOK, MQTTReloadResponse{
			Reloaded: true,
			TookMS:   took.Milliseconds(),
		})
	}
}
