// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// signedIn is one browser: a session and the live connection opened with it.
type signedIn struct {
	name string
	sid  string
	conn net.Conn
}

// connectionOpen reports whether the server still holds conn.
func connectionOpen(t *testing.T, conn net.Conn) bool {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	buf := make([]byte, 256)
	for {
		_, err := conn.Read(buf)
		if err == nil {
			continue
		}
		return errors.Is(err, os.ErrDeadlineExceeded)
	}
}

// TestLogoutEndsOnlyThePrincipalThatSignsOut signs in a local account and an
// OIDC user of the same name, each in two browsers, and logs one of them out
// through the real router, session store and revoker.
//
// The two share a name and nothing else. A logout that goes by the name alone
// signs a stranger out, and cuts the live connection of somebody who may be
// watching a running alarm on it.
func TestLogoutEndsOnlyThePrincipalThatSignsOut(t *testing.T) {
	t.Parallel()
	local := auth.Identity{Subject: "markus", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin}
	oidc := auth.Identity{Subject: "Markus", Scheme: auth.SchemeOIDC, Role: auth.RoleViewer}
	// The provider may hold two principals whose names differ in case only.
	otherOIDC := auth.Identity{Subject: "markus", Scheme: auth.SchemeOIDC, Role: auth.RoleViewer}
	box := auth.Identity{Subject: "Markus", Scheme: auth.SchemeOcculite, Role: auth.RoleViewer}
	cases := []struct {
		name   string
		logout string
		gone   []string
	}{
		{"oidc user", "oidc 1", []string{"oidc 1", "oidc 2"}},
		{"box user", "box", []string{"box"}},
		{"local account", "local 1", []string{"local 1", "local 2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			persist := sqlitestore.NewAuthSessionStore(openMigratedTestDB(t, "sessions.db"))
			sessions, err := auth.NewPersistentSessionStoreWithOptions(persist, discardTestLogger(), auth.SessionStoreOptions{})
			if err != nil {
				t.Fatalf("session store: %v", err)
			}
			hub := ws.NewHub()
			router := rest.NewRouter(rest.Deps{
				StartedAt:      time.Now(),
				Auth:           &handlers.AuthDeps{Sessions: sessions},
				AuthResolve:    auth.SessionMiddleware(sessions),
				WSHandler:      ws.Handler(hub, nil, nil),
				SessionRevoker: restMountDeps{sessions: sessions, wsHub: hub}.credentialRevoker(),
			})
			server := httptest.NewServer(router)
			t.Cleanup(server.Close)

			logins := []struct {
				name string
				id   auth.Identity
			}{
				{"local 1", local},
				{"local 2", local},
				{"oidc 1", oidc},
				{"oidc 2", oidc},
				{"other oidc", otherOIDC},
				{"box", box},
			}
			browsers := make([]signedIn, 0, len(logins))
			for _, b := range logins {
				sess, err := sessions.Issue(b.id)
				if err != nil {
					t.Fatalf("issue %s: %v", b.name, err)
				}
				browsers = append(browsers, signedIn{
					name: b.name, sid: sess.Cookie,
					conn: dialUpgradedWSAt(t, server, "/api/v1/events", sess.Cookie),
				})
			}
			waitForHubClients(t, hub, len(browsers))

			for _, b := range browsers {
				if b.name != tc.logout {
					continue
				}
				req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", http.NoBody)
				req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: b.sid})
				rr := httptest.NewRecorder()
				router.ServeHTTP(rr, req)
				if rr.Code != http.StatusNoContent {
					t.Fatalf("logout = %d, want 204 body=%s", rr.Code, strings.TrimSpace(rr.Body.String()))
				}
			}

			rows, err := persist.LoadActiveSessions(context.Background(), time.Now())
			if err != nil {
				t.Fatalf("load persisted sessions: %v", err)
			}
			for _, b := range browsers {
				want := !slices.Contains(tc.gone, b.name)
				if got := sessions.Lookup(b.sid) != nil; got != want {
					t.Errorf("%s: session alive = %v, want %v", b.name, got, want)
				}
				if got := slices.ContainsFunc(rows, func(s *auth.Session) bool { return s.ID == auth.SessionID(b.sid) }); got != want {
					t.Errorf("%s: persisted session alive = %v, want %v", b.name, got, want)
				}
				if got := connectionOpen(t, b.conn); got != want {
					t.Errorf("%s: live connection open = %v, want %v", b.name, got, want)
				}
			}
		})
	}
}

// TestLocalAccountChangeSparesAFederatedPrincipal drives the two admin
// requests that take a local account's credentials away. They concern the
// local account, and an OIDC user of the same name keeps session and live
// connection.
func TestLocalAccountChangeSparesAFederatedPrincipal(t *testing.T) {
	t.Parallel()
	for name, req := range map[string]*http.Request{
		"role change": httptest.NewRequest(http.MethodPatch, "/api/v1/users/markus", strings.NewReader(`{"role":"viewer"}`)),
		"deletion":    httptest.NewRequest(http.MethodDelete, "/api/v1/users/markus", http.NoBody),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			users := sqlitestore.NewUserStore(openMigratedTestDB(t, "users.db"))
			for subject, role := range map[string]auth.Role{"admin": auth.RoleAdmin, "markus": auth.RoleOperator} {
				if err := users.Put(t.Context(), subject, "a-password", role); err != nil {
					t.Fatalf("put %s: %v", subject, err)
				}
			}
			hub := ws.NewHub()
			sessions := auth.NewSessionStore()
			router := rest.NewRouter(rest.Deps{
				StartedAt:      time.Now(),
				Auth:           &handlers.AuthDeps{Sessions: sessions},
				AuthResolve:    auth.SessionMiddleware(sessions),
				WSHandler:      ws.Handler(hub, nil, nil),
				UserAdmin:      users,
				SessionRevoker: restMountDeps{sessions: sessions, wsHub: hub}.credentialRevoker(),
			})
			server := httptest.NewServer(router)
			t.Cleanup(server.Close)
			signIn := func(subject string, scheme auth.Scheme, role auth.Role) string {
				t.Helper()
				sess, err := sessions.Issue(auth.Identity{Subject: subject, Scheme: scheme, Role: role})
				if err != nil {
					t.Fatalf("issue: %v", err)
				}
				return sess.Cookie
			}
			localSID := signIn("markus", auth.SchemeBasic, auth.RoleOperator)
			oidcSID := signIn("markus", auth.SchemeOIDC, auth.RoleViewer)
			localConn := dialUpgradedWSAt(t, server, "/api/v1/events", localSID)
			oidcConn := dialUpgradedWSAt(t, server, "/api/v1/events", oidcSID)
			waitForHubClients(t, hub, 2)

			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: signIn("admin", auth.SchemeBasic, auth.RoleAdmin)})
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, req)
			if rr.Code != http.StatusNoContent {
				t.Fatalf("%s = %d, want 204 body=%s", name, rr.Code, strings.TrimSpace(rr.Body.String()))
			}

			if sessions.Lookup(localSID) != nil || connectionOpen(t, localConn) {
				t.Error("the local account is still signed in")
			}
			if sessions.Lookup(oidcSID) == nil || !connectionOpen(t, oidcConn) {
				t.Error("the OIDC user was signed out")
			}
		})
	}
}

// TestLogoutWithATokenEndsOnlyThePresentedSession logs out with a viewer
// token named after an admin account, alone and next to a session cookie.
//
// The token is a credential of its own. If its logout went by the subject,
// whoever holds it could sign the admin out at will.
func TestLogoutWithATokenEndsOnlyThePresentedSession(t *testing.T) {
	t.Parallel()
	const secret = "viewer-token"
	for _, cookieOf := range []string{"", "markus 1", "anna"} {
		t.Run("cookie of "+cookieOf, func(t *testing.T) {
			t.Parallel()
			sessions := auth.NewSessionStore()
			hub := ws.NewHub()
			tokens := auth.NewMemoryTokenStore(map[string]auth.Identity{
				secret: {Subject: "markus", Scheme: auth.SchemeBearer, Role: auth.RoleViewer},
			})
			byHeader := auth.NewMiddleware(nil, tokens)
			bySession := auth.SessionMiddleware(sessions)
			router := rest.NewRouter(rest.Deps{
				StartedAt:       time.Now(),
				Auth:            &handlers.AuthDeps{Sessions: sessions},
				AuthResolve:     func(next http.Handler) http.Handler { return byHeader.Resolve(bySession(next)) },
				WSHandler:       ws.Handler(hub, nil, nil),
				SessionRevoker:  restMountDeps{sessions: sessions, wsHub: hub}.credentialRevoker(),
				CredentialWatch: restMountDeps{wsHub: hub}.credentialWatch(),
			})
			server := httptest.NewServer(router)
			t.Cleanup(server.Close)

			browsers := make([]signedIn, 0, 4)
			for _, b := range []struct{ name, subject string }{{"markus 1", "markus"}, {"markus 2", "markus"}, {"anna", "anna"}} {
				sess, err := sessions.Issue(auth.Identity{Subject: b.subject, Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
				if err != nil {
					t.Fatalf("issue: %v", err)
				}
				browsers = append(browsers, signedIn{
					name: b.name, sid: sess.Cookie, conn: dialUpgradedWSAt(t, server, "/api/v1/events", sess.Cookie),
				})
			}
			program := dialUpgradedWSWith(t, server, "/api/v1/events", "Authorization: Bearer "+secret+"\r\n")
			waitForHubClients(t, hub, 4)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", http.NoBody)
			req.Header.Set("Authorization", "Bearer "+secret)
			for _, b := range browsers {
				if b.name == cookieOf {
					req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: b.sid})
				}
			}
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, req)
			if rr.Code != http.StatusNoContent {
				t.Fatalf("logout = %d, want 204", rr.Code)
			}
			for _, b := range browsers {
				want := b.name != cookieOf
				if got := sessions.Lookup(b.sid) != nil; got != want {
					t.Errorf("%s: session alive = %v, want %v", b.name, got, want)
				}
				if got := connectionOpen(t, b.conn); got != want {
					t.Errorf("%s: live connection open = %v, want %v", b.name, got, want)
				}
			}
			if !connectionOpen(t, program) {
				t.Error("the token's own connection was closed; revoking the token does that")
			}
		})
	}
}
