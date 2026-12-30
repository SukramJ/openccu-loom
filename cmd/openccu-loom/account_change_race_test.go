// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"net/http"
	"net/http/httptest"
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

// TestAccountChangeOvertakenByAnother sends one change of an account while
// another one is about to commit. The first change reads the account as it
// was and has to wait with its write, so whatever it read is outdated by the
// time it writes. A role or a row it carries over from that reading brings a
// deleted account back, or a demoted one its admin role.
func TestAccountChangeOvertakenByAnother(t *testing.T) {
	t.Parallel()
	const (
		deletion = `DELETE FROM users WHERE subject = 'mallory'`
		demotion = `UPDATE users SET role = 'viewer' WHERE subject = 'mallory'`
	)
	resetHash := bcryptOf(t, "set-by-admin")
	reset := `UPDATE users SET password_hash = '` + resetHash + `' WHERE subject = 'mallory'`
	const own, admin = "/api/v1/auth/me/password", "/api/v1/users/mallory"
	for _, tc := range []struct {
		name, meanwhile, path, body string
		status                      int
		// signsIn is the password the account has afterwards, empty when it
		// is gone.
		signsIn      string
		role         auth.Role
		tokensPurged bool
	}{
		{"own password, deleted", deletion, own, `{"current_password":"mallory-pass","new_password":"mine-password"}`, http.StatusConflict, "", "", false},
		{"own password, demoted", demotion, own, `{"current_password":"mallory-pass","new_password":"mine-password"}`, http.StatusNoContent, "mine-password", auth.RoleViewer, false},
		{"own password, reset", reset, own, `{"current_password":"mallory-pass","new_password":"mine-password"}`, http.StatusConflict, "set-by-admin", auth.RoleAdmin, false},
		{"password, deleted", deletion, admin, `{"password":"other-password"}`, http.StatusNotFound, "", "", false},
		{"password, demoted", demotion, admin, `{"password":"other-password"}`, http.StatusNoContent, "other-password", auth.RoleViewer, false},
		{"password and role, deleted", deletion, admin, `{"password":"other-password","role":"admin"}`, http.StatusNotFound, "", "", false},
		{"role, deleted", deletion, admin, `{"role":"viewer"}`, http.StatusNotFound, "", "", false},
		// The tokens of the account were minted for the viewer it is by then.
		{"password and role, demoted", demotion, admin, `{"password":"other-password","role":"admin"}`, http.StatusNoContent, "other-password", auth.RoleAdmin, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := openMigratedTestDB(t, "users.db")
			users, tokens := sqlitestore.NewUserStore(db), sqlitestore.NewTokenStore(db)
			for _, name := range []string{"boss", "mallory"} {
				if err := users.Put(t.Context(), name, name+"-pass", auth.RoleAdmin); err != nil {
					t.Fatalf("put %s: %v", name, err)
				}
			}
			if _, err := tokens.Create(t.Context(), sqlitestore.CreateInput{Subject: "mallory", Role: auth.RoleViewer}); err != nil {
				t.Fatalf("create token: %v", err)
			}
			sessions := auth.NewSessionStore()
			router := rest.NewRouter(rest.Deps{
				StartedAt:      time.Now(),
				Auth:           &handlers.AuthDeps{Sessions: sessions},
				AuthResolve:    auth.SessionMiddleware(sessions),
				UserAdmin:      users,
				SelfPassword:   users,
				TokenPurger:    tokens,
				SessionRevoker: restMountDeps{sessions: sessions, wsHub: ws.NewHub()}.credentialRevoker(),
			})
			caller := "boss"
			if tc.path == own {
				caller = "mallory"
			}
			sess, err := sessions.Issue(auth.Identity{Subject: caller, Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
			if err != nil {
				t.Fatalf("issue: %v", err)
			}

			other, err := db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatalf("begin: %v", err)
			}
			if _, err := other.ExecContext(t.Context(), tc.meanwhile); err != nil {
				t.Fatalf("%s: %v", tc.meanwhile, err)
			}
			req := httptest.NewRequest(http.MethodPatch, tc.path, strings.NewReader(tc.body))
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sess.Cookie})
			rr := httptest.NewRecorder()
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				router.ServeHTTP(rr, req)
			}()
			select {
			case <-answered:
				t.Fatalf("answered %d before the other change committed", rr.Code)
			case <-time.After(500 * time.Millisecond):
			}
			if err := other.Commit(); err != nil {
				t.Fatalf("commit: %v", err)
			}
			<-answered
			if rr.Code != tc.status {
				t.Errorf("status = %d, want %d body=%s", rr.Code, tc.status, rr.Body.String())
			}

			rows, err := users.List(t.Context())
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			exists := slices.ContainsFunc(rows, func(r sqlitestore.UserRow) bool { return r.Subject == "mallory" })
			if tc.signsIn == "" {
				if exists {
					t.Error("the deleted account is back")
				}
				return
			}
			id, err := users.AuthenticateBasic(t.Context(), "mallory", tc.signsIn)
			if err != nil || id.Role != tc.role {
				t.Errorf("account = %+v, %v; want %q signing in as %s", id, err, tc.signsIn, tc.role)
			}
			left, err := tokens.List(t.Context())
			if err != nil {
				t.Fatalf("tokens: %v", err)
			}
			if purged := len(left) == 0; purged != tc.tokensPurged {
				t.Errorf("tokens purged = %v, want %v", purged, tc.tokensPurged)
			}
		})
	}
}

// TestCreateUserNeverOverwrites races two creations of one name.
func TestCreateUserNeverOverwrites(t *testing.T) {
	t.Parallel()
	db := openMigratedTestDB(t, "users.db")
	users := sqlitestore.NewUserStore(db)
	router := accountsRouter(t, db, nil, auth.NewSessionStore())
	other, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := other.ExecContext(t.Context(),
		`INSERT INTO users (subject, password_hash, role, created_at, updated_at)
		 VALUES ('anna', ?, 'admin', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, bcryptOf(t, "first")); err != nil {
		t.Fatalf("insert: %v", err)
	}
	rr := httptest.NewRecorder()
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		router.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/users",
			strings.NewReader(`{"username":"Anna","password":"second-password","role":"viewer"}`)))
	}()
	time.Sleep(300 * time.Millisecond)
	if err := other.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	<-answered
	if rr.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409", rr.Code)
	}
	if id, err := users.AuthenticateBasic(t.Context(), "anna", "first"); err != nil || id.Role != auth.RoleAdmin {
		t.Errorf("the first account = %+v, %v; want it unchanged", id, err)
	}
}
