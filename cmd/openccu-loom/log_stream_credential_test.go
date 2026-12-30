// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
)

// openStream opens the live log tail and returns a channel that closes when
// the daemon ends it.
func (d credentialsDaemon) openStream(as func(*http.Request)) <-chan struct{} {
	d.t.Helper()
	req, err := http.NewRequestWithContext(d.t.Context(), http.MethodGet, "http://"+d.addr+"/api/v1/diagnostics/logs/stream", http.NoBody)
	if err != nil {
		d.t.Fatalf("request: %v", err)
	}
	as(req)
	resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // closed by the reading goroutine below
	if err != nil {
		d.t.Fatalf("open log stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		d.t.Fatalf("open log stream = %d, want 200", resp.StatusCode)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
	}()
	return ended
}

// TestLogStreamEndsWithItsCredential opens the live log tail of the real
// daemon and takes the credential behind it away, one way after the other.
// Another admin's tail stays open throughout.
func TestLogStreamEndsWithItsCredential(t *testing.T) {
	cfg := firstRunGateConfig(t)
	cfg.North.REST.Auth.Users = map[string]string{
		"admin": "admin-pass", "leaves": "a-password", "demoted": "a-password", "changed": "a-password", "gone": "a-password",
	}
	d := credentialsDaemon{t: t, addr: startDaemonForTest(t, cfg)}
	admin := basicAs("admin", "admin-pass")
	other := d.openStream(admin)

	// The one that logs out has a session, as the web interface does.
	body, _ := json.Marshal(map[string]string{"username": "leaves", "password": "a-password"})
	var cookie *http.Cookie
	func() {
		resp, err := http.Post("http://"+d.addr+"/api/v1/auth/login", "application/json", bytes.NewReader(body)) //nolint:noctx // loopback call against the test daemon
		if err != nil {
			t.Fatalf("login: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(resp.Cookies()) == 0 {
			t.Fatalf("login = %d with %d cookies", resp.StatusCode, len(resp.Cookies()))
		}
		cookie = resp.Cookies()[0]
	}()
	withSession := func(r *http.Request) { r.AddCookie(cookie) }

	var token struct{ Token, Fingerprint string }
	func() {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+d.addr+"/api/v1/auth/tokens/v2",
			bytes.NewReader([]byte(`{"subject":"ci","role":"admin"}`)))
		req.Header.Set("Content-Type", "application/json")
		admin(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("mint token: %v", err)
		}
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(&token); err != nil || token.Token == "" {
			t.Fatalf("mint token = %d, %v", resp.StatusCode, err)
		}
	}()

	for _, tc := range []struct {
		name               string
		as                 func(*http.Request)
		method, path, body string
		by                 func(*http.Request)
	}{
		{"logout", withSession, http.MethodPost, "/api/v1/auth/logout", "", withSession},
		{"role change", basicAs("demoted", "a-password"), http.MethodPatch, "/api/v1/users/demoted", `{"role":"viewer"}`, admin},
		{"new password", basicAs("changed", "a-password"), http.MethodPatch, "/api/v1/users/changed", `{"password":"another-password"}`, admin},
		{"deletion", basicAs("gone", "a-password"), http.MethodDelete, "/api/v1/users/gone", "", admin},
		{"token revoked", bearerAs(token.Token), http.MethodDelete, "/api/v1/auth/tokens/v2/" + token.Fingerprint, "", admin},
	} {
		ended := d.openStream(tc.as)
		select {
		case <-ended:
			t.Fatalf("%s: the stream ended before the credential did", tc.name)
		case <-time.After(100 * time.Millisecond):
		}
		d.must(tc.method, tc.path, tc.body, tc.by)
		select {
		case <-ended:
		case <-time.After(2 * time.Second):
			t.Errorf("%s: the log stream goes on", tc.name)
		}
	}
	select {
	case <-other:
		t.Error("another admin's log stream ended too")
	default:
	}
}

// TestIngressAndALocalAccountOfItsNameAreTwoPrincipals logs each of the two
// out while both hold a live connection. Every HA Ingress request carries the
// fixed subject "ha-ingress", which an operator may equally give an account.
func TestIngressAndALocalAccountOfItsNameAreTwoPrincipals(t *testing.T) {
	t.Parallel()
	_, loopback, err := net.ParseCIDR("127.0.0.0/8")
	if err != nil {
		t.Fatalf("cidr: %v", err)
	}
	const ingressHeader = "X-Ingress-Path: /api/hassio_ingress/abc\r\n"
	for _, ingressLeaves := range []bool{true, false} {
		sessions := auth.NewSessionStore()
		hub := ws.NewHub()
		passthrough := auth.IngressPassthrough(auth.IngressTrust{
			Enabled: true, Supervised: true, TrustedCIDR: loopback, Role: auth.RoleAdmin,
		}, discardTestLogger())
		sessionResolve := auth.SessionMiddleware(sessions)
		server := httptest.NewServer(rest.NewRouter(rest.Deps{
			StartedAt:      time.Now(),
			Auth:           &handlers.AuthDeps{Sessions: sessions},
			AuthResolve:    func(next http.Handler) http.Handler { return sessionResolve(passthrough(next)) },
			WSHandler:      ws.Handler(hub, nil, nil),
			SessionRevoker: restMountDeps{sessions: sessions, wsHub: hub}.credentialRevoker(),
		}))
		t.Cleanup(server.Close)
		sess, err := sessions.Issue(auth.Identity{Subject: "ha-ingress", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
		if err != nil {
			t.Fatalf("issue: %v", err)
		}
		local := dialUpgradedWSAt(t, server, "/api/v1/events", sess.Cookie)
		ingress := dialUpgradedWSWith(t, server, "/api/v1/events", ingressHeader)
		waitForHubClients(t, hub, 2)

		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/v1/auth/logout", http.NoBody)
		if ingressLeaves {
			req.Header.Set("X-Ingress-Path", "/api/hassio_ingress/abc")
		} else {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sess.Cookie})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("logout: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("logout = %d, want 204", resp.StatusCode)
		}

		if got := sessions.Lookup(sess.Cookie) != nil; got != ingressLeaves {
			t.Errorf("ingress leaves=%v: local session alive = %v, want %v", ingressLeaves, got, ingressLeaves)
		}
		if got := connectionOpen(t, local); got != ingressLeaves {
			t.Errorf("ingress leaves=%v: local connection open = %v, want %v", ingressLeaves, got, ingressLeaves)
		}
		if got := connectionOpen(t, ingress); got == ingressLeaves {
			t.Errorf("ingress leaves=%v: ingress connection open = %v, want %v", ingressLeaves, got, !ingressLeaves)
		}
	}
}
