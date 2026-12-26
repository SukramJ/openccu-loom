// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// DeviceInstallModePort opens a pairing window for one device instead of the
// whole radio. *adapter.DeviceAdminDomain satisfies it; the call resolves the
// owning backend by address and issues the CCU's setInstallMode with the
// device address bound. The address has to belong to a device the daemon
// already models, since that is what names the backend.
type DeviceInstallModePort interface {
	SetInstallMode(ctx context.Context, address string, durationSecs int) error
}

// deviceInstallModeRequest is the body of POST /devices/{addr}/install-mode.
type deviceInstallModeRequest struct {
	// Seconds is the pairing window length; defaults to 60 when <= 0.
	Seconds int `json:"seconds,omitempty"`
}

// PostDeviceInstallMode opens a targeted pairing window for one device.
// This is the REST counterpart of the WS `device.install_mode` command.
func PostDeviceInstallMode(svc DeviceInstallModePort, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "device install-mode unwired", ""))
			return
		}
		addr := chi.URLParam(r, "addr")
		if addr == "" {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Missing address", "addr path parameter is required"))
			return
		}
		// The body is optional: an empty request stream decodes to io.EOF
		// and means "use the default window".
		var body deviceInstallModeRequest
		if err := DecodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			problem.Write(w, DecodeJSONStatus(err),
				problem.New(problem.TypeValidation, r, "Invalid request body", err.Error()))
			return
		}
		seconds := body.Seconds
		if seconds <= 0 {
			seconds = 60
		}
		if err := svc.SetInstallMode(r.Context(), addr, seconds); err != nil {
			if problem.WriteFeatureUnavailable(w, r, err) {
				return
			}
			if errors.Is(err, backends.ErrUnsupported) {
				problem.Write(w, http.StatusUnprocessableEntity,
					problem.New(problem.TypeValidation, r, "Install mode not supported on this interface", err.Error()))
				return
			}
			writeServerError(w, r, http.StatusBadGateway, problem.TypeUpstreamUnavailable, "Install mode write failed", err)
			return
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:          identityFromCtx(r.Context()),
				Action:        audit.ActionDeviceInstallMode,
				DeviceAddress: addr,
				Note:          "targeted pairing window",
			})
		}
		w.WriteHeader(http.StatusAccepted)
	}
}
