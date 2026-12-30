// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"encoding/json"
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

// interruptedUsers is a user store whose first check of a password is
// overtaken: the record has been read and the password compared, and before
// the answer reaches the login handler, meanwhile runs.
type interruptedUsers struct {
	auth.UserStore
	meanwhile func()
}

func (u *interruptedUsers) AuthenticateBasic(ctx context.Context, username, password string) (auth.Identity, error) {
	id, err := u.UserStore.AuthenticateBasic(ctx, username, password)
	if f := u.meanwhile; f != nil {
		u.meanwhile = nil
		f()
	}
	return id, err
}

// accountsRouter serves the login and the user administration over one SQLite
// database, with the revoker the composition root builds.
func accountsRouter(t *testing.T, db *sql.DB, login auth.UserStore, sessions *auth.SessionStore) http.Handler {
	t.Helper()
	users := sqlitestore.NewUserStore(db)
	return rest.NewRouter(rest.Deps{
		StartedAt:      time.Now(),
		Auth:           &handlers.AuthDeps{Sessions: sessions, LoginUsers: login},
		AuthResolve:    auth.SessionMiddleware(sessions),
		UserAdmin:      users,
		SessionRevoker: restMountDeps{sessions: sessions, wsHub: ws.NewHub()}.credentialRevoker(),
	})
}

// TestLoginOvertakenByAnAccountChange changes the account while its login is
// being checked. The change revokes the account's sessions, and the one the
// login is about to issue is not among them yet.
func TestLoginOvertakenByAnAccountChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, method, body string
		wantStatus         int
		wantRole           auth.Role
	}{
		{"demoted", http.MethodPatch, `{"role":"viewer"}`, http.StatusOK, auth.RoleViewer},
		{"new password", http.MethodPatch, `{"password":"another-password"}`, http.StatusUnauthorized, ""},
		{"deleted", http.MethodDelete, "", http.StatusUnauthorized, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := openMigratedTestDB(t, "login.db")
			users := sqlitestore.NewUserStore(db)
			for _, name := range []string{"admin", "markus"} {
				if err := users.Put(t.Context(), name, "a-password", auth.RoleAdmin); err != nil {
					t.Fatalf("put %s: %v", name, err)
				}
			}
			sessions := auth.NewSessionStore()
			login := &interruptedUsers{UserStore: users}
			router := accountsRouter(t, db, login, sessions)
			login.meanwhile = func() {
				rr := httptest.NewRecorder()
				router.ServeHTTP(rr, httptest.NewRequest(tc.method, "/api/v1/users/markus", strings.NewReader(tc.body)))
				if rr.Code != http.StatusNoContent {
					t.Errorf("%s /users/markus = %d, want 204", tc.method, rr.Code)
				}
			}

			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
				strings.NewReader(`{"username":"markus","password":"a-password"}`)))
			if rr.Code != tc.wantStatus {
				t.Fatalf("login = %d, want %d body=%s", rr.Code, tc.wantStatus, rr.Body.String())
			}
			if tc.wantStatus != http.StatusOK {
				if got := rr.Result().Cookies(); len(got) != 0 {
					t.Errorf("refused login set %d cookies", len(got))
				}
				return
			}
			var body struct{ Role auth.Role }
			if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			sess := sessions.Lookup(rr.Result().Cookies()[0].Value)
			if sess == nil || sess.Identity.Role != tc.wantRole || body.Role != tc.wantRole {
				t.Errorf("session = %+v, answer role %q; want %q in both", sess, body.Role, tc.wantRole)
			}
		})
	}
}

// storedSessionIDs returns what the next boot would load.
func storedSessionIDs(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := sqlitestore.NewAuthSessionStore(db).LoadActiveSessions(t.Context(), time.Now())
	if err != nil {
		t.Fatalf("load sessions: %v", err)
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

// TestLogoutSurvivesARestartAfterAFailedDelete logs out while the database
// refuses the delete, and stops the daemon's sweep once it works again. The
// row would otherwise come back as a live session with the next boot.
func TestLogoutSurvivesARestartAfterAFailedDelete(t *testing.T) {
	t.Parallel()
	db := openMigratedTestDB(t, "sessions.db")
	sessions := buildSessionStore(sqlitestore.NewAuthSessionStore(db), discardTestLogger(), auth.SessionStoreOptions{})
	stopSweep := startSessionPurge(t.Context(), sessions, discardTestLogger(), time.Hour)
	router := accountsRouter(t, db, nil, sessions)

	sess, err := sessions.Issue(auth.Identity{Subject: "markus", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TRIGGER refuse BEFORE DELETE ON auth_sessions BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", http.NoBody)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sess.Cookie})
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("logout = %d, want 204", rr.Code)
	}
	if !slices.Contains(storedSessionIDs(t, db), sess.ID) {
		t.Fatal("the delete went through; the test cannot prove anything")
	}
	exec(`DROP TRIGGER refuse`)

	stopSweep()
	if slices.Contains(storedSessionIDs(t, db), sess.ID) {
		t.Error("the logged-out session is still stored and the next boot loads it")
	}
}

// TestAccountChangeTakesItsStoredSessionsAlong pins that an account change
// and the end of the account's stored sessions are one commit: no revocation
// runs here, as if the daemon stopped right after the write.
func TestAccountChangeTakesItsStoredSessionsAlong(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(context.Context, *sqlitestore.UserStore) error{
		"role": func(ctx context.Context, u *sqlitestore.UserStore) error {
			_, err := u.Update(ctx, "markus", sqlitestore.UserChange{Role: auth.RoleViewer})
			return err
		},
		"password": func(ctx context.Context, u *sqlitestore.UserStore) error {
			_, err := u.Update(ctx, "markus", sqlitestore.UserChange{Password: "another-password"})
			return err
		},
		"deletion": func(ctx context.Context, u *sqlitestore.UserStore) error { return u.Delete(ctx, "markus") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := openMigratedTestDB(t, "sessions.db")
			users := sqlitestore.NewUserStore(db)
			for _, u := range []string{"admin", "markus"} {
				if err := users.Put(t.Context(), u, "a-password", auth.RoleAdmin); err != nil {
					t.Fatalf("put %s: %v", u, err)
				}
			}
			sessions := buildSessionStore(sqlitestore.NewAuthSessionStore(db), discardTestLogger(), auth.SessionStoreOptions{})
			var kept []string
			for _, id := range []auth.Identity{
				{Subject: "markus", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin},
				{Subject: "markus", Scheme: auth.SchemeOIDC, Role: auth.RoleAdmin},
				{Subject: "admin", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin},
			} {
				sess, err := sessions.Issue(id)
				if err != nil {
					t.Fatalf("issue: %v", err)
				}
				if id.Subject == "admin" || id.Scheme == auth.SchemeOIDC {
					kept = append(kept, sess.ID)
				}
			}
			if err := change(t.Context(), users); err != nil {
				t.Fatalf("change: %v", err)
			}
			got := storedSessionIDs(t, db)
			slices.Sort(got)
			slices.Sort(kept)
			if !slices.Equal(got, kept) {
				t.Errorf("stored sessions = %v, want those of the others %v", got, kept)
			}
		})
	}
}

// TestOwnPasswordChangeKeepsTheOwnStoredSession is the other side: the
// session the change was made from is meant to live on, also after a restart.
func TestOwnPasswordChangeKeepsTheOwnStoredSession(t *testing.T) {
	t.Parallel()
	db := openMigratedTestDB(t, "sessions.db")
	users := sqlitestore.NewUserStore(db)
	if err := users.Put(t.Context(), "admin", "a-password", auth.RoleAdmin); err != nil {
		t.Fatalf("put: %v", err)
	}
	sessions := buildSessionStore(sqlitestore.NewAuthSessionStore(db), discardTestLogger(), auth.SessionStoreOptions{})
	router := rest.NewRouter(rest.Deps{
		StartedAt:      time.Now(),
		Auth:           &handlers.AuthDeps{Sessions: sessions},
		AuthResolve:    auth.SessionMiddleware(sessions),
		SelfPassword:   users,
		SessionRevoker: restMountDeps{sessions: sessions, wsHub: ws.NewHub()}.credentialRevoker(),
	})
	sids := make([]string, 0, 2)
	for range 2 {
		sess, err := sessions.Issue(auth.Identity{Subject: "admin", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
		if err != nil {
			t.Fatalf("issue: %v", err)
		}
		sids = append(sids, sess.Cookie)
	}
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me/password",
		strings.NewReader(`{"current_password":"a-password","new_password":"another-password"}`))
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sids[0]})
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("password change = %d, want 204 body=%s", rr.Code, rr.Body.String())
	}
	if got := storedSessionIDs(t, db); !slices.Equal(got, []string{auth.SessionID(sids[0])}) {
		t.Errorf("stored sessions = %v, want the caller's own %v", got, sids[:1])
	}
}
