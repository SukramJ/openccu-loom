// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestDeviceFirmwareUploadReachesTheCentral drives an upload through the
// running daemon up to the central's own port. The simulated CCU has no
// firmware-file endpoints, so the file is one the port rejects before it
// contacts the CCU: that answer comes from nowhere else. An unwired service
// would answer 503, an unknown central 404.
func TestDeviceFirmwareUploadReachesTheCentral(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{AuthMode: harness.AuthSession})
	rest := h.REST()
	if err := rest.LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	upload := func(central string) (int, string) {
		t.Helper()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		part, err := mw.CreateFormFile("file", "x.tgz")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte("not an archive"))
		_ = mw.Close()
		req, err := rest.NewRequest(http.MethodPost, "/api/v1/device-firmware/"+central, &body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := rest.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if status, body := upload(harness.CentralName); status != http.StatusUnprocessableEntity || !strings.Contains(body, "not_an_archive") {
		t.Errorf("upload = %d %s, want 422 not_an_archive", status, body)
	}
	if status, body := upload("no-such-ccu"); status != http.StatusNotFound {
		t.Errorf("upload to an unknown central = %d %s, want 404", status, body)
	}
}
