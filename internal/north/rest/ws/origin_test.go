// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
)

// wsHandshakeStatus performs a raw WebSocket upgrade handshake against server,
// optionally sending an Origin header (when origin != ""), and returns the
// HTTP status code of the server's response.
func wsHandshakeStatus(t *testing.T, server *httptest.Server, origin string) int {
	t.Helper()
	return wsHandshakeStatusWithHeaders(t, server, origin, nil)
}

// wsHandshakeStatusWithHeaders is wsHandshakeStatus with additional request
// headers (e.g. X-Forwarded-Host to simulate a reverse proxy that rewrites the
// upstream Host).
func wsHandshakeStatusWithHeaders(t *testing.T, server *httptest.Server, origin string, extra map[string]string) int {
	t.Helper()
	wsURL, _ := url.Parse(server.URL)
	conn, err := net.Dial("tcp", wsURL.Host)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	var req strings.Builder
	req.WriteString("GET /ws HTTP/1.1\r\n")
	req.WriteString("Host: " + wsURL.Host + "\r\n")
	req.WriteString("Upgrade: websocket\r\n")
	req.WriteString("Connection: Upgrade\r\n")
	req.WriteString("Sec-WebSocket-Key: " + genWSKey(t) + "\r\n")
	req.WriteString("Sec-WebSocket-Version: 13\r\n")
	if origin != "" {
		req.WriteString("Origin: " + origin + "\r\n")
	}
	for k, v := range extra {
		req.WriteString(k + ": " + v + "\r\n")
	}
	req.WriteString("\r\n")
	if _, err := conn.Write([]byte(req.String())); err != nil {
		t.Fatalf("write handshake: %v", err)
	}

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read handshake response: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// TestWSHandlerOriginAllowlist pins the CSRF Origin policy: with a non-empty
// allowlist a matching Origin upgrades and a mismatched Origin is rejected,
// while a request carrying no Origin (a non-browser API-token client) is
// allowed through — browsers always attach an Origin to WS handshakes, so an
// absent Origin cannot be a forged cross-site request.
func TestWSHandlerOriginAllowlist(t *testing.T) {
	t.Parallel()
	hub, _, _, _, _, _ := newTestHub(t)
	const allowed = "http://localhost:9999"
	server := httptest.NewServer(Handler(hub, nil, []string{allowed}))
	t.Cleanup(server.Close)

	tests := []struct {
		name   string
		origin string
		want   int
	}{
		{name: "missing origin is allowed (non-browser client)", origin: "", want: http.StatusSwitchingProtocols},
		{name: "matching origin is allowed", origin: allowed, want: http.StatusSwitchingProtocols},
		{name: "mismatched origin is rejected", origin: "http://evil.example", want: http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := wsHandshakeStatus(t, server, tc.origin); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestOriginAllowlistIsDerivedOnceForBothGates pins that the WebSocket
// handshake gate and the CORS middleware — both fed the same configured
// allowed-origins list — accept the same operator spelling. While each derived
// its own lookup key, an entry copied out of a browser address bar
// ("https://ha.example.com/") passed the handshake but was missed by CORS, so
// the live socket worked while every cross-origin REST call was blocked by the
// browser with nothing logged on the daemon side.
func TestOriginAllowlistIsDerivedOnceForBothGates(t *testing.T) {
	t.Parallel()
	const (
		configured    = "https://ha.example.com/"
		browserOrigin = "https://ha.example.com"
	)

	hub, _, _, _, _, _ := newTestHub(t)
	server := httptest.NewServer(Handler(hub, nil, []string{configured}))
	t.Cleanup(server.Close)
	if got := wsHandshakeStatus(t, server, browserOrigin); got != http.StatusSwitchingProtocols {
		t.Fatalf("websocket handshake: status = %d, want %d", got, http.StatusSwitchingProtocols)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/devices", http.NoBody)
	req.Header.Set("Origin", browserOrigin)
	middleware.CORS(middleware.CORSConfig{Origins: []string{configured}})(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
	).ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != browserOrigin {
		t.Fatalf("CORS Access-Control-Allow-Origin = %q, want %q", got, browserOrigin)
	}
}

// TestWSHandlerSameOriginAllowed pins that a same-origin handshake (the
// Origin's host equals the request Host) is accepted even when that origin
// is NOT in the allow-list — same-origin is never a CSRF vector, so the
// SPA connects on whatever authority the daemon is reached on, not just the
// localhost self-origin the allow-list derives.
func TestWSHandlerSameOriginAllowed(t *testing.T) {
	t.Parallel()
	hub, _, _, _, _, _ := newTestHub(t)
	// Allow-list deliberately excludes the server's own origin.
	server := httptest.NewServer(Handler(hub, nil, []string{"http://localhost:9999"}))
	t.Cleanup(server.Close)

	wsURL, _ := url.Parse(server.URL)
	sameOrigin := "http://" + wsURL.Host // host matches the request Host header
	if got := wsHandshakeStatus(t, server, sameOrigin); got != http.StatusSwitchingProtocols {
		t.Fatalf("same-origin handshake: status = %d, want %d", got, http.StatusSwitchingProtocols)
	}
}

// TestWSHandlerForwardedHostAllowed pins the reverse-proxy case: the browser's
// Origin identifies the external authority (e.g. https://loom.example) while a
// proxy rewrites the request Host to the internal upstream, so the naive
// Origin==Host same-origin check fails. When the proxy records the external
// host in X-Forwarded-Host and that matches the Origin's host, the handshake is
// same-origin and must be allowed even though the external origin is not in the
// allow-list. Without this the SPA's live WebSocket 403s in a reconnect loop
// behind any proxy that does not preserve the original Host header.
func TestWSHandlerForwardedHostAllowed(t *testing.T) {
	t.Parallel()
	hub, _, _, _, _, _ := newTestHub(t)
	// Allow-list excludes the external origin — only X-Forwarded-Host makes it
	// same-origin.
	server := httptest.NewServer(Handler(hub, nil, []string{"http://localhost:9999"}))
	t.Cleanup(server.Close)

	const externalHost = "loom.example"
	got := wsHandshakeStatusWithHeaders(t, server,
		"https://"+externalHost,
		map[string]string{"X-Forwarded-Host": externalHost})
	if got != http.StatusSwitchingProtocols {
		t.Fatalf("proxy-forwarded same-origin handshake: status = %d, want %d", got, http.StatusSwitchingProtocols)
	}

	// A genuinely cross-site page still fails: its Origin matches neither the
	// request Host nor the proxy's X-Forwarded-Host.
	cross := wsHandshakeStatusWithHeaders(t, server,
		"https://evil.example",
		map[string]string{"X-Forwarded-Host": externalHost})
	if cross != http.StatusForbidden {
		t.Fatalf("cross-site handshake behind proxy: status = %d, want %d", cross, http.StatusForbidden)
	}
}

// TestWSHandlerAuthorizationHeaderExemptsOriginCheck pins that a handshake
// carrying a non-empty Bearer token (e.g. injected by the remote-proxy add-on,
// which strips the session cookie) skips the Origin allow-list entirely: a
// browser never attaches a bearer token by itself, so the handshake is not a
// CSRF vector and the browser's external Origin need not be reconciled with the
// daemon's internal Host across a proxy chain. Cookie-path handshakes (no
// Authorization) keep the CSRF protection.
func TestWSHandlerAuthorizationHeaderExemptsOriginCheck(t *testing.T) {
	t.Parallel()
	hub, _, _, _, _, _ := newTestHub(t)
	server := httptest.NewServer(Handler(hub, nil, []string{"http://localhost:9999"}))
	t.Cleanup(server.Close)

	got := wsHandshakeStatusWithHeaders(t, server,
		"https://evil.example",
		map[string]string{"Authorization": "Bearer tok"})
	if got != http.StatusSwitchingProtocols {
		t.Fatalf("bearer-authenticated cross-origin handshake: status = %d, want %d", got, http.StatusSwitchingProtocols)
	}

	// Same handshake without Authorization stays rejected (cookie CSRF path).
	if got := wsHandshakeStatus(t, server, "https://evil.example"); got != http.StatusForbidden {
		t.Fatalf("cookie-path cross-origin handshake: status = %d, want %d", got, http.StatusForbidden)
	}
}

// TestWSHandlerBasicAuthDoesNotExemptOriginCheck pins the boundary of that
// exemption. Basic credentials are ambient authority once the browser has
// cached them for this origin: it replays the Authorization header on
// handshakes any other site triggers, exactly like a session cookie. A
// cross-origin Basic handshake must therefore still face the allow-list, and a
// malformed or empty Bearer header must not buy the exemption either.
func TestWSHandlerBasicAuthDoesNotExemptOriginCheck(t *testing.T) {
	t.Parallel()
	hub, _, _, _, _, _ := newTestHub(t)
	server := httptest.NewServer(Handler(hub, nil, []string{"http://localhost:9999"}))
	t.Cleanup(server.Close)

	for _, tc := range []struct {
		name  string
		value string
	}{
		{"basic", "Basic dXNlcjpwYXNz"},
		{"empty bearer", "Bearer "},
		{"bearer without token", "Bearer"},
	} {
		got := wsHandshakeStatusWithHeaders(t, server,
			"https://evil.example",
			map[string]string{"Authorization": tc.value})
		if got != http.StatusForbidden {
			t.Errorf("%s cross-origin handshake: status = %d, want %d", tc.name, got, http.StatusForbidden)
		}
	}

	// A same-origin Basic handshake is not a cross-site vector and stays allowed.
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	if got := wsHandshakeStatusWithHeaders(t, server, "http://"+u.Host,
		map[string]string{"Authorization": "Basic dXNlcjpwYXNz"}); got != http.StatusSwitchingProtocols {
		t.Fatalf("same-origin basic handshake: status = %d, want %d", got, http.StatusSwitchingProtocols)
	}
}

// TestWSHandlerOriginCheckFollowsTheLogin pins that a login that came from a
// cookie is held to the Origin check whatever header is next to it.
func TestWSHandlerOriginCheckFollowsTheLogin(t *testing.T) {
	t.Parallel()
	for scheme, want := range map[auth.Scheme]int{
		auth.SchemeBearer: http.StatusSwitchingProtocols, auth.SchemeSession: http.StatusForbidden, auth.SchemeIngress: http.StatusForbidden,
	} {
		hub, _, _, _, _, _ := newTestHub(t)
		h := Handler(hub, nil, []string{"http://localhost:9999"})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), auth.Identity{Subject: "anna", Scheme: scheme})))
		}))
		t.Cleanup(server.Close)
		got := wsHandshakeStatusWithHeaders(t, server, "https://evil.example", map[string]string{"Authorization": "Bearer junk"})
		if got != want {
			t.Errorf("signed in by %s: status = %d, want %d", scheme, got, want)
		}
	}
}

// TestWSHandlerChecksTheOriginWithoutAList pins that an empty list allows the
// daemon's own origin only, and that nil alone switches the check off.
func TestWSHandlerChecksTheOriginWithoutAList(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		list []string
		want int
	}{{[]string{}, http.StatusForbidden}, {nil, http.StatusSwitchingProtocols}} {
		hub, _, _, _, _, _ := newTestHub(t)
		server := httptest.NewServer(Handler(hub, nil, tc.list))
		t.Cleanup(server.Close)
		if got := wsHandshakeStatusWithHeaders(t, server, "https://other.example", nil); got != tc.want {
			t.Errorf("list %#v, foreign origin: status = %d, want %d", tc.list, got, tc.want)
		}
		if got := wsHandshakeStatusWithHeaders(t, server, server.URL, nil); got != http.StatusSwitchingProtocols {
			t.Errorf("list %#v, own origin: status = %d", tc.list, got)
		}
	}
}
