// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// TestLoginLimitCountsForTheClientBehindATrustedProxy pins whom an attempt is
// counted for: a header counts only from a trusted proxy, and of it only what
// a trusted proxy wrote.
func TestLoginLimitCountsForTheClientBehindATrustedProxy(t *testing.T) {
	t.Parallel()
	limiter := NewLoginRateLimiter(netip.MustParsePrefix("10.0.0.1/32"), netip.MustParsePrefix("10.1.0.0/24"),
		netip.MustParsePrefix("fd00::/64"))
	for name, c := range map[string]struct {
		peer    string
		headers []string
		want    string
	}{
		"no proxy":                     {"192.0.2.7:1", nil, "192.0.2.7"},
		"header from anybody":          {"192.0.2.7:1", []string{"198.51.100.1"}, "192.0.2.7"},
		"proxy names the client":       {"10.0.0.1:1", []string{"198.51.100.1"}, "198.51.100.1"},
		"client wrote a header itself": {"10.0.0.1:1", []string{"203.0.113.9, 198.51.100.1"}, "198.51.100.1"},
		"in a header of its own":       {"10.0.0.1:1", []string{"203.0.113.9", "198.51.100.1"}, "198.51.100.1"},
		"two proxies":                  {"10.0.0.1:1", []string{"203.0.113.9, 198.51.100.1, 10.1.0.4"}, "198.51.100.1"},
		"proxy without a header":       {"10.0.0.1:1", nil, "10.0.0.1"},
		"no address in the header":     {"10.0.0.1:1", []string{"198.51.100.1, unknown"}, "10.0.0.1"},
		"only proxies in the header":   {"10.0.0.1:1", []string{"10.1.0.4"}, "10.1.0.4"},
		"client with its port":         {"10.0.0.1:1", []string{"198.51.100.1:5678"}, "198.51.100.1"},
		"IPv6 client with its port":    {"10.0.0.1:1", []string{"[2001:db8::5]:5678"}, "2001:db8::5"},
		"IPv6 proxy and client":        {"[fd00::1]:1", []string{"2001:db8::5"}, "2001:db8::5"},
		"IPv4 written as IPv6":         {"[::ffff:10.0.0.1]:1", []string{"::ffff:198.51.100.1"}, "198.51.100.1"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
		req.RemoteAddr = c.peer
		for _, h := range c.headers {
			req.Header.Add("X-Forwarded-For", h)
		}
		if got := limiter.clientIP(req); got != c.want {
			t.Errorf("%s: counted for %s, want %s", name, got, c.want)
		}
		if got := limiter.WithOwnBudget().clientIP(req); got != c.want {
			t.Errorf("%s, own budget: counted for %s, want %s", name, got, c.want)
		}
	}
}
