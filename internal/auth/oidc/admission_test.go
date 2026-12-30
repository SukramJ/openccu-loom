// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package oidc

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// TestVerifyIDTokenNeedsARole pins who gets in: somebody whose claim gives a
// role, by its own name or by the mapping, and everybody else only where the
// operator allows it.
func TestVerifyIDTokenNeedsARole(t *testing.T) {
	client, priv, kid, issuer := newVerifyClient(t)
	client.cfg.RoleClaim = "realm.roles"
	client.cfg.RoleMapping = map[string]auth.Role{"Loom-Family": auth.RoleViewer, "loom-ops": auth.RoleOperator, "operator": auth.RoleViewer}
	for _, tc := range []struct {
		name  string
		roles []any
		want  auth.Role // empty: refused
	}{
		{"no role", nil, ""},
		{"an unknown one", []any{"users"}, ""},
		{"admin", []any{"users", "Admin"}, auth.RoleAdmin},
		{"viewer", []any{"viewer"}, auth.RoleViewer},
		{"a mapped group", []any{"loom-family"}, auth.RoleViewer},
		{"the highest of two", []any{"loom-family", "loom-ops"}, auth.RoleOperator},
		{"the mapping wins", []any{"operator"}, auth.RoleViewer},
	} {
		for _, allow := range []bool{false, true} {
			client.cfg.AllowWithoutRole = allow
			// "roles" is not the configured claim and must not count.
			claims, err := client.VerifyIDToken(t.Context(), signJWT(t, priv, kid, map[string]any{
				"iss": issuer, "sub": "alice", "aud": "openccu-loom", "exp": time.Now().Unix() + 3600,
				"roles": []any{"admin"}, "role": "admin", "realm": map[string]any{"roles": tc.roles},
			}))
			if tc.want == "" && !allow {
				if !errors.Is(err, ErrNoRole) {
					t.Errorf("%s: err = %v, want ErrNoRole", tc.name, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s, allowed %t: %v", tc.name, allow, err)
				continue
			}
			want := tc.want
			if want == "" {
				want = auth.RoleViewer
			}
			if got := client.IdentityFrom(claims).Role; got != want {
				t.Errorf("%s, allowed %t: role = %q, want %q", tc.name, allow, got, want)
			}
		}
	}
}

// TestProviderAnswersAreBounded pins that no answer of the provider is read
// whole, and that an error does not repeat it.
func TestProviderAnswersAreBounded(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"issuer":"` + strings.Repeat("x", 2*maxResponseBytes) + `","a":`))
			_, _ = w.Write([]byte(`1}`))
		}))
		t.Cleanup(srv.Close)
		_, err := Discover(t.Context(), srv.Client(), srv.URL)
		if err == nil || !strings.Contains(err.Error(), "unexpected EOF") && status == http.StatusOK || len(err.Error()) > 1000 {
			text := ""
			if err != nil {
				text = err.Error()[:min(len(err.Error()), 200)]
			}
			t.Errorf("status %d: %s", status, text)
		}
	}
}

// TestProviderRedirectToPlainHTTPIsRefused pins that a redirect is held to
// the rule the configured address is held to.
func TestProviderRedirectToPlainHTTPIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://idp.invalid/x", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, err := New(t.Context(), Config{Issuer: srv.URL, ClientID: "c", RedirectURL: "http://localhost/cb"}, srv.Client())
	if err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Errorf("err = %v, want the refusal of plain http", err)
	}
}
