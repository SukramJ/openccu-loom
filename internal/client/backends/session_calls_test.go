// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package backends

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// sessionCalls are the calls that carry the session id in their address.
func sessionCalls(base string, hc *http.Client) map[string]func(context.Context) error {
	const sid = "SECRETSID"
	b := NewCcuBackend(nil, nil)
	b.SetHTTPTransport(base, hc, func() string { return sid })
	return map[string]func(context.Context) error{
		"backup": func(ctx context.Context) error { _, err := b.downloadBackup(ctx); return err },
		"groups": func(ctx context.Context) error {
			_, err := b.jpagesDo(ctx, http.MethodPost, "x", map[string]string{"a": "b"}, time.Minute)
			return err
		},
		"device firmware": func(ctx context.Context) error {
			_, err := b.jpagesFirmwareDo(ctx, http.MethodGet, "x", "", nil, time.Minute)
			return err
		},
	}
}

// TestCallsWithASessionStayOnTheCCU pins that no call with the session id is
// repeated at another address, with an injected client and without one.
func TestCallsWithASessionStayOnTheCCU(t *testing.T) {
	t.Parallel()
	var foreign atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { foreign.Add(1) }))
	defer other.Close()
	ccu := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer ccu.Close()
	for kind, hc := range map[string]*http.Client{"injected": {}, "default": nil} {
		for name, call := range sessionCalls(ccu.URL, hc) {
			if err := call(t.Context()); err == nil || foreign.Load() != 0 {
				t.Errorf("%s client, %s: err=%v, %d requests at the other address", kind, name, err, foreign.Swap(0))
			}
		}
	}
}

// TestNoErrorNamesTheSession pins that neither a failed call nor an address
// that cannot be used puts the session id into the error text.
func TestNoErrorNamesTheSession(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, base := range []string{closed.URL, "http://ccu:port"} {
		for name, call := range sessionCalls(base, nil) {
			err := call(t.Context())
			if err == nil {
				t.Errorf("%s at %s: no error", name, base)
			} else if strings.Contains(err.Error(), "SECRETSID") {
				t.Errorf("%s at %s: the error names the session: %v", name, base, err)
			}
		}
	}
}

// TestTheBodyOfAFailedBackupIsNotReadToTheEnd pins that a CCU which answers an
// error without end does not hold the backup.
func TestTheBodyOfAFailedBackupIsNotReadToTheEnd(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.(http.Flusher).Flush() //nolint:forcetypeassert // httptest's writer flushes
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := sessionCalls(srv.URL, nil)["backup"](ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") || ctx.Err() != nil {
		t.Errorf("err=%v, deadline=%v, want the status at once", err, ctx.Err())
	}
}
