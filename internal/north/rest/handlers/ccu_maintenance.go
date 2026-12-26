// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// CCURebootPort reboots one CCU host addressed by central name.
// *adapter.CCUMaintenanceDomain satisfies it; the call goes to the central's
// power control: the reboot_ccu ReGa script on a CCU, the box's system API on
// openccu-lite.
type CCURebootPort interface {
	RebootCCU(ctx context.Context, central string) error
}

// PostCCUReboot reboots the named CCU. The router gates it on the admin
// role. It reboots the CCU hardware — not the OpenCCU-Loom daemon (that is
// POST /system/restart). The southbound connection to the central drops for
// the reboot and recovers automatically via the readiness gate.
//
// Responses: 202 once the reboot was triggered, 400 on a missing central, 404
// when the central is unknown, 422 when the system cannot be rebooted this
// way, 502 when the call failed, 503 when the service is unwired. A triggered
// reboot is audited.
func PostCCUReboot(svc CCURebootPort, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "CCU maintenance unwired", ""))
			return
		}
		centralName := chi.URLParam(r, "central")
		if centralName == "" {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Missing central", "central path parameter is required"))
			return
		}
		if err := svc.RebootCCU(r.Context(), centralName); err != nil {
			if errors.Is(err, hmerr.ErrUnknownCentral) {
				problem.Write(w, http.StatusNotFound,
					problem.New(problem.TypeNotFound, r, "Unknown central", centralName))
				return
			}
			if problem.WriteFeatureUnavailable(w, r, err) {
				return
			}
			if errors.Is(err, backends.ErrUnsupported) {
				problem.Write(w, http.StatusUnprocessableEntity,
					problem.New(problem.TypeValidation, r, "Reboot not supported by this system", err.Error()))
				return
			}
			writeServerError(w, r, http.StatusBadGateway, problem.TypeUpstreamUnavailable, "CCU reboot failed", err)
			return
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   identityFromCtx(r.Context()),
				Action: audit.ActionSystemCCUReboot,
				Note:   centralName,
			})
		}
		w.WriteHeader(http.StatusAccepted)
	}
}

// CCUHostActionPort drives a CCU host's power state or boot mode.
// *adapter.CCUMaintenanceDomain satisfies it.
type CCUHostActionPort interface {
	PoweroffCCU(ctx context.Context, central string) error
	EnterSafeMode(ctx context.Context, central string) error
	EnterRecoveryMode(ctx context.Context, central string) error
}

// ccuHostAction names one host action for the shared handler below.
type ccuHostAction struct {
	run    func(svc CCUHostActionPort, ctx context.Context, central string) error
	audit  audit.Action
	failed string
}

var (
	ccuActionPoweroff = ccuHostAction{
		run:    func(svc CCUHostActionPort, ctx context.Context, c string) error { return svc.PoweroffCCU(ctx, c) },
		audit:  audit.ActionSystemCCUPoweroff,
		failed: "CCU poweroff failed",
	}
	ccuActionSafeMode = ccuHostAction{
		run:    func(svc CCUHostActionPort, ctx context.Context, c string) error { return svc.EnterSafeMode(ctx, c) },
		audit:  audit.ActionSystemCCUSafeMode,
		failed: "CCU safe-mode entry failed",
	}
	ccuActionRecoveryMode = ccuHostAction{
		run:    func(svc CCUHostActionPort, ctx context.Context, c string) error { return svc.EnterRecoveryMode(ctx, c) },
		audit:  audit.ActionSystemCCURecoveryMode,
		failed: "CCU recovery-mode entry failed",
	}
)

// ccuHostActionHandler is the shared body of the three host actions: they
// differ only in which call they make and what they audit, so the status
// ladder lives in one place instead of being copied three times.
//
// Responses: 202 once triggered, 400 on a missing central, 404 when the
// central is unknown, 422 when the backend cannot host the action (CUxD,
// Homegear, or a firmware without the method), 502 on a CCU-side failure,
// 503 when unwired.
func ccuHostActionHandler(svc CCUHostActionPort, rec audit.Recorder, act ccuHostAction) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "CCU maintenance unwired", ""))
			return
		}
		centralName := chi.URLParam(r, "central")
		if centralName == "" {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Missing central", "central path parameter is required"))
			return
		}
		if err := act.run(svc, r.Context(), centralName); err != nil {
			if problem.WriteFeatureUnavailable(w, r, err) {
				return
			}
			switch {
			case errors.Is(err, hmerr.ErrUnknownCentral):
				problem.Write(w, http.StatusNotFound,
					problem.New(problem.TypeNotFound, r, "Unknown central", centralName))
			case errors.Is(err, backends.ErrUnsupported):
				problem.Write(w, http.StatusUnprocessableEntity,
					problem.New(problem.TypeValidation, r, "Action not supported by this central", err.Error()))
			default:
				writeServerError(w, r, http.StatusBadGateway, problem.TypeUpstreamUnavailable, act.failed, err)
			}
			return
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   identityFromCtx(r.Context()),
				Action: act.audit,
				Note:   centralName,
			})
		}
		w.WriteHeader(http.StatusAccepted)
	}
}

// PostCCUPoweroff shuts the named CCU down. Nothing brings it back: the
// central stays in the readiness gate until it is powered on again.
func PostCCUPoweroff(svc CCUHostActionPort, rec audit.Recorder) http.HandlerFunc {
	return ccuHostActionHandler(svc, rec, ccuActionPoweroff)
}

// PostCCUSafeMode restarts the named CCU into safe mode, where the ReGa
// logic layer stays down so a broken configuration can be repaired.
func PostCCUSafeMode(svc CCUHostActionPort, rec audit.Recorder) http.HandlerFunc {
	return ccuHostActionHandler(svc, rec, ccuActionSafeMode)
}

// PostCCURecoveryMode restarts the named CCU into its recovery system.
// The OpenCCU firmware and openccu-lite have one; a stock CCU3 has no such
// method and the resulting error is propagated rather than swallowed.
func PostCCURecoveryMode(svc CCUHostActionPort, rec audit.Recorder) http.HandlerFunc {
	return ccuHostActionHandler(svc, rec, ccuActionRecoveryMode)
}

// CCUPositionPort writes the astro reference position of one CCU host
// addressed by central name. *adapter.CCUMaintenanceDomain satisfies it.
type CCUPositionPort interface {
	SetCCUPosition(ctx context.Context, central string, longitude, latitude float64) error
}

// ccuPositionRequest is the PUT body. Both coordinates are required:
// writing only one would leave the CCU with a position that is half old
// and half new, which is worse than rejecting the request.
type ccuPositionRequest struct {
	Longitude *float64 `json:"longitude"`
	Latitude  *float64 `json:"latitude"`
}

// PutCCUPosition sets the named CCU's astro reference position. The router
// gates it on the admin role. Every sunrise/sunset time the CCU computes
// derives from this position, so it is a system-wide setting rather than a
// display preference.
//
// Responses: 204 on success, 400 on a missing central or malformed body,
// 422 when a coordinate is out of range or the backend has no ReGa path,
// 404 when the central is unknown, 502 when the CCU-side call failed, 503
// when the service is unwired.
func PutCCUPosition(svc CCUPositionPort, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "CCU maintenance unwired", ""))
			return
		}
		centralName := chi.URLParam(r, "central")
		if centralName == "" {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Missing central", "central path parameter is required"))
			return
		}
		// The same 1 MiB ceiling DecodeJSON applies, capped here rather
		// than through that helper because this route accepts unknown
		// members. The OpenAPI validator caps the body too, but it is not
		// mounted when `openapi_validate` is off or the spec file is
		// unresolvable, and an unbounded decode is then a heap the caller
		// chooses.
		var req ccuPositionRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)).Decode(&req); err != nil {
			problem.Write(w, DecodeJSONStatus(err),
				problem.New(problem.TypeBadRequest, r, "Invalid JSON body", err.Error()))
			return
		}
		if req.Longitude == nil || req.Latitude == nil {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Missing coordinate",
					"longitude and latitude are both required"))
			return
		}
		if err := svc.SetCCUPosition(r.Context(), centralName, *req.Longitude, *req.Latitude); err != nil {
			if problem.WriteFeatureUnavailable(w, r, err) {
				return
			}
			switch {
			case errors.Is(err, hmerr.ErrUnknownCentral):
				problem.Write(w, http.StatusNotFound,
					problem.New(problem.TypeNotFound, r, "Unknown central", centralName))
			case errors.Is(err, hmerr.ErrValidation), errors.Is(err, backends.ErrUnsupported):
				problem.Write(w, http.StatusUnprocessableEntity,
					problem.New(problem.TypeValidation, r, "Position rejected", err.Error()))
			default:
				writeServerError(w, r, http.StatusBadGateway, problem.TypeUpstreamUnavailable, "CCU position write failed", err)
			}
			return
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   identityFromCtx(r.Context()),
				Action: audit.ActionSystemCCUPosition,
				Note:   centralName,
			})
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// FirmwareDownloadPort tells a CCU to fetch the newest firmware for itself
// and stage it for a later install. *adapter.CCUMaintenanceDomain satisfies
// it; the call goes to the central's firmware downloader: JSON-RPC on a CCU,
// the box's system API on openccu-lite.
type FirmwareDownloadPort interface {
	DownloadFirmware(ctx context.Context, central string) error
}

// FirmwareDownloadRequest is the body of `POST /system/firmware/download`.
type FirmwareDownloadRequest struct {
	// URL is accepted and ignored. The CCU has no call that downloads a
	// caller-supplied image: it resolves the download from its own version
	// and board serial. The field stays in the schema so clients written
	// against the earlier contract keep working rather than failing
	// validation on a field the daemon no longer needs.
	URL string `json:"url,omitempty"`
	// Central selects the target CCU; optional for single-CCU deployments.
	Central string `json:"central,omitempty"`
}

// PostSystemFirmwareDownload asks the named CCU to download the newest
// firmware for itself and stage it for a later install (which
// `POST /system/firmware/update` performs). The router gates it on the
// admin role.
//
// The body is optional with a single CCU. See [FirmwareDownloadRequest.URL]
// for why a supplied URL is ignored rather than rejected.
//
// Responses: 202 once the download was triggered, 400 on a malformed
// body, 404 when the central is unknown, 409 when the system is already
// running a system update, 422 when the backend is not a CCU
// (CUxD, Homegear), 502 when the CCU-side call failed — including the
// CCU's own report that it could not fetch an image — and 503 when the
// service is unwired.
func PostSystemFirmwareDownload(svc FirmwareDownloadPort, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "Firmware download unwired", ""))
			return
		}
		var req FirmwareDownloadRequest
		if err := decodeOptionalJSON(r, &req); err != nil {
			problem.Write(w, DecodeJSONStatus(err),
				problem.New(problem.TypeBadRequest, r, "Invalid JSON", err.Error()))
			return
		}
		if err := svc.DownloadFirmware(r.Context(), req.Central); err != nil {
			if problem.WriteFeatureUnavailable(w, r, err) {
				return
			}
			switch {
			case errors.Is(err, hmerr.ErrUnknownCentral):
				problem.Write(w, http.StatusNotFound,
					problem.New(problem.TypeNotFound, r, "Unknown central", req.Central))
			case errors.Is(err, backends.ErrUnsupported):
				problem.Write(w, http.StatusUnprocessableEntity,
					problem.New(problem.TypeValidation, r, "Firmware download not supported by this backend", ""))
			case errors.Is(err, hmerr.ErrBusy):
				problem.Write(w, http.StatusConflict,
					problem.New(problem.TypeConflict, r, "A system update is already running", err.Error()))
			default:
				writeServerError(w, r, http.StatusBadGateway, problem.TypeUpstreamUnavailable, "Firmware download failed", err)
			}
			return
		}
		if rec != nil {
			// The note carries the central, not the request's url field:
			// the url is ignored, and recording it would make the audit
			// trail claim an image was fetched that never was.
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   identityFromCtx(r.Context()),
				Action: audit.ActionSystemFirmwareDownload,
				Note:   req.Central,
			})
		}
		w.WriteHeader(http.StatusAccepted)
	}
}
