// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package remoteproxy

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// anyTestPeer admits every IPv4 peer, for the tests that are not about who
// may connect: they come from loopback or from httptest's 192.0.2.1.
var anyTestPeer = netip.MustParsePrefix("0.0.0.0/0")

func TestHandlerAnswersOnlyTheSupervisorByDefault(t *testing.T) {
	routes := []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/-/status"},
		{http.MethodGet, "/-/pair/alpha"},
		{http.MethodDelete, "/-/pair/alpha"},
		{http.MethodGet, "/i/alpha/api/v1/devices"},
		{http.MethodPost, "/api/v1/devices"},
	}
	peers := []struct {
		name, addr string
		refused    bool
	}{
		{"Supervisor", "172.30.32.2:40000", false},
		{"Supervisor on a dual-stack listener", "[::ffff:172.30.32.2]:40000", false},
		{"another add-on", "172.30.33.7:40000", true},
		{"a process on the host", "172.30.32.1:40000", true},
		{"loopback", "127.0.0.1:40000", true},
		{"LAN", "192.168.1.5:40000", true},
		{"IPv6", "[fd00::2]:40000", true},
		{"unreadable", "", true},
	}
	for _, instances := range [][]string{{"alpha"}, {"alpha", "beta"}} {
		upstream, capture := newProxyUpstreamFixture(t, nil)
		var opts Options
		for _, n := range instances {
			opts.Instances = append(opts.Instances, Instance{Name: n, URL: upstream.URL, Token: "tok", AllowHTTP: true})
		}
		srv, err := New(opts, quietProxyLogger())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		h := srv.Handler()
		for _, peer := range peers {
			for _, rt := range routes {
				capture.record(&http.Request{})
				req := httptest.NewRequest(rt.method, rt.path, http.NoBody)
				req.RemoteAddr = peer.addr
				// What a peer can claim about itself must not count.
				req.Header.Set("X-Forwarded-For", SupervisorPeer)
				req.Header.Set(ingressPathHeader, "/api/hassio_ingress/abc")
				rw := httptest.NewRecorder()
				h.ServeHTTP(rw, req)

				refused := rw.Code == http.StatusForbidden && strings.Contains(rw.Body.String(), "only through Home Assistant")
				if refused != peer.refused {
					t.Errorf("%d instance(s), %s: %s %s = %d, refused %v, want %v",
						len(instances), peer.name, rt.method, rt.path, rw.Code, refused, peer.refused)
				}
				if peer.refused && capture.Header() != nil {
					t.Errorf("%d instance(s), %s: %s %s reached the instance", len(instances), peer.name, rt.method, rt.path)
				}
			}
		}
	}
}

func TestRefusedPeerIsLoggedOnce(t *testing.T) {
	var out bytes.Buffer
	srv, err := New(Options{Instances: []Instance{{Name: "alpha", URL: "http://127.0.0.1:1"}}},
		slog.New(slog.NewTextHandler(&out, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := srv.Handler()
	for range 5 {
		req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		req.RemoteAddr = "172.30.33.7:40000"
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	if n := strings.Count(out.String(), "peer=172.30.33.7:40000"); n != 1 {
		t.Errorf("refusal logged %d times, want 1:\n%s", n, out.String())
	}
}

func TestParsePeer(t *testing.T) {
	cases := []struct {
		in, want string
		bad      bool
	}{
		{in: "172.30.32.2", want: "172.30.32.2/32"},
		{in: " 172.30.33.7/23 ", want: "172.30.32.0/23"},
		{in: "::1", want: "::1/128"},
		{in: "::ffff:172.30.32.2", want: "172.30.32.2/32"},
		{in: "::ffff:172.30.32.0/119", bad: true},
		{in: "fe80::1%eth0", bad: true},
		{in: "", bad: true},
		{in: "supervisor", bad: true},
		{in: "172.30.32.0/40", bad: true},
	}
	for _, tc := range cases {
		got, err := ParsePeer(tc.in)
		if tc.bad {
			if err == nil {
				t.Errorf("ParsePeer(%q) = %v, want an error", tc.in, got)
			}
			continue
		}
		if err != nil || got.String() != tc.want {
			t.Errorf("ParsePeer(%q) = %v, %v, want %s", tc.in, got, err, tc.want)
		}
	}
}

// TestRemoteInstanceSeesNothingOfHomeAssistant sends what Home Assistant's
// ingress sends and checks what arrives at the remote instance.
func TestRemoteInstanceSeesNothingOfHomeAssistant(t *testing.T) {
	for _, token := range []string{"", "tok"} {
		upstream, capture := newProxyUpstreamFixture(t, nil)
		proxy := newProxyServerFixture(t, []Instance{
			{Name: "alpha", URL: upstream.URL, Token: token, AllowHTTP: true},
			{Name: "beta", URL: upstream.URL, AllowHTTP: true},
		})
		resp := proxyGet(t, proxy.URL+"/i/alpha/x", map[string]string{
			"Cookie":                     "ingress_session=live; " + auth.CSRFCookieName + "=c; other=y",
			ingressPathHeader:            "/api/hassio_ingress/abc",
			"X-Forwarded-Prefix":         "/api/hassio_ingress/abc",
			"X-Hass-Source":              "core.ingress",
			"X-Remote-User-Id":           "id",
			"X-Remote-User-Name":         "name",
			"X-Remote-User-Display-Name": "display",
			"X-Remote-User-Groups":       "system-admin",
		})
		_ = resp.Body.Close()

		got := capture.Header()
		if c, want := got.Get("Cookie"), auth.CSRFCookieName+"=c"; c != want {
			t.Errorf("token %q: Cookie = %q, want %q", token, c, want)
		}
		if p := got.Get(ingressPathHeader); p != "/api/hassio_ingress/abc/i/alpha" {
			t.Errorf("token %q: %s = %q", token, ingressPathHeader, p)
		}
		for name := range got {
			if strings.HasPrefix(name, "X-Remote-User") || name == "X-Hass-Source" || name == "X-Forwarded-Prefix" {
				t.Errorf("token %q: %s forwarded: %q", token, name, got.Get(name))
			}
		}
	}
}

func TestCookieNamesMatchTheDaemon(t *testing.T) {
	if sessionCookieName != auth.SessionCookieName {
		t.Errorf("sessionCookieName = %q, daemon uses %q", sessionCookieName, auth.SessionCookieName)
	}
	for _, name := range []string{auth.SessionCookieName, auth.CSRFCookieName} {
		if !strings.HasPrefix(name, daemonCookiePrefix) {
			t.Errorf("daemon cookie %q lacks the prefix %q the proxy lets through", name, daemonCookiePrefix)
		}
	}
}
