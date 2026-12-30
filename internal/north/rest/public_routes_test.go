// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
)

// TestOpenRoutesLeaveTheLoginBudgetAlone pins that requests a web page can
// make a visitor's browser send do not use up the visitor's login attempts,
// and that these routes have a limit all the same.
func TestOpenRoutesLeaveTheLoginBudgetAlone(t *testing.T) {
	t.Parallel()
	router := NewRouter(Deps{
		LoginRateLimit: middleware.NewLoginRateLimiter(),
		OIDC:           &handlers.OIDCDeps{},
		Auth: &handlers.AuthDeps{
			Users: auth.NewMemoryUserStore(), Sessions: auth.NewSessionStore(),
		},
	})
	send := func(method, path, origin string) int {
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(`{"username":"a","password":"b"}`))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w.Code
	}
	var pages, started int
	for range 20 {
		if send(http.MethodPost, "/pairing", "http://page.example") == http.StatusForbidden {
			pages++
		}
		if send(http.MethodGet, "/auth/oidc/start", "") == http.StatusTooManyRequests {
			started++
		}
	}
	if pages != 20 || started == 0 {
		t.Errorf("%d of 20 pages refused as such, %d single sign-ons limited", pages, started)
	}
	if got := send(http.MethodPost, "/pairing", ""); got == http.StatusTooManyRequests {
		t.Error("the pages used up the budget of the pairing")
	}
	if got := send(http.MethodPost, "/auth/login", ""); got == http.StatusTooManyRequests {
		t.Error("the other routes used up the budget of the login")
	}
}

// TestForwardedHostNeedsAnUpstreamAddress pins where X-Forwarded-Host counts:
// not on a request that came under a name of the public DNS, which a page can
// have pointed at this daemon.
func TestForwardedHostNeedsAnUpstreamAddress(t *testing.T) {
	t.Parallel()
	for host, taken := range map[string]bool{
		"127.0.0.1:8119": true, "[::1]:8119": true, "openccu-loom:8119": true, "loom.local": true,
		"Loom.Example.org:8119": true, "evil.example": false, "evil.example.": false, "loom.example.org.evil.example": false,
	} {
		got := ""
		h := forwardedHost([]string{"loom.example.org"}, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Host }))
		r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		r.Host = host
		r.Header.Set("X-Forwarded-Host", "ha.example, inner")
		h.ServeHTTP(httptest.NewRecorder(), r)
		want := host
		if taken {
			want = "ha.example"
		}
		if got != want {
			t.Errorf("Host %q: the routes see %q, want %q", host, got, want)
		}
	}
}
