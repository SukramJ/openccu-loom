// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestStayOnOriginFollowsWithinTheOriginOnly pins which redirect a client with
// a session in hand follows, and that the refusal does not name the session.
func TestStayOnOriginFollowsWithinTheOriginOnly(t *testing.T) {
	t.Parallel()
	var foreign, looped atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { foreign.Add(1) }))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/other", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/?sid=SECRET", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		looped.Add(1)
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	mux.HandleFunc("/same", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/end", http.StatusFound) })
	mux.HandleFunc("/end", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("end")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := StayOnOrigin(NewClient(5 * time.Second))
	get := func(path string) error {
		resp, err := c.Get(srv.URL + path) //nolint:noctx // the client has a timeout
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := get("/same"); err != nil {
		t.Errorf("redirect within the origin: %v", err)
	}
	if err := get("/loop"); err == nil || looped.Load() != maxRedirects+1 {
		t.Errorf("an endless redirect: err=%v after %d requests, want %d", err, looped.Load(), maxRedirects+1)
	}
	err := get("/other")
	if err == nil || foreign.Load() != 0 {
		t.Fatalf("redirect to another address: err=%v, %d requests there", err, foreign.Load())
	}
	if text := WithoutURL(err).Error(); strings.Contains(text, "SECRET") || !strings.Contains(text, other.URL) {
		t.Errorf("the error should name the address and nothing else of the redirect: %s", text)
	}
}

func TestSameOriginComparesSchemeHostAndPort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		from, to string
		same     bool
	}{
		{"http://ccu:80/a", "http://CCU/b", true},
		{"https://ccu/a", "https://ccu:443/b", true},
		{"http://ccu/a", "https://ccu/a", false},
		{"https://ccu/a", "http://ccu:443/a", false},
		{"http://ccu/a", "http://ccu:8080/a", false},
		{"http://ccu/a", "http://ccu.example/a", false},
	} {
		from, _ := http.NewRequest(http.MethodGet, tc.from, http.NoBody) //nolint:noctx // never sent
		to, _ := http.NewRequest(http.MethodGet, tc.to, http.NoBody)     //nolint:noctx // never sent
		if got := sameOrigin(to.URL, from.URL); got != tc.same {
			t.Errorf("%s to %s: %v, want %v", tc.from, tc.to, got, tc.same)
		}
	}
}
