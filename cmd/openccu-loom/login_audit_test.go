// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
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

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", http.NoBody)
	req.SetBasicAuth("anna", "anna-pass")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("logout over HTTP Basic = %d: %s", rr.Code, rr.Body.String())
	}
	next() // HTTP Basic has no session that could end
}

// TestAccountLookupOutlivesTheRequest looks an account up for a client that
// is already gone: the failed login is still one of that account.
func TestAccountLookupOutlivesTheRequest(t *testing.T) {
	users := sqlitestore.NewUserStore(openMigratedTestDB(t, "users.db"))
	if err := users.Put(t.Context(), "anna", "anna-pass", auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	lookup := accountLookup(users, nil, discardTestLogger())
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if account, ok := lookup(gone, "Anna"); !ok || account != "anna" {
		t.Errorf("lookup after the client left = %q, %v; want anna, true", account, ok)
	}
	if _, ok := lookup(gone, "nobody"); ok {
		t.Error("an account that does not exist was found")
	}
}

// TestTheRunningDaemonKeepsTheLoginsOfEveryMount runs the daemon, visits it
// over REST and over the MCP mount, and fails a login three times. After the
// daemon stopped, the database holds one login for the visit and the count of
// the failures, which was still open when the shutdown began.
func TestTheRunningDaemonKeepsTheLoginsOfEveryMount(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.North.REST.Enabled = new(true)
	cfg.North.REST.Listen = freeLoopbackAddr(t)
	cfg.North.REST.Auth.BasicEnabled = new(true)
	cfg.North.REST.Auth.Users = map[string]string{"anna": "anna-pass", "bert": "bert-pass"}
	cfg.North.Discovery.MDNS.Enabled = new(false)
	cfg.North.MCP.Enabled = true
	cfg.Callback.Port, cfg.Callback.BinPort = 0, 0

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- daemonServe(ctx, cfg, &syncBuffer{}, &syncBuffer{}) }()

	base := "http://" + cfg.North.REST.Listen
	send := func(method, path, user, password, body string) int {
		req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if user != "" {
			req.SetBasicAuth(user, password)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	for deadline := time.Now().Add(30 * time.Second); send(http.MethodGet, "/api/v1/health", "", "", "") == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the daemon does not answer")
		}
	}
	mcpPath := cfg.North.MCP.MountPath()
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":` +
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	if code := send(http.MethodPost, mcpPath, "anna", "anna-pass", initialize); code != http.StatusOK {
		t.Fatalf("the MCP mount answers %d", code)
	}
	if code := send(http.MethodGet, "/api/v1/auth/me", "anna", "anna-pass", ""); code != http.StatusOK {
		t.Fatalf("/auth/me answers %d", code)
	}
	if code := send(http.MethodPost, mcpPath, "bert", "bert-pass", initialize); code != http.StatusOK {
		t.Fatalf("the MCP mount answers %d", code)
	}
	for range 3 {
		if code := send(http.MethodPost, mcpPath, "anna", "wrong", initialize); code != http.StatusUnauthorized {
			t.Fatalf("a wrong password answers %d", code)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("daemon: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the daemon did not stop")
	}

	db, err := openLoomDB(cfg, discardTestLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := sqlitestore.NewAuditStore(db).List(t.Context(), "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range slices.Backward(rows) {
		if e.Action == audit.ActionLogin || e.Action == audit.ActionLoginFailed {
			note, _, _ := strings.Cut(e.Note, " since=")
			got = append(got, e.User+" "+string(e.Action)+" "+note)
		}
	}
	want := []string{
		"anna login method=basic", "bert login method=basic",
		"anna login_failed method=basic", "anna login_failed method=basic repeated=2",
	}
	if !slices.Equal(got, want) {
		t.Errorf("logins in the database:\n got %q\nwant %q", got, want)
	}
}

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed again at once
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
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
