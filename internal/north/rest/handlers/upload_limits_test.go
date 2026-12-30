// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/sync/semaphore"
)

// TestBeginUploadRunsOneAtATimeWithinTheLimit pins the two limits of an upload
// that is held in memory: one at a time, and a limit on the whole body.
func TestBeginUploadRunsOneAtATimeWithinTheLimit(t *testing.T) {
	t.Parallel()
	running := semaphore.NewWeighted(1)
	request := func() *http.Request {
		return httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", 10+multipartOverheadBytes+1)))
	}
	first := request()
	if !beginUpload(httptest.NewRecorder(), first, running, 10) {
		t.Fatal("the first upload is refused")
	}
	rr := httptest.NewRecorder()
	if beginUpload(rr, request(), running, 10) || rr.Code != http.StatusTooManyRequests {
		t.Errorf("a second upload beside the first is answered %d", rr.Code)
	}
	if _, err := io.ReadAll(first.Body); DecodeJSONStatus(err) != http.StatusRequestEntityTooLarge {
		t.Errorf("a body above the limit reads as %v", err)
	}
}

// TestUploadsReadPastOtherPartsOnlyWithinTheLimit pins that a part with
// another name counts, for both uploads, and that the slot is free afterwards.
func TestUploadsReadPastOtherPartsOnlyWithinTheLimit(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		h     http.HandlerFunc
		other int64
	}{
		"firmware": {UploadDeviceFirmwareFile(&fakeFirmwareFiles{}), 70 << 20},
		"backup":   {UploadBackup(&fakeBackupUploader{}, nil), maxUploadedBackupBytes + 2<<20},
	} {
		for range 2 {
			body := io.MultiReader(
				strings.NewReader("--b\r\nContent-Disposition: form-data; name=\"other\"\r\n\r\n"),
				io.LimitReader(zeros{}, tc.other),
				strings.NewReader("\r\n--b--\r\n"))
			req := httptest.NewRequest(http.MethodPost, "/", body)
			req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
			rr := httptest.NewRecorder()
			tc.h(rr, req)
			if rr.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("%s: %d bytes of another part are answered %d: %s", name, tc.other, rr.Code, rr.Body)
			}
		}
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
