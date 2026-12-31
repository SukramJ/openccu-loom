// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestTrustedProxiesGiveEachClientItsOwnLoginBudget drives
// north.rest.auth.trusted_proxies through the daemon: the attempts of one
// client behind the proxy lock out another one only while the proxy is not
// listed. The test itself is the proxy, on loopback.
func TestTrustedProxiesGiveEachClientItsOwnLoginBudget(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		proxies []string
		want    int
	}{
		"listed":     {[]string{"127.0.0.0/8"}, http.StatusUnauthorized},
		"not listed": {nil, http.StatusTooManyRequests},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := harness.Start(t, harness.Options{AuthMode: harness.AuthSession, TrustedProxies: c.proxies})
			// Another account each time, so its own limit plays no part.
			login := func(client, user string) int {
				t.Helper()
				req, err := h.REST().NewRequest(http.MethodPost, "/api/v1/auth/login",
					strings.NewReader(`{"username":"`+user+`","password":"wrong"}`))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Forwarded-For", client)
				resp, err := h.REST().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				return resp.StatusCode
			}
			spent := false
			for i := range 40 {
				if login("198.51.100.1", "a"+strings.Repeat("x", i)) == http.StatusTooManyRequests {
					spent = true
					break
				}
			}
			if !spent {
				t.Fatal("40 wrong logins in a row were not limited")
			}
			if got := login("198.51.100.2", "b"); got != c.want {
				t.Errorf("the next client's attempt = %d, want %d", got, c.want)
			}
		})
	}
}
