// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLogLevel(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want slog.Level
	}{
		{"debug", "debug", slog.LevelDebug},
		{"warn", "warn", slog.LevelWarn},
		{"error", "error", slog.LevelError},
		{"info maps explicitly", "info", slog.LevelInfo},
		{"empty defaults to info", "", slog.LevelInfo},
		{"unknown value defaults to info", "trace", slog.LevelInfo},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := logLevel(tc.in); got != tc.want {
				t.Errorf("logLevel(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestRunMissingOptionsFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	if got := run(t.Context(), []string{"-options", missing}); got != 1 {
		t.Errorf("run() = %d, want 1 for a missing options file", got)
	}
}

func TestRunRefusesAnInvalidTrustedPeer(t *testing.T) {
	if got := run(t.Context(), []string{"-options", writeOptions(t), "-trusted-peer", "supervisor"}); got != 1 {
		t.Errorf("run() = %d, want 1 for a peer that is no address", got)
	}
}

// TestRunAnswersOnlyTheTrustedPeer starts the program as the add-on does and
// connects from this host, which is not the Supervisor.
func TestRunAnswersOnlyTheTrustedPeer(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"by default only the Supervisor", nil, http.StatusForbidden},
		{"a peer named by the flag", []string{"-trusted-peer", "127.0.0.0/8"}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr := freeAddr(t)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan int, 1)
			go func() {
				done <- run(ctx, append([]string{"-options", writeOptions(t), "-listen", addr}, tc.args...))
			}()
			defer func() {
				cancel()
				if code := <-done; code != 0 {
					t.Errorf("run() = %d after the shutdown, want 0", code)
				}
			}()
			if got := getStatus(t, "http://"+addr+"/"); got != tc.want {
				t.Errorf("GET / = %d, want %d", got, tc.want)
			}
		})
	}
}

// writeOptions stores add-on options with two instances, so "/" is the
// overview the proxy renders itself.
func writeOptions(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "options.json")
	raw := `{"log_level":"error","instances":[{"name":"a","url":"http://127.0.0.1:1"},{"name":"b","url":"http://127.0.0.1:1"}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write options: %v", err)
	}
	return path
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// getStatus waits for the listener and returns the status of one GET.
func getStatus(t *testing.T, url string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			return resp.StatusCode
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s: %v", url, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
