// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// loginLimitsRig is the REST phase as the daemon wires it, over a database
// with the administrator anna and a viewer token that carries her name.
type loginLimitsRig struct {
	h        http.Handler
	sessions *auth.SessionStore
	log      *audit.Buffer
}

const limitsToken = "viewer-token-of-the-limits-test"

func newLoginLimitsRig(t *testing.T) loginLimitsRig {
	t.Helper()
	db := openMigratedTestDB(t, "limits.db")
	users := sqlitestore.NewUserStore(db)
	if err := users.Put(t.Context(), "anna", "anna-pass", auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	tokens := auth.NewMemoryTokenStore(map[string]auth.Identity{
		limitsToken: {Subject: "anna", Role: auth.RoleViewer},
	})
	buf := audit.NewBuffer(100)
	sessions := auth.NewSessionStore()
	limiter := middleware.NewLoginRateLimiter()
	w := wireREST(t.Context(), restWiringDeps{
		cfg: config.Default(), logger: discardTestLogger(), auditDB: db, auditRec: buf,
		sqUsers: users, sqTokens: sqlitestore.NewTokenStore(db), sqCentrals: sqlitestore.NewCentralsStore(db),
		users: auth.NewMemoryUserStore(), tokens: tokens,
		sessions: sessions, sessionResolve: auth.SessionMiddleware(sessions),
	})
	w.authMw.BasicThrottle = limiter
	return loginLimitsRig{sessions: sessions, log: buf, h: rest.NewRouter(rest.Deps{
		StartedAt: time.Now(), Auth: w.auth, AuthResolve: w.authResolve, AuthRequire: w.authMw.Require,
		RequireAdmin:   func(h http.Handler) http.Handler { return w.authMw.RequireRole(auth.RoleAdmin, h) },
		LoginRateLimit: limiter, SelfPassword: users, AuditRecorder: buf,
		SessionRevoker: restMountDeps{sessions: sessions, wsHub: ws.NewHub()}.credentialRevoker(),
	})}
}

func (rig loginLimitsRig) do(from, method, path, body string, set func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = from
	if set != nil {
		set(req)
	}
	rr := httptest.NewRecorder()
	rig.h.ServeHTTP(rr, req)
	return rr
}

func (rig loginLimitsRig) login(from, password string) int {
	return rig.do(from, http.MethodPost, "/auth/login",
		fmt.Sprintf(`{"username":"Anna","password":%q}`, password), nil).Code
}

func (rig loginLimitsRig) basic(from, password string) int {
	return rig.do(from, http.MethodGet, "/auth/me", "", func(r *http.Request) { r.SetBasicAuth("anna", password) }).Code
}

func (rig loginLimitsRig) cookieOf(t *testing.T, id auth.Identity) func(*http.Request) {
	t.Helper()
	sess, err := rig.sessions.Issue(id)
	if err != nil {
		t.Fatal(err)
	}
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sess.Cookie}) }
}

// TestManyAddressesDoNotBuyMoreGuesses pins that wrong passwords for one
// account run into a limit whatever addresses they come from, over the form
// and over HTTP Basic, and that the right password is then refused as well.
func TestManyAddressesDoNotBuyMoreGuesses(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		address func(i int) string
		try     func(loginLimitsRig, string, string) int
	}{
		"form, IPv4":             {func(i int) string { return fmt.Sprintf("10.0.%d.1:1", i) }, loginLimitsRig.login},
		"basic, IPv4":            {func(i int) string { return fmt.Sprintf("10.0.%d.1:1", i) }, loginLimitsRig.basic},
		"form, many IPv6 nets":   {func(i int) string { return fmt.Sprintf("[2001:db8:%x::1]:1", i) }, loginLimitsRig.login},
		"basic, one IPv6 subnet": {func(i int) string { return fmt.Sprintf("[2001:db8::%x]:1", i+1) }, loginLimitsRig.basic},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newLoginLimitsRig(t)
			checked := 0
			for i := range 100 {
				if tc.try(rig, tc.address(i), "wrong") == http.StatusUnauthorized {
					checked++
				}
			}
			if checked > 45 {
				t.Errorf("%d of 100 wrong passwords were checked", checked)
			}
			if got := tc.try(rig, tc.address(200), "anna-pass"); got != http.StatusTooManyRequests {
				t.Errorf("the right password from a new address = %d, want 429", got)
			}
		})
	}
}

// TestAnAttackDoesNotLockOutAKnownAddress pins that somebody who logged in
// before still gets in from there while the account is under attack.
func TestAnAttackDoesNotLockOutAKnownAddress(t *testing.T) {
	t.Parallel()
	rig := newLoginLimitsRig(t)
	const home = "192.0.2.10:1"
	if got := rig.login(home, "anna-pass"); got != http.StatusOK {
		t.Fatalf("first login = %d", got)
	}
	for i := range 60 {
		rig.login(fmt.Sprintf("10.0.%d.1:1", i), "wrong")
	}
	if got := rig.login("10.9.9.9:1", "anna-pass"); got != http.StatusTooManyRequests {
		t.Fatalf("control: a new address = %d, want 429", got)
	}
	if got := rig.login(home, "anna-pass"); got != http.StatusOK {
		t.Errorf("the known address = %d, want 200", got)
	}
}

// TestOneClientWithAnOldPasswordDoesNotLockTheAccount pins that a single
// address cannot use up the budget of the account.
func TestOneClientWithAnOldPasswordDoesNotLockTheAccount(t *testing.T) {
	t.Parallel()
	limiter := middleware.NewLoginRateLimiter()
	req := func(from string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		r.RemoteAddr = from
		return r
	}
	refused := false
	for range 200 {
		_, wait := limiter.ReserveAccount(req("192.0.2.1:1"), "anna")
		refused = refused || wait > 0
	}
	if !refused {
		t.Error("one address was never refused")
	}
	if _, wait := limiter.ReserveAccount(req("192.0.2.2:1"), "anna"); wait > 0 {
		t.Errorf("another address has to wait %ds", wait)
	}
}

// TestThePasswordChangeIsNoWayToGuess pins that the current password of a
// password change is limited and recorded like a login, and that an API token
// cannot ask about it at all.
func TestThePasswordChangeIsNoWayToGuess(t *testing.T) {
	t.Parallel()
	rig := newLoginLimitsRig(t)
	change := func(from, current string, set func(*http.Request)) int {
		return rig.do(from, http.MethodPatch, "/auth/me/password",
			fmt.Sprintf(`{"current_password":%q,"new_password":"new-pass"}`, current), set).Code
	}
	token := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+limitsToken) }
	if got := change("192.0.2.1:1", "anna-pass", token); got != http.StatusConflict {
		t.Errorf("an API token with the right password = %d, want 409", got)
	}
	session := rig.cookieOf(t, auth.Identity{Subject: "anna", Scheme: auth.SchemeBasic, Role: auth.RoleViewer})
	checked := 0
	for i := range 100 {
		if change(fmt.Sprintf("10.0.%d.1:1", i), "wrong", session) == http.StatusForbidden {
			checked++
		}
	}
	if checked == 0 || checked > 45 {
		t.Errorf("%d of 100 wrong passwords were checked, want a few", checked)
	}
	sameAddress := 0
	rig = newLoginLimitsRig(t)
	session = rig.cookieOf(t, auth.Identity{Subject: "anna", Scheme: auth.SchemeBasic, Role: auth.RoleViewer})
	for range 20 {
		if change("192.0.2.1:1", "wrong", session) == http.StatusForbidden {
			sameAddress++
		}
	}
	if sameAddress == 0 || sameAddress > 9 {
		t.Errorf("%d of 20 wrong passwords from one address were checked, want the login's burst", sameAddress)
	}
	if !slices.ContainsFunc(rig.log.List(100), func(e audit.Entry) bool {
		return e.User == "anna" && e.Action == audit.ActionLoginFailed && e.Note == "method=password_change"
	}) {
		t.Errorf("no failed login recorded: %+v", rig.log.List(100))
	}
}

// TestAPasswordChangeWithoutAWrongPasswordCostsNothing pins that neither an
// empty request nor a right password uses up the budget of the address, which
// would refuse the valid HTTP Basic requests of the same address.
func TestAPasswordChangeWithoutAWrongPasswordCostsNothing(t *testing.T) {
	t.Parallel()
	rig := newLoginLimitsRig(t)
	const from = "192.0.2.1:1"
	session := rig.cookieOf(t, auth.Identity{Subject: "anna", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
	for i := range 20 {
		body, want := `{}`, http.StatusBadRequest
		if i%2 == 1 {
			body, want = `{"current_password":"anna-pass","new_password":"anna-pass"}`, http.StatusNoContent
		}
		if got := rig.do(from, http.MethodPatch, "/auth/me/password", body, session).Code; got != want {
			t.Fatalf("request %d = %d, want %d", i, got, want)
		}
	}
	if got := rig.basic(from, "anna-pass"); got != http.StatusOK {
		t.Errorf("valid HTTP Basic afterwards = %d, want 200", got)
	}
}

// TestAnAdminEndsTheSessionsOfAProviderAccount pins that the sessions of
// somebody the CCU or the identity provider signed in can be listed and ended
// here, although they have no account, and that a namesake keeps theirs.
func TestAnAdminEndsTheSessionsOfAProviderAccount(t *testing.T) {
	t.Parallel()
	rig := newLoginLimitsRig(t)
	const from = "192.0.2.1:1"
	admin := rig.cookieOf(t, auth.Identity{Subject: "anna", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
	oidc := rig.cookieOf(t, auth.Identity{Subject: "bob", Scheme: auth.SchemeOIDC, Role: auth.RoleAdmin})
	ccu := rig.cookieOf(t, auth.Identity{Subject: "bob", Scheme: auth.SchemeBasic, Role: auth.RoleViewer})
	me := func(set func(*http.Request)) int { return rig.do(from, http.MethodGet, "/auth/me", "", set).Code }
	end := func(set func(*http.Request), scheme string) int {
		q := url.Values{"scheme": {scheme}, "subject": {"bob"}}
		return rig.do(from, http.MethodDelete, "/auth/sessions?"+q.Encode(), "", set).Code
	}

	if got := rig.do(from, http.MethodGet, "/auth/sessions", "", admin).Body.String(); strings.Count(got, `"subject":"bob"`) != 2 {
		t.Errorf("sessions = %s, want bob twice, once per provider", got)
	}
	if got := end(ccu, "oidc"); got != http.StatusForbidden {
		t.Errorf("a viewer ending sessions = %d, want 403", got)
	}
	if got := end(admin, "oidc"); got != http.StatusOK {
		t.Fatalf("end the oidc sessions = %d", got)
	}
	if a, b := me(oidc), me(ccu); a != http.StatusUnauthorized || b != http.StatusOK {
		t.Errorf("after ending oidc: oidc=%d ccu=%d, want 401 and 200", a, b)
	}
	if got := end(admin, "session"); got != http.StatusOK {
		t.Fatalf("end the ccu sessions = %d", got)
	}
	if got := me(ccu); got != http.StatusUnauthorized {
		t.Errorf("ccu session = %d, want 401", got)
	}
	if got := end(admin, "bearer"); got != http.StatusBadRequest {
		t.Errorf("unknown scheme = %d, want 400", got)
	}
}

// TestStoredSessionsEndWithTheirProvider pins that a start drops the stored
// sessions whose way of logging in was switched off, for good.
func TestStoredSessionsEndWithTheirProvider(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		oidc, ccu bool
		want      []string
	}{
		"both on":  {true, true, []string{"anna", "carl", "olga"}},
		"oidc off": {false, true, []string{"anna", "carl"}},
		"ccu off":  {true, false, []string{"anna", "olga"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := openMigratedTestDB(t, "sessions.db")
			users := sqlitestore.NewUserStore(db)
			if err := users.Put(t.Context(), "anna", "anna-pass", auth.RoleAdmin); err != nil {
				t.Fatal(err)
			}
			persist := sqlitestore.NewAuthSessionStore(db)
			before := buildSessionStore(persist, discardTestLogger(), auth.SessionStoreOptions{})
			for subject, scheme := range map[string]auth.Scheme{
				"anna": auth.SchemeBasic, "carl": auth.SchemeBasic, "olga": auth.SchemeOIDC,
			} {
				if _, err := before.Issue(auth.Identity{Subject: subject, Scheme: scheme, Role: auth.RoleViewer}); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.Default()
			cfg.North.REST.Auth.OIDC.Enabled = tc.oidc
			cfg.North.REST.Auth.CCU.Enabled = &tc.ccu
			got := make([]string, 0, len(tc.want))
			for _, p := range buildAuthStores(cfg, ws.NewHub(), persist, users, discardTestLogger()).sessions.Principals() {
				got = append(got, p.Subject)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("signed in after the start = %v, want %v", got, tc.want)
			}
			left, err := persist.LoadActiveSessions(t.Context(), time.Now())
			if err != nil || len(left) != len(tc.want) {
				t.Errorf("stored sessions = %d (err %v), want %d", len(left), err, len(tc.want))
			}
		})
	}
}
