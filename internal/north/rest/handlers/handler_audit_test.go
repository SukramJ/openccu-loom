// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
)

type auditWarnings struct{ silenceOK }

// UnsilenceWarning knows the silence of w1 and no other.
func (auditWarnings) UnsilenceWarning(_ context.Context, _, id string) (bool, error) {
	return id == "w1", nil
}

// TestHandlerWritesAreRecorded covers the changes whose only place is their
// handler: one entry each, by the account that asked.
func TestHandlerWritesAreRecorded(t *testing.T) {
	t.Parallel()
	buffers := func() (*audit.Buffer, *DiscoveryDeps, *EditSessions) {
		buf := audit.NewBuffer(4)
		locks := NewEditSessions()
		if _, ok := locks.Open("paramset:DEV:1", "bert"); !ok {
			t.Fatal("the lock is taken")
		}
		return buf, &DiscoveryDeps{Ignore: newFakeIgnoreStore(), Audit: buf}, locks
	}
	for _, tc := range []struct {
		name   string
		params map[string]string
		body   string
		call   func(*audit.Buffer, *DiscoveryDeps, *EditSessions) http.HandlerFunc
		action audit.Action
		note   string
	}{
		{
			"silence",
			map[string]string{"id": "w1"},
			`{"days":7}`,
			func(b *audit.Buffer, _ *DiscoveryDeps, _ *EditSessions) http.HandlerFunc {
				return SilenceWarning(auditWarnings{}, b)
			}, audit.ActionWarningSilence, "id=w1 days=7",
		},
		{
			"unsilence",
			map[string]string{"id": "w1"},
			"",
			func(b *audit.Buffer, _ *DiscoveryDeps, _ *EditSessions) http.HandlerFunc {
				return UnsilenceWarning(auditWarnings{}, b)
			}, audit.ActionWarningSilence, "id=w1 lifted",
		},
		{
			"take-over", nil, `{"key":"paramset:DEV:1"}`,
			func(b *audit.Buffer, _ *DiscoveryDeps, s *EditSessions) http.HandlerFunc {
				return ForceCloseEditSession(s, b)
			}, audit.ActionEditSessionTakeOver, "key=paramset:DEV:1",
		},
		{
			"ignore",
			map[string]string{"serial": "S1"},
			"",
			func(_ *audit.Buffer, d *DiscoveryDeps, _ *EditSessions) http.HandlerFunc {
				return IgnoreDiscoveredCCU(d)
			}, audit.ActionDiscoveryIgnore, "serial=S1 ignored",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			buf, disc, locks := buffers()
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			ctx := auth.ContextWithIdentity(req.Context(), auth.Identity{Subject: "anna", Role: auth.RoleAdmin})
			req = req.WithContext(ctx)
			req = req.WithContext(chiContext(req, tc.params))
			w := httptest.NewRecorder()
			tc.call(buf, disc, locks)(w, req)
			if w.Code != http.StatusNoContent {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			rows := buf.List(4)
			if len(rows) != 1 || rows[0].Action != tc.action || rows[0].Note != tc.note || rows[0].User != "anna" {
				t.Errorf("entries = %+v, want one %s %q by anna", rows, tc.action, tc.note)
			}
		})
	}
}

// TestTakingOverNoSessionIsNotRecorded holds the control: nobody lost a lock.
func TestTakingOverNoSessionIsNotRecorded(t *testing.T) {
	t.Parallel()
	buf := audit.NewBuffer(4)
	ForceCloseEditSession(NewEditSessions(), buf)(httptest.NewRecorder(),
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"key":"nobody"}`)))
	if rows := buf.List(4); len(rows) != 0 {
		t.Errorf("recorded: %+v", rows)
	}
}

// TestLiftingNoSilenceIsNotRecorded lifts a silence that was never set: the id
// is whatever the caller sent, and nothing changed.
func TestLiftingNoSilenceIsNotRecorded(t *testing.T) {
	t.Parallel()
	buf := audit.NewBuffer(4)
	req := httptest.NewRequest(http.MethodDelete, "/", http.NoBody)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{Subject: "anna", Role: auth.RoleViewer}))
	req = req.WithContext(chiContext(req, map[string]string{"id": "any text"}))
	w := httptest.NewRecorder()
	UnsilenceWarning(auditWarnings{}, buf)(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if rows := buf.List(4); len(rows) != 0 {
		t.Errorf("recorded: %+v", rows)
	}
}

// TestSetupIsRecordedWithoutItsSecrets finishes the first setup with every
// secret it can carry and looks for each of them in the entry.
func TestSetupIsRecordedWithoutItsSecrets(t *testing.T) {
	svc := newFullSetupService(t)
	buf := audit.NewBuffer(4)
	svc.Audit = buf
	const body = `{
		"admin":  {"username":"admin","password":"secret-admin"},
		"locale": {"locale":"en","theme":"dark"},
		"ccu":    {"name":"ccu1","host":"192.168.1.1","username":"u","password":"secret-ccu","interfaces":["HmIP-RF"]},
		"mqtt":   {"broker_url":"tcp://localhost:1883","username":"m","password":"secret-mqtt"}
	}`
	w := httptest.NewRecorder()
	Setup(svc)(w, httptest.NewRequest(http.MethodPost, "/api/v1/setup", strings.NewReader(body)))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	rows := buf.List(4)
	if len(rows) != 1 || rows[0].Action != audit.ActionSetupComplete || rows[0].User != "admin" || rows[0].Note != "admin=admin ccu=ccu1 mqtt=on" {
		t.Fatalf("entries = %+v", rows)
	}
	if strings.Contains(fmt.Sprintf("%+v", rows[0]), "secret") {
		t.Errorf("the entry carries a secret: %+v", rows[0])
	}
	svc.Required = func(context.Context) bool { return false }
	Setup(svc)(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/setup", strings.NewReader(body)))
	if n := buf.Len(); n != 1 {
		t.Errorf("%d entries after a refused setup, want 1", n)
	}
}

type acceptingCert struct{}

func (acceptingCert) SaveAndReload(_, _ []byte) error { return nil }

func TestCertificateUploadIsRecordedWithoutTheKey(t *testing.T) {
	t.Parallel()
	var body strings.Builder
	form := multipart.NewWriter(&body)
	for _, part := range []string{"cert", "key"} {
		if err := form.WriteField(part, "secret-"+part); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	buf := audit.NewBuffer(4)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body.String()))
	req.Header.Set("Content-Type", form.FormDataContentType())
	UploadTLSCertificate(acceptingCert{}, buf)(httptest.NewRecorder(), req)
	rows := buf.List(4)
	if len(rows) != 1 || rows[0].Action != audit.ActionTLSCertUpload || strings.Contains(fmt.Sprintf("%+v", rows[0]), "secret") {
		t.Errorf("entries = %+v, want one tls_cert_upload without the key", rows)
	}
}
