// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// storedCallbackPath reads the callback path of the harness's central from the
// daemon's database. It is the only place that holds it: nothing serves it.
func storedCallbackPath(t *testing.T, h *harness.Harness) string {
	t.Helper()
	db, err := sql.Open("sqlite", sqlite.FileDSN(filepath.Join(h.DataDir(), "openccu-loom.db")))
	if err != nil {
		t.Fatalf("open the daemon's database: %v", err)
	}
	defer func() { _ = db.Close() }()
	var segment string
	if err := db.QueryRowContext(t.Context(),
		`SELECT segment FROM callback_paths WHERE central_name = ?`, harness.CentralName).Scan(&segment); err != nil {
		t.Fatalf("read the callback path: %v", err)
	}
	return segment
}

// callbackPort is the XML-RPC callback port the daemon logged last.
func callbackPort(t *testing.T, h *harness.Harness) int {
	t.Helper()
	var port int
	for line := range strings.SplitSeq(h.Logs(), "\n") {
		var rec struct {
			Msg  string `json:"msg"`
			Port int    `json:"port"`
		}
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Msg == "callback.listen" {
			port = rec.Port
		}
	}
	if port == 0 {
		t.Fatal("the daemon did not log its callback port")
	}
	return port
}

// TestE2ETheCCUCallsBackOnASecretPath drives the callback path through the
// running daemon: only the stored path is served, the central's name is not,
// the path stays the same over a restart, and the log does not carry it.
func TestE2ETheCCUCallsBackOnASecretPath(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	awaitCentralReady(t, h, harness.CentralName)
	const body = `<?xml version="1.0"?><methodCall><methodName>system.listMethods</methodName><params></params></methodCall>`
	post := func(segment string) int {
		t.Helper()
		resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/RPC2/%s", callbackPort(t, h), segment), "text/xml", strings.NewReader(body)) //nolint:gosec,noctx // the daemon under test on loopback
		if err != nil {
			t.Fatalf("POST: %v", err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	path := storedCallbackPath(t, h)
	if got := post(path); got != http.StatusOK {
		t.Fatalf("the stored path answers %d, want 200", got)
	}
	if got := post(harness.CentralName); got != http.StatusNotFound {
		t.Fatalf("the central's name answers %d, want 404", got)
	}
	h.Restart(t)
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login after the restart: %v", err)
	}
	awaitCentralReady(t, h, harness.CentralName)
	if storedCallbackPath(t, h) != path || post(path) != http.StatusOK {
		t.Fatal("the callback path changed over a restart")
	}
	if strings.Contains(h.Logs(), path) {
		t.Fatal("the daemon's log carries the callback path")
	}
}
