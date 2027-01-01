// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/internal/pairing"
)

// fakePairing answers every call with err and notes the arguments.
type fakePairing struct {
	err  error
	view pairing.View
	got  string
}

func (f *fakePairing) Open(_ context.Context, host string, ask pairing.Ask) (pairing.Answer, error) {
	f.got = host + " " + ask.App
	return pairing.Answer{ID: "id"}, f.err
}

func (f *fakePairing) Poll(_ context.Context, id, secret, clientNonce string, wait time.Duration) (pairing.Result, error) {
	f.got = fmt.Sprintf("%s %q %q %v", id, secret, clientNonce, wait)
	return pairing.Result{State: pairing.StatePending}, f.err
}

func (f *fakePairing) Confirm(_ context.Context, id, secret string) error {
	f.got = "confirm " + id + " " + secret
	return f.err
}

func (f *fakePairing) Withdraw(_ context.Context, id, secret string) error {
	f.got = id + " " + secret
	return f.err
}

func (f *fakePairing) Pending() []pairing.View { return nil }

func (f *fakePairing) Approve(_ context.Context, id, code string) (pairing.View, error) {
	f.got = id + " " + code
	return f.view, f.err
}

func (f *fakePairing) Reject(_ context.Context, id string) (pairing.View, error) {
	f.got = id
	return f.view, f.err
}

// auditLog keeps the recorded entries; nothing here reads them back through
// the interface.
type auditLog struct {
	audit.Recorder
	entries []audit.Entry
}

func (l *auditLog) Record(e audit.Entry) { l.entries = append(l.entries, e) }

func servePairing(s PairingService, rec audit.Recorder, method, path, body, authorization string) *httptest.ResponseRecorder {
	return servePairingAs("application/json; charset=utf-8", s, rec, method, path, body, authorization)
}

func servePairingAs(contentType string, s PairingService, rec audit.Recorder, method, path, body, authorization string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Post("/pairing", StartPairing(s))
	r.Get("/pairing/{id}", PollPairing(s))
	r.Post("/pairing/{id}/confirm", ConfirmPairing(s))
	r.Delete("/pairing/{id}", WithdrawPairing(s))
	r.Get("/pairing-requests", ListPairingRequests(s))
	r.Post("/pairing-requests/{id}/approve", ApprovePairing(s, rec))
	r.Post("/pairing-requests/{id}/reject", RejectPairing(s, rec))
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "[fe80::1%en0]:4711"
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req.WithContext(audit.WithActor(req.Context(), audit.Actor{OnBehalfOf: "someone"})))
	return w
}

func TestPairingRoutesPassTheRequestOn(t *testing.T) {
	for _, tc := range []struct {
		method, path, body, authorization string
		status                            int
		got                               string
	}{
		{http.MethodPost, "/pairing", `{"app":"client"}`, "", 202, "fe80::1%en0 client"},
		{http.MethodGet, "/pairing/x?client_nonce=ab&wait=5", "", "Pairing s3", 200, `x "s3" "ab" 5s`},
		{http.MethodGet, "/pairing/x?wait=99999999999", "", "pairing s3", 200, `x "s3" "" 30s`},
		{http.MethodGet, "/pairing/x", "", "Bearer s3", 200, `x "" "" 0s`},
		{http.MethodGet, "/pairing/x?wait=soon", "", "Pairing s3", 400, ""},
		{http.MethodGet, "/pairing/x?wait=-1", "", "Pairing s3", 400, ""},
		{http.MethodPost, "/pairing/x/confirm", "", "Pairing s3", 204, "confirm x s3"},
		{http.MethodDelete, "/pairing/x", "", "Pairing s3", 204, "x s3"},
		{http.MethodPost, "/pairing", `{`, "", 400, ""},
		{http.MethodPost, "/pairing", `{"app":"` + strings.Repeat("a", maxPairingBody) + `"}`, "", 413, ""},
		{http.MethodPost, "/pairing-requests/x/approve", `{"code":" 123456 "}`, "", 204, "x 123456"},
		{http.MethodPost, "/pairing-requests/x/approve", `{"code":" "}`, "", 400, ""},
		{http.MethodPost, "/pairing-requests/x/approve", ``, "", 400, ""},
		{http.MethodPost, "/pairing-requests/x/reject", "", "", 204, "x"},
	} {
		s := &fakePairing{}
		w := servePairing(s, nil, tc.method, tc.path, tc.body, tc.authorization)
		if w.Code != tc.status || s.got != tc.got {
			t.Errorf("%s %.60s: %d with %q, want %d with %q", tc.method, tc.path, w.Code, s.got, tc.status, tc.got)
		}
		if strings.HasPrefix(tc.path, "/pairing/") && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s may be cached", tc.method, tc.path)
		}
	}
}

// TestABrowserFormCannotAsk sends what a page of another site can make a
// browser send without a preflight. The text body is what a form with one
// field and enctype text/plain produces, and it is a valid ask.
func TestABrowserFormCannotAsk(t *testing.T) {
	const body = `{"app":"client","role":"viewer","commit":"00","purpose":"="}`
	for _, contentType := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", "", "application/json, text/plain"} {
		s := &fakePairing{}
		w := servePairingAs(contentType, s, nil, http.MethodPost, "/pairing", body, "")
		if w.Code != http.StatusUnsupportedMediaType || w.Header().Get("X-Problem-Code") != string(problem.TypeUnsupported) || s.got != "" {
			t.Errorf("%q: %d, service saw %q", contentType, w.Code, s.got)
		}
	}
	s := &fakePairing{}
	if w := servePairing(s, nil, http.MethodPost, "/pairing", body, ""); w.Code != http.StatusAccepted {
		t.Errorf("the same body as JSON: %d %s", w.Code, w.Body.String())
	}
}

// TestAPageCannotAsk covers the page whose name was rebound to the daemon's
// address: same-origin, so it may send JSON without a preflight. The CORS
// list does not matter, and the body stays unread.
func TestAPageCannotAsk(t *testing.T) {
	for _, origin := range []string{"http://evil.example", "http://ccu.local:8080", "null", ""} {
		s := &fakePairing{}
		body := strings.NewReader(`{"app":"client"}`)
		req := httptest.NewRequest(http.MethodPost, "/pairing", body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		RefuseWebPages(StartPairing(s)).ServeHTTP(w, req)
		if w.Code != http.StatusForbidden || w.Header().Get("X-Problem-Code") != string(problem.TypeForbidden) || s.got != "" || body.Len() == 0 {
			t.Errorf("Origin %q: %d %s, service saw %q", origin, w.Code, w.Body.String(), s.got)
		}
	}
}

// TestTheAnswerToAnAskIsNeverReplayed runs the real ask behind the
// Idempotency middleware: two anonymous callers that send the same key must
// not share a poll secret.
func TestTheAnswerToAnAskIsNeverReplayed(t *testing.T) {
	h := middleware.Idempotency()(StartPairing(pairing.NewManager(pairing.Config{Log: slog.New(slog.DiscardHandler)})))
	secrets := map[string]bool{}
	for _, host := range []string{"192.168.1.20", "192.168.1.21"} {
		req := httptest.NewRequest(http.MethodPost, "/pairing",
			strings.NewReader(`{"app":"client","role":"viewer","commit":"`+strings.Repeat("ab", 32)+`"}`))
		req.RemoteAddr = host + ":4711"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "same")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var a pairing.Answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || w.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", host, w.Code, w.Body.String())
		}
		if w.Header().Get("Idempotent-Replay") != "" || secrets[a.Poll] {
			t.Fatal("the second caller got the first one's poll secret")
		}
		secrets[a.Poll] = true
	}
}

func TestSetupRefusesTheSubjectOfAPairedToken(t *testing.T) {
	req := setupRequest{}
	req.Admin.Username, req.Admin.Password = " Paired:client", "long enough"
	if reason := validateSetup(&req); !strings.Contains(reason, pairing.SubjectPrefix) {
		t.Errorf("reason %q", reason)
	}
}

func TestPairingRefusals(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   problem.Type
	}{
		{fmt.Errorf("%w: app", pairing.ErrInvalid), 400, problem.TypeValidation},
		{pairing.ErrNotLocal, 403, problem.TypePairingNotLocal},
		{fmt.Errorf("%w: muted", pairing.ErrLimited), 429, problem.TypeRateLimited},
		{pairing.ErrSlowDown, 429, problem.TypePairingSlowDown},
		{pairing.ErrSecret, 401, problem.TypeUnauthorized},
		{pairing.ErrNotFound, 404, problem.TypeNotFound},
		{pairing.ErrNotRevealed, 409, problem.TypeConflict},
		{pairing.ErrNotDelivered, 409, problem.TypeConflict},
		{pairing.ErrWrongCode, 409, problem.TypeConflict},
		{fmt.Errorf("%w: disk", pairing.ErrStrayToken), 500, problem.TypeInternal},
		{errors.New("disk /var/lib"), 500, problem.TypeInternal},
	} {
		w := httptest.NewRecorder()
		writePairingError(w, httptest.NewRequest(http.MethodGet, "/", http.NoBody), tc.err)
		if w.Code != tc.status || w.Header().Get("X-Problem-Code") != string(tc.code) {
			t.Errorf("%v: %d %s, want %d %s", tc.err, w.Code, w.Header().Get("X-Problem-Code"), tc.status, tc.code)
		}
		if strings.Contains(w.Body.String(), "disk") {
			t.Errorf("%v: the answer tells %s", tc.err, w.Body.String())
		}
	}
}

func TestPairingSwitchedOff(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		status       int
		code         problem.Type
	}{
		{http.MethodPost, "/pairing", 503, problem.TypePairingOff},
		{http.MethodGet, "/pairing/x", 503, problem.TypePairingOff},
		{http.MethodPost, "/pairing/x/confirm", 503, problem.TypePairingOff},
		{http.MethodDelete, "/pairing/x", 503, problem.TypePairingOff},
		{http.MethodPost, "/pairing-requests/x/approve", 404, problem.TypeNotFound},
		{http.MethodPost, "/pairing-requests/x/reject", 404, problem.TypeNotFound},
		{http.MethodGet, "/pairing-requests", 200, ""},
	} {
		w := servePairing(nil, nil, tc.method, tc.path, `{"code":"123456"}`, "")
		if w.Code != tc.status || w.Header().Get("X-Problem-Code") != string(tc.code) {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	if w := servePairing(&fakePairing{}, nil, http.MethodGet, "/pairing-requests", "", ""); strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
		t.Errorf("empty list: %s", w.Body.String())
	}
}

func TestPairingDecisionsAreAudited(t *testing.T) {
	view := pairing.View{
		App: "client", Instance: "attic role=admin", Address: "192.168.1.20", Role: string(auth.RoleViewer), Code: "123456",
	}
	const about = `app=client instance="attic role=admin" address=192.168.1.20`
	for name, tc := range map[string]struct {
		verb   string
		err    error
		action audit.Action
		note   string
	}{
		"approve":       {verb: "approve", action: audit.ActionPairingApprove, note: about + " role=viewer"},
		"wrong code":    {verb: "approve", err: pairing.ErrWrongCode, action: audit.ActionPairingReject, note: about + " reason=wrong_code"},
		"reject":        {verb: "reject", action: audit.ActionPairingReject, note: about},
		"gone":          {verb: "approve", err: pairing.ErrNotFound},
		"mint failed":   {verb: "approve", err: errors.New("disk full")},
		"nothing there": {verb: "reject", err: pairing.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			var log auditLog
			servePairing(&fakePairing{view: view, err: tc.err}, &log, http.MethodPost, "/pairing-requests/x/"+tc.verb, `{"code":"123456"}`, "")
			if tc.action == "" {
				if len(log.entries) != 0 {
					t.Fatalf("no decision, yet %+v", log.entries)
				}
				return
			}
			if len(log.entries) != 1 || log.entries[0].Action != tc.action || log.entries[0].Note != tc.note || log.entries[0].OnBehalfOf != "someone" {
				t.Fatalf("audit %+v, want %s %q", log.entries, tc.action, tc.note)
			}
		})
	}
}
