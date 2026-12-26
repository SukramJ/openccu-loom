// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
)

// TestUnsupportedActionAnswers422 pins that a system or interface that cannot
// perform an action is told apart from one that failed at it.
func TestUnsupportedActionAnswers422(t *testing.T) {
	t.Parallel()
	unsupported := fmt.Errorf("interface CUxD: %w", backends.ErrUnsupported)
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		params  map[string]string
	}{
		"reboot":       {PostCCUReboot(&fakeCCURebooter{err: unsupported}, nil), map[string]string{"central": "home"}},
		"install mode": {PostDeviceInstallMode(&fakeInstallMode{err: unsupported}), map[string]string{"addr": "DEV001"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
			w := httptest.NewRecorder()
			tc.handler.ServeHTTP(w, req.WithContext(chiContext(req, tc.params)))
			if w.Code != http.StatusUnprocessableEntity {
				t.Errorf("status %d, want 422: %s", w.Code, w.Body)
			}
		})
	}
}

// TestHubReadStatusAcrossCentrals pins the three answers of a read by name on
// a daemon with several centrals: unknown everywhere is 404, and only an
// ambiguous name or an unknown central is the caller's to resolve.
func TestHubReadStatusAcrossCentrals(t *testing.T) {
	t.Parallel()
	alpha, beta := hub.NewHub("alpha"), hub.NewHub("beta")
	for _, h := range []*hub.Hub{alpha, beta} {
		h.PutSysvar(hub.NewSysvar(h.CentralName, "both", "", "LOGIC", nil))
		h.PutProgram(hub.NewProgram(h.CentralName, "both", "both", "", false, nil))
	}
	idx := &multiHubIndex{hubs: []NamedHub{{Central: "alpha", Hub: alpha}, {Central: "beta", Hub: beta}}}
	handlers := map[string]http.HandlerFunc{
		"program": GetProgram(idx), "sysvar": GetSysvar(idx), "sysvar usage": GetSysvarUsage(idx),
	}
	for name, h := range handlers {
		for _, tc := range []struct {
			key, query string
			want       int
		}{
			{"nowhere", "", http.StatusNotFound},
			{"nowhere", "?central=beta", http.StatusNotFound},
			{"both", "", http.StatusBadRequest},
			{"both", "?central=gamma", http.StatusBadRequest},
		} {
			req := httptest.NewRequest(http.MethodGet, "/"+tc.query, http.NoBody)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req.WithContext(chiContext(req, map[string]string{"name": tc.key, "id": tc.key})))
			if w.Code != tc.want {
				t.Errorf("%s %s%s: status %d, want %d: %s", name, tc.key, tc.query, w.Code, tc.want, w.Body)
			}
		}
	}
}

// TestPostSystemFirmwareDownload_EmptyBody_Proceeds pins that the whole body
// is optional, as the API description states.
func TestPostSystemFirmwareDownload_EmptyBody_Proceeds(t *testing.T) {
	t.Parallel()
	svc := &fakeFirmwareDownloader{}
	w := httptest.NewRecorder()
	PostSystemFirmwareDownload(svc, nil).ServeHTTP(w, firmwareDownloadRequest(""))
	if w.Code != http.StatusAccepted || svc.calls != 1 {
		t.Errorf("status %d after %d downloads, want 202 after one: %s", w.Code, svc.calls, w.Body)
	}
}

// silenceOK accepts every silence.
type silenceOK struct{ WarningsPort }

func (silenceOK) SilenceWarning(context.Context, string, string, int) error { return nil }

// TestOversizedBodyAnswers413 pins the size limit on the routes that read
// their body by themselves.
func TestOversizedBodyAnswers413(t *testing.T) {
	t.Parallel()
	pad := strings.Repeat(" ", maxRequestBodyBytes+1)
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	if err := mw.WriteField("cert", strings.Repeat("x", 4*maxCertBytes)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		handler     http.HandlerFunc
		contentType string
		body        string
	}{
		"silence":       {SilenceWarning(silenceOK{}, nil), "application/json", pad + `{"days":1}`},
		"certificate":   {UploadTLSCertificate(&fakeTLSCertService{}, nil), mw.FormDataContentType(), form.String()},
		"config import": {ImportChannelConfig(&stubConfigExportService{}, nil), "application/json", pad + `{}`},
		"system update": {PostSystemUpdateInstall(&testHubIndex{h: hub.NewHub("home")}, nil, nil), "application/json", pad + `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			ctx := chiContext(req, map[string]string{"addr": "DEV001", "no": "1", "id": "w"})
			w := httptest.NewRecorder()
			tc.handler.ServeHTTP(w, req.WithContext(auth.ContextWithIdentity(ctx, auth.Identity{Subject: "ada", Role: auth.RoleAdmin})))
			if w.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("status %d, want 413: %.200s", w.Code, w.Body)
			}
		})
	}
}

// TestListLogLevelsWithoutOverridesIsAnEmptyList pins that a client can
// iterate the overrides of a daemon that has none.
func TestListLogLevelsWithoutOverridesIsAnEmptyList(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	ListLogLevels(&fakeLogLevelsService{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	if !strings.Contains(w.Body.String(), `"overrides":[]`) {
		t.Errorf("body %s, want an empty overrides list", w.Body)
	}
}
