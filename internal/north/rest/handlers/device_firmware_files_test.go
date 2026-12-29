// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

type fakeFirmwareFiles struct {
	err      error
	filename string
	data     string
}

var sthdFile = devicefirmware.File{ID: "313", Name: "HmIP-STHD", Version: "3.2.0", MinSystemVersion: "3.81.5"}

func (f *fakeFirmwareFiles) List(context.Context, string) ([]devicefirmware.File, error) {
	return nil, f.err
}

func (f *fakeFirmwareFiles) Changelog(_ context.Context, central, id string) (string, error) {
	return central + "/" + id, f.err
}

func (f *fakeFirmwareFiles) Upload(_ context.Context, _, filename string, data []byte) (devicefirmware.Stored, error) {
	f.filename, f.data = filename, string(data)
	return devicefirmware.Stored{File: sthdFile}, f.err
}

func (f *fakeFirmwareFiles) Delete(context.Context, string, string) (devicefirmware.Stored, error) {
	return devicefirmware.Stored{File: sthdFile, RefreshFailed: []string{"HmIP-RF"}}, f.err
}

func firmwareFilesRequest(t *testing.T, svc DeviceFirmwareFiles, method, target, field, filename string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	r.Get("/{central}", ListDeviceFirmwareFiles(svc))
	r.Post("/{central}", UploadDeviceFirmwareFile(svc))
	r.Delete("/{central}/{id}", DeleteDeviceFirmwareFile(svc))
	r.Get("/{central}/{id}", GetDeviceFirmwareChangelog(svc))
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if field != "" {
		part, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte("DATA"))
	}
	_ = mw.Close()
	req := httptest.NewRequest(method, target, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestDeviceFirmwareFileAnswers(t *testing.T) {
	t.Parallel()
	const file = `{"id":"313","name":"HmIP-STHD","version":"3.2.0","min_system_version":"3.81.5"}`
	for _, tc := range []struct {
		method, target, field string
		status                int
		want                  string
	}{
		{http.MethodGet, "/ccu", "", http.StatusOK, `{"items":[]}`},
		{http.MethodGet, "/ccu/313", "", http.StatusOK, `{"text":"ccu/313"}`},
		{http.MethodPost, "/ccu", "file", http.StatusCreated, `{"file":` + file + `,"refresh_failed":[]}`},
		{http.MethodDelete, "/ccu/313", "", http.StatusOK, `{"file":` + file + `,"refresh_failed":["HmIP-RF"]}`},
	} {
		rec := firmwareFilesRequest(t, &fakeFirmwareFiles{}, tc.method, tc.target, tc.field, "x.tgz")
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != tc.status || got != tc.want {
			t.Errorf("%s %s = %d %s, want %d %s", tc.method, tc.target, rec.Code, got, tc.status, tc.want)
		}
	}
	if rec := firmwareFilesRequest(t, &fakeFirmwareFiles{}, http.MethodPost, "/ccu", "other", "x.tgz"); rec.Code != http.StatusBadRequest {
		t.Errorf("upload without a file part = %d, want 400", rec.Code)
	}
	if rec := firmwareFilesRequest(t, nil, http.MethodGet, "/ccu", "", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("unwired = %d, want 503", rec.Code)
	}
}

func TestDeviceFirmwareUploadFileName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"HmIP_STHD_update_3_2_0_260422.tgz": "HmIP_STHD_update_3_2_0_260422.tgz",
		`C:\fw\a b.tgz`:                     "a_b.tgz",
		"../../etc/x.tgz":                   "x.tgz",
		"..":                                "firmware.tgz",
		"gerät.tgz":                         "ger_t.tgz",
	} {
		if got := uploadedFirmwareName(in); got != want {
			t.Errorf("uploadedFirmwareName(%q) = %q, want %q", in, got, want)
		}
	}
	svc := &fakeFirmwareFiles{}
	firmwareFilesRequest(t, svc, http.MethodPost, "/ccu", "file", "a b.tgz")
	if svc.filename != "a_b.tgz" || svc.data != "DATA" {
		t.Errorf("service got %q %q", svc.filename, svc.data)
	}
}

func TestDeviceFirmwareFileProblems(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err    error
		status int
		reason string
	}{
		{&devicefirmware.RejectedError{Reason: devicefirmware.ReasonNeedsNewerSystem, MinSystemVersion: "3.90.1"}, 422, "needs_newer_system"},
		{&devicefirmware.RejectedError{Reason: devicefirmware.ReasonTooLarge}, 413, "too_large"},
		{hmerr.ErrUnknownCentral, 404, ""},
		{devicefirmware.ErrNotFound, 404, ""},
		{backends.ErrUnsupported, 422, ""},
		{errors.New("boom"), 502, ""},
	} {
		rec := firmwareFilesRequest(t, &fakeFirmwareFiles{err: tc.err}, http.MethodPost, "/ccu", "file", "x.tgz")
		var p struct {
			Errors []struct{ Field, Reason, Min string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if rec.Code != tc.status {
			t.Errorf("%v = %d, want %d", tc.err, rec.Code, tc.status)
		}
		if tc.reason != "" && (len(p.Errors) != 1 || p.Errors[0].Reason != tc.reason) {
			t.Errorf("%v: errors = %+v, want reason %s", tc.err, p.Errors, tc.reason)
		}
		if tc.reason == "needs_newer_system" && p.Errors[0].Min != "3.90.1" {
			t.Errorf("min = %q, want 3.90.1", p.Errors[0].Min)
		}
	}
}
