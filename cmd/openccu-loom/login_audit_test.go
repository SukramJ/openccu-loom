// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// loginAuditRouter wires the REST phase as the daemon does and serves its
// logins, with buf as the change log.
func loginAuditRouter(t *testing.T, buf *audit.Buffer) http.Handler {
	t.Helper()
	db := openMigratedTestDB(t, "users.db")
	if err := sqlitestore.NewUserStore(db).Put(t.Context(), "anna", "anna-pass", auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	sessions := auth.NewSessionStore()
	limiter := middleware.NewLoginRateLimiter()
	w := wireREST(t.Context(), restWiringDeps{
		cfg: cfg, logger: discardTestLogger(), auditDB: db, auditRec: buf,
		sqUsers: sqlitestore.NewUserStore(db), sqTokens: sqlitestore.NewTokenStore(db),
		sqCentrals: sqlitestore.NewCentralsStore(db),
		users:      auth.NewMemoryUserStore(), tokens: auth.NewMemoryTokenStore(nil),
		sessions: sessions, sessionResolve: auth.SessionMiddleware(sessions),
	})
	w.authMw.BasicThrottle = limiter
	return rest.NewRouter(rest.Deps{
		StartedAt: time.Now(), Auth: w.auth, AuthResolve: w.authResolve, LoginRateLimit: limiter,
		SessionRevoker: restMountDeps{sessions: sessions, wsHub: ws.NewHub()}.credentialRevoker(),
	})
}

func postLogin(t *testing.T, h http.Handler, from, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(string(body)))
	req.RemoteAddr = from + ":1234"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// TestTheDaemonRecordsLogins drives a failed, a successful and an ended login
// through the router the daemon builds, by the form and by HTTP Basic.
func TestTheDaemonRecordsLogins(t *testing.T) {
	buf := audit.NewBuffer(50)
	h := loginAuditRouter(t, buf)
	read := 0
	next := func(want ...audit.Entry) {
		t.Helper()
		rows := buf.List(50)
		rows, read = rows[:len(rows)-read], len(rows)
		if len(rows) != len(want) {
			t.Fatalf("entries = %+v, want %+v", rows, want)
		}
		for i, e := range rows {
			if e.User != want[i].User || e.Action != want[i].Action || e.Note != want[i].Note {
				t.Errorf("entry = %+v, want %+v", e, want[i])
			}
			for _, secret := range []string{"wrong-pass", "anna-pass", "typed-by-mistake"} {
				if strings.Contains(fmt.Sprintf("%+v", e), secret) {
					t.Errorf("the entry carries %q: %+v", secret, e)
				}
			}
		}
	}
	const from = "192.0.2.1"
	postLogin(t, h, from, "Anna", "wrong-pass")
	next(audit.Entry{User: "anna", Action: audit.ActionLoginFailed, Note: "method=form"})
	postLogin(t, h, from, "typed-by-mistake", "wrong-pass")
	next(audit.Entry{Action: audit.ActionLoginFailed, Note: "unknown account, method=form"})

	ok := postLogin(t, h, from, "anna", "anna-pass")
	if ok.Code != http.StatusOK {
		t.Fatalf("login = %d: %s", ok.Code, ok.Body.String())
	}
	next(audit.Entry{User: "anna", Action: audit.ActionLogin, Note: "method=form"})

	get := func(set func(*http.Request)) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", http.NoBody)
		req.RemoteAddr = "192.0.2.2:1"
		set(req)
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	withCookies := func(r *http.Request) {
		for _, c := range ok.Result().Cookies() {
			r.AddCookie(c)
		}
	}
	get(withCookies)
	next() // a request on the session is no login
	for range 3 {
		get(func(r *http.Request) { r.SetBasicAuth("typed-by-mistake", "wrong-pass") })
	}
	next(audit.Entry{Action: audit.ActionLoginFailed, Note: "unknown account, method=basic"})
	for range 3 {
		get(func(r *http.Request) { r.SetBasicAuth("anna", "anna-pass") })
	}
	next(audit.Entry{User: "anna", Action: audit.ActionLogin, Note: "method=basic"})

	for range 2 { // the second one has nothing left to end
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", http.NoBody)
		withCookies(req)
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	next(audit.Entry{User: "anna", Action: audit.ActionLogout})
}

// TestLoginSweepFromManyAddresses is what the per-address throttle lets
// through: every attempt from a new address, under a new name. The control is
// the answer, which shows that each one was checked.
func TestLoginSweepFromManyAddresses(t *testing.T) {
	buf := audit.NewBuffer(500)
	h := loginAuditRouter(t, buf)
	for i := range 200 {
		if rr := postLogin(t, h, fmt.Sprintf("198.51.100.%d", i), fmt.Sprintf("name-%d", i), "x"); rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, rr.Code)
		}
	}
	if n := buf.Len(); n != 1 {
		t.Errorf("%d entries for 200 attempts, want 1", n)
	}
}
