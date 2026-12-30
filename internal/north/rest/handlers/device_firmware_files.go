// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"golang.org/x/sync/semaphore"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// DeviceFirmwareFiles manages the device firmware files one CCU stores.
// *adapter.FirmwareFilesDomain satisfies it and records the changes.
type DeviceFirmwareFiles interface {
	List(ctx context.Context, central string) ([]devicefirmware.File, error)
	Changelog(ctx context.Context, central, id string) (string, error)
	Upload(ctx context.Context, central, filename string, data []byte) (devicefirmware.Stored, error)
	Delete(ctx context.Context, central, id string) (devicefirmware.Stored, error)
	Offers(ctx context.Context, central string) ([]devicefirmware.Offer, error)
	Download(ctx context.Context, central, deviceType string) (devicefirmware.Stored, error)
}

// DeviceFirmwareFileEntry is one stored device firmware file.
type DeviceFirmwareFileEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// MinSystemVersion is the oldest CCU firmware the file works with.
	MinSystemVersion string `json:"min_system_version,omitempty"`
}

// DeviceFirmwareFileList is the body of the list route.
type DeviceFirmwareFileList struct {
	Items []DeviceFirmwareFileEntry `json:"items"`
}

// DeviceFirmwareFileChange is the answer to an upload or a deletion.
type DeviceFirmwareFileChange struct {
	File DeviceFirmwareFileEntry `json:"file"`
	// RefreshFailed names the interfaces that did not read the stored files
	// again; they take the change up at their next start.
	RefreshFailed []string `json:"refresh_failed"`
}

// DeviceFirmwareChangelog is the changelog of one stored file.
type DeviceFirmwareChangelog struct {
	// Text is plain text; empty when the file has no readable changelog.
	Text string `json:"text"`
}

// DeviceFirmwareOffer is a firmware eQ-3 publishes that is newer than what
// devices of the central run.
type DeviceFirmwareOffer struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// InstalledVersion is the oldest firmware among the devices it is for.
	InstalledVersion string `json:"installed_version"`
	DeviceCount      int    `json:"device_count"`
	// Stored reports that the CCU already stores this version.
	Stored bool `json:"stored"`
}

// DeviceFirmwareOfferList is the body of the offers route.
type DeviceFirmwareOfferList struct {
	Items []DeviceFirmwareOffer `json:"items"`
}

// DownloadDeviceFirmwareFileRequest names the offer to fetch.
type DownloadDeviceFirmwareFileRequest struct {
	Name string `json:"name"`
}

func firmwareFileEntry(f devicefirmware.File) DeviceFirmwareFileEntry {
	return DeviceFirmwareFileEntry{ID: f.ID, Name: f.Name, Version: f.Version, MinSystemVersion: f.MinSystemVersion}
}

func firmwareFileChange(s devicefirmware.Stored) DeviceFirmwareFileChange {
	failed := s.RefreshFailed
	if failed == nil {
		failed = []string{}
	}
	return DeviceFirmwareFileChange{File: firmwareFileEntry(s.File), RefreshFailed: failed}
}

// ListDeviceFirmwareFiles serves GET /device-firmware/{central}.
func ListDeviceFirmwareFiles(svc DeviceFirmwareFiles) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if firmwareFilesUnwired(w, r, svc) {
			return
		}
		files, err := svc.List(r.Context(), chi.URLParam(r, "central"))
		if err != nil {
			writeFirmwareFileError(w, r, err)
			return
		}
		out := DeviceFirmwareFileList{Items: make([]DeviceFirmwareFileEntry, 0, len(files))}
		for _, f := range files {
			out.Items = append(out.Items, firmwareFileEntry(f))
		}
		JSON(w, http.StatusOK, out)
	}
}

// GetDeviceFirmwareChangelog serves
// GET /device-firmware/{central}/{id}/changelog.
func GetDeviceFirmwareChangelog(svc DeviceFirmwareFiles) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if firmwareFilesUnwired(w, r, svc) {
			return
		}
		text, err := svc.Changelog(r.Context(), chi.URLParam(r, "central"), chi.URLParam(r, "id"))
		if err != nil {
			writeFirmwareFileError(w, r, err)
			return
		}
		JSON(w, http.StatusOK, DeviceFirmwareChangelog{Text: text})
	}
}

// UploadDeviceFirmwareFile serves POST /device-firmware/{central}:
// a multipart form whose `file` part is the .tgz as eQ-3 publishes it.
func UploadDeviceFirmwareFile(svc DeviceFirmwareFiles) http.HandlerFunc {
	running := semaphore.NewWeighted(1)
	return func(w http.ResponseWriter, r *http.Request) {
		if firmwareFilesUnwired(w, r, svc) {
			return
		}
		if !beginUpload(w, r, running, devicefirmware.MaxBytes) {
			return
		}
		defer running.Release(1)
		name, data, ok := readFirmwareUpload(w, r)
		if !ok {
			return
		}
		out, err := svc.Upload(r.Context(), chi.URLParam(r, "central"), name, data)
		if err != nil {
			writeFirmwareFileError(w, r, err)
			return
		}
		JSON(w, http.StatusCreated, firmwareFileChange(out))
	}
}

// ListDeviceFirmwareOffers serves
// GET /device-firmware/{central}/downloads. It asks eQ-3's server.
func ListDeviceFirmwareOffers(svc DeviceFirmwareFiles) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if firmwareFilesUnwired(w, r, svc) {
			return
		}
		offers, err := svc.Offers(r.Context(), chi.URLParam(r, "central"))
		if err != nil {
			writeFirmwareFileError(w, r, err)
			return
		}
		out := DeviceFirmwareOfferList{Items: make([]DeviceFirmwareOffer, 0, len(offers))}
		for _, o := range offers {
			out.Items = append(out.Items, DeviceFirmwareOffer{
				Name: o.Type, Version: o.Version, InstalledVersion: o.Installed, DeviceCount: o.Devices, Stored: o.Stored,
			})
		}
		JSON(w, http.StatusOK, out)
	}
}

// DownloadDeviceFirmwareFile serves
// POST /device-firmware/{central}/downloads: the daemon fetches the file from
// eQ-3 and stores it like an uploaded one.
func DownloadDeviceFirmwareFile(svc DeviceFirmwareFiles) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if firmwareFilesUnwired(w, r, svc) {
			return
		}
		var req DownloadDeviceFirmwareFileRequest
		if err := DecodeJSON(r, &req); err != nil {
			problem.Write(w, DecodeJSONStatus(err), problem.New(problem.TypeBadRequest, r, "Invalid request body", err.Error()))
			return
		}
		out, err := svc.Download(r.Context(), chi.URLParam(r, "central"), req.Name)
		if err != nil {
			writeFirmwareFileError(w, r, err)
			return
		}
		JSON(w, http.StatusCreated, firmwareFileChange(out))
	}
}

// DeleteDeviceFirmwareFile serves
// DELETE /device-firmware/{central}/{id}.
func DeleteDeviceFirmwareFile(svc DeviceFirmwareFiles) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if firmwareFilesUnwired(w, r, svc) {
			return
		}
		out, err := svc.Delete(r.Context(), chi.URLParam(r, "central"), chi.URLParam(r, "id"))
		if err != nil {
			writeFirmwareFileError(w, r, err)
			return
		}
		JSON(w, http.StatusOK, firmwareFileChange(out))
	}
}

func firmwareFilesUnwired(w http.ResponseWriter, r *http.Request, svc DeviceFirmwareFiles) bool {
	if svc != nil {
		return false
	}
	problem.Write(w, http.StatusServiceUnavailable,
		problem.New(problem.TypeServiceUnready, r, "Device firmware files unwired", ""))
	return true
}

// readFirmwareUpload returns the `file` part and its name. One byte more than
// the limit is read, so [devicefirmware.Inspect] sees that it is too large.
func readFirmwareUpload(w http.ResponseWriter, r *http.Request) (name string, data []byte, ok bool) {
	bad := func(title string, err error) (string, []byte, bool) {
		problem.Write(w, DecodeJSONStatus(err), problem.New(problem.TypeBadRequest, r, title, err.Error()))
		return "", nil, false
	}
	reader, err := r.MultipartReader()
	if err != nil {
		return bad("Expected multipart/form-data", err)
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return bad("Missing file part", errors.New("a `file` part carrying the firmware file is required"))
		}
		if err != nil {
			return bad("Malformed multipart body", err)
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		data, err = io.ReadAll(io.LimitReader(part, devicefirmware.MaxBytes+1))
		_ = part.Close()
		if err != nil {
			return bad("Upload failed", err)
		}
		return devicefirmware.SafeFilename(part.FileName()), data, true
	}
}

func writeFirmwareFileError(w http.ResponseWriter, r *http.Request, err error) {
	if problem.WriteFeatureUnavailable(w, r, err) {
		return
	}
	if rejected, ok := errors.AsType[*devicefirmware.RejectedError](err); ok {
		status := http.StatusUnprocessableEntity
		if rejected.Reason == devicefirmware.ReasonTooLarge {
			status = http.StatusRequestEntityTooLarge
		}
		p := problem.New(problem.TypeValidation, r, "Device firmware file rejected", rejected.Detail)
		field := problem.FieldError{Field: "file", Reason: string(rejected.Reason)}
		if rejected.MinSystemVersion != "" {
			field.Min = rejected.MinSystemVersion
		}
		p.Errors = []problem.FieldError{field}
		problem.Write(w, status, p)
		return
	}
	switch {
	case errors.Is(err, devicefirmware.ErrSourceUnavailable):
		p := problem.New(problem.TypeUpstreamUnavailable, r, "The eQ-3 firmware server is not available", "")
		p.Errors = []problem.FieldError{{Field: "source", Reason: "source_unavailable"}}
		// The cause stays out of the body, as in [writeServerError].
		slog.Default().WarnContext(r.Context(), "device_firmware.source", "error", err)
		problem.Write(w, http.StatusBadGateway, p)
	case errors.Is(err, hmerr.ErrUnknownCentral):
		problem.Write(w, http.StatusNotFound,
			problem.New(problem.TypeNotFound, r, "Unknown central", chi.URLParam(r, "central")))
	case errors.Is(err, devicefirmware.ErrNotFound):
		problem.Write(w, http.StatusNotFound,
			problem.New(problem.TypeNotFound, r, "Device firmware file not found", chi.URLParam(r, "id")))
	case errors.Is(err, backends.ErrUnsupported):
		problem.Write(w, http.StatusUnprocessableEntity,
			problem.New(problem.TypeUnsupported, r, "Device firmware files not available on this central", ""))
	default:
		writeServerError(w, r, http.StatusBadGateway, problem.TypeUpstreamUnavailable, "Device firmware file operation failed", err)
	}
}
