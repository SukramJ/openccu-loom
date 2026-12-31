// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
)

// longLivedPaths are the responses the router ends with their credential.
var longLivedPaths = []string{
	"/api/v1/diagnostics/logs/stream",
	"/api/v1/diagnostics/eventbus/tap?seconds=300",
}

// credentialBoundServer serves the long-lived routes over a session store and
// the hub that watches them. afterResolve, when it holds a function, runs
// once between the resolution of a request's credential and its handler.
func credentialBoundServer(t *testing.T, sessions *auth.SessionStore, afterResolve *atomic.Pointer[func()]) *httptest.Server {
	t.Helper()
	hub := ws.NewHub()
	resolve := auth.SessionMiddleware(sessions)
	server := httptest.NewServer(NewRouter(Deps{
		StartedAt: time.Now(),
		Auth:      &handlers.AuthDeps{Sessions: sessions},
		AuthResolve: func(next http.Handler) http.Handler {
			return resolve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if f := afterResolve.Swap(nil); f != nil {
					(*f)()
				}
				next.ServeHTTP(w, r)
			}))
		},
		SessionRevoker:  ws.RevokeWithSockets(sessions, hub),
		CredentialWatch: hub,
		LogFeed:         fakeLogFeedService{},
		Introspect:      fakeIntrospectService{},
		WSHandler:       ws.Handler(hub, nil, nil),
	}))
	t.Cleanup(server.Close)
	return server
}

func getWithSession(t *testing.T, url, sid string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sid})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// endsWithin reports whether the server finishes resp within d.
func endsWithin(resp *http.Response, d time.Duration) bool {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = io.Copy(io.Discard, resp.Body)
	}()
	select {
	case <-ended:
		return true
	case <-time.After(d):
		return false
	}
}

// dialWebSocket sends the upgrade request of the events route with the session
// sid and leaves the answer to the caller.
func dialWebSocket(t *testing.T, server *httptest.Server, sid string) net.Conn {
	t.Helper()
	addr := server.Listener.Addr().String()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := io.WriteString(conn, "GET /api/v1/events HTTP/1.1\r\nHost: "+addr+
		"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nCookie: "+
		auth.SessionCookieName+"="+sid+"\r\n\r\n"); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	return conn
}

func issueLocal(t *testing.T, sessions *auth.SessionStore) *auth.Session {
	t.Helper()
	sess, err := sessions.Issue(auth.Identity{Subject: "markus", Scheme: auth.SchemeBasic, Role: auth.RoleAdmin})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	return sess
}

// TestLongLivedResponsesEndWithTheSession covers both responses at the two
// ends a session has: its revocation and its own expiry.
func TestLongLivedResponsesEndWithTheSession(t *testing.T) {
	t.Parallel()
	for _, path := range longLivedPaths {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			sessions := auth.NewSessionStore()
			server := credentialBoundServer(t, sessions, new(atomic.Pointer[func()]))

			resp := getWithSession(t, server.URL+path, issueLocal(t, sessions).Cookie) //nolint:bodyclose // getWithSession closes it with the test
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("open = %d, want 200", resp.StatusCode)
			}
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/v1/auth/logout", http.NoBody)
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: issueLocal(t, sessions).Cookie})
			out, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("logout: %v", err)
			}
			_ = out.Body.Close()
			if !endsWithin(resp, 2*time.Second) {
				t.Error("the response outlives the logout")
			}

			sessions.TTL = 300 * time.Millisecond
			resp = getWithSession(t, server.URL+path, issueLocal(t, sessions).Cookie) //nolint:bodyclose // getWithSession closes it with the test
			if !endsWithin(resp, 2*time.Second) {
				t.Error("the response outlives the session's expiry")
			}
		})
	}
}

// TestLongLivedResponseOvertakenByARevocation revokes the credential after it
// was resolved and before the hub knows the response, where a revocation
// finds nothing to end.
func TestLongLivedResponseOvertakenByARevocation(t *testing.T) {
	t.Parallel()
	sessions := auth.NewSessionStore()
	afterResolve := new(atomic.Pointer[func()])
	server := credentialBoundServer(t, sessions, afterResolve)
	revoke := func() { sessions.RevokeBySubject("markus") }

	for _, path := range longLivedPaths {
		sess := issueLocal(t, sessions)
		afterResolve.Store(&revoke)
		if resp := getWithSession(t, server.URL+path, sess.Cookie); resp.StatusCode != http.StatusUnauthorized { //nolint:bodyclose // getWithSession closes it with the test
			t.Errorf("%s = %d, want 401", path, resp.StatusCode)
		}
	}

	sess := issueLocal(t, sessions)
	afterResolve.Store(&revoke)
	conn := dialWebSocket(t, server, sess.Cookie)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read handshake: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("WebSocket upgrade = %d, want 401", resp.StatusCode)
	}
}

// revokedOnceBound is a watch whose bound context has already ended when the
// handler gets it: the revocation came after the second look at the
// credential and before the handler registered with the hub.
type revokedOnceBound struct{}

func (revokedOnceBound) BindResponse(ctx context.Context, _ auth.Identity) (bound context.Context, release func()) {
	bound, cancel := context.WithCancel(ctx)
	cancel()
	return bound, cancel
}

// TestWebSocketOvertakenAfterTheSecondLook pins the last stretch of the
// upgrade, where only the ended context tells the connection.
func TestWebSocketOvertakenAfterTheSecondLook(t *testing.T) {
	t.Parallel()
	sessions := auth.NewSessionStore()
	server := httptest.NewServer(NewRouter(Deps{
		StartedAt:       time.Now(),
		Auth:            &handlers.AuthDeps{Sessions: sessions},
		AuthResolve:     auth.SessionMiddleware(sessions),
		CredentialWatch: revokedOnceBound{},
		WSHandler:       ws.Handler(ws.NewHub(), nil, nil),
	}))
	t.Cleanup(server.Close)
	conn := dialWebSocket(t, server, issueLocal(t, sessions).Cookie)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.Copy(io.Discard, conn); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the connection stays open")
	}
}

// TestBoxVouchedResponseAsksAgain covers the credentials whose end nobody
// announces: a box session is over when the box stops confirming it.
func TestBoxVouchedResponseAsksAgain(t *testing.T) {
	t.Parallel()
	var role atomic.Value
	role.Store(auth.RoleAdmin)
	resolve := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(),
				auth.Identity{Subject: "box", Scheme: auth.SchemeOcculite, Role: role.Load().(auth.Role)})))
		})
	}
	ended := make(chan struct{})
	h := resolve(endWithCredential(ws.NewHub(), nil, resolve, 10*time.Millisecond)(
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			close(ended)
		}),
	))
	go h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	select {
	case <-ended:
		t.Fatal("the response ended while the box still confirms the session")
	case <-time.After(100 * time.Millisecond):
	}
	role.Store(auth.RoleViewer)
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Error("the response outlives the role the box granted")
	}
}

// TestOnlyTheRepeatedQuestionIsARecheck runs a long response opened with a box
// session behind the production resolver: opening it is use of the session, the
// questions that follow while it stays open are not.
func TestOnlyTheRepeatedQuestionIsARecheck(t *testing.T) {
	t.Parallel()
	v := &countingBoxVerifier{}
	resolve := auth.OcculiteSSOPassthrough(auth.OcculiteSSOTrust{Enabled: true, Verifier: v}, nil)
	asked := make(chan struct{})
	h := resolve(endWithCredential(ws.NewHub(), nil, func(next http.Handler) http.Handler {
		// A resolver of its own has an empty cache, as after its lifetime.
		return auth.OcculiteSSOPassthrough(auth.OcculiteSSOTrust{Enabled: true, Verifier: v}, nil)(next)
	}, 5*time.Millisecond)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		for range 400 {
			if v.peeks.Load() >= 3 {
				close(asked)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})))
	r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set(auth.OcculiteSessionHeader, strings.Repeat("A", 26))
	h.ServeHTTP(httptest.NewRecorder(), r)
	select {
	case <-asked:
	default:
		t.Errorf("%d peeks while the response was open, want at least 3", v.peeks.Load())
	}
	if n := v.counted.Load(); n != 2 {
		t.Errorf("%d questions counted as use, want 2: the request and the second look at its opening", n)
	}
}

type countingBoxVerifier struct{ counted, peeks atomic.Int64 }

func (v *countingBoxVerifier) VerifySession(context.Context, string) (auth.OcculiteSession, error) {
	v.counted.Add(1)
	return auth.OcculiteSession{Authenticated: true, User: "alice", Level: "administer"}, nil
}

func (v *countingBoxVerifier) PeekSession(context.Context, string) (auth.OcculiteSession, error) {
	v.peeks.Add(1)
	return auth.OcculiteSession{Authenticated: true, User: "alice", Level: "administer"}, nil
}

// TestIdleSessionEndsWhatItOpened leaves a session unused beyond the idle
// timeout while its log tail and its live connection are open. Another
// session of the same account stays in use and keeps both of its own.
func TestIdleSessionEndsWhatItOpened(t *testing.T) {
	t.Parallel()
	sessions := auth.NewSessionStoreWithOptions(auth.SessionStoreOptions{IdleTTL: time.Second})
	server := credentialBoundServer(t, sessions, new(atomic.Pointer[func()]))
	type opened struct {
		sid    string
		stream *http.Response
		conn   net.Conn
	}
	open := func() opened {
		sid := issueLocal(t, sessions).Cookie
		conn := dialWebSocket(t, server, sid)
		return opened{sid: sid, conn: conn, stream: getWithSession(t, server.URL+longLivedPaths[0], sid)} //nolint:bodyclose // getWithSession closes it with the test
	}
	idle, used := open(), open()
	stop := make(chan struct{})
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
				sessions.Lookup(used.sid)
			}
		}
	}()
	defer func() { close(stop); <-refreshed }()

	connEnds := func(conn net.Conn, within time.Duration) bool {
		_ = conn.SetReadDeadline(time.Now().Add(within))
		_, err := io.Copy(io.Discard, conn)
		return !errors.Is(err, os.ErrDeadlineExceeded)
	}
	if !endsWithin(idle.stream, 3*time.Second) {
		t.Error("the idle session's log tail goes on")
	}
	if !connEnds(idle.conn, 3*time.Second) {
		t.Error("the idle session's connection stays open")
	}
	if endsWithin(used.stream, 300*time.Millisecond) {
		t.Error("the used session's log tail ended with the idle one")
	}
	if connEnds(used.conn, 300*time.Millisecond) {
		t.Error("the used session's connection ended with the idle one")
	}
}

// TestWebSocketOutlivesTheRequestDeadline opens a connection on a router whose
// request deadline is short. The connection ends with the request context, so
// a deadline on that context would close every healthy one.
func TestWebSocketOutlivesTheRequestDeadline(t *testing.T) {
	t.Parallel()
	sessions := auth.NewSessionStore()
	hub := ws.NewHub()
	server := httptest.NewServer(NewRouter(Deps{
		StartedAt:       time.Now(),
		WriteTimeout:    50 * time.Millisecond,
		Auth:            &handlers.AuthDeps{Sessions: sessions},
		AuthResolve:     auth.SessionMiddleware(sessions),
		CredentialWatch: hub,
		WSHandler:       ws.Handler(hub, nil, nil),
	}))
	t.Cleanup(server.Close)
	conn := dialWebSocket(t, server, issueLocal(t, sessions).Cookie)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("read handshake: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("WebSocket upgrade = %d, want 101", resp.StatusCode)
	}
	_ = conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
	if _, err := io.Copy(io.Discard, br); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the connection ended (%v) on the request deadline", err)
	}
}
