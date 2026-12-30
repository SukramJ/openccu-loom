// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// The running daemon refuses to give away its last login, over every route
// that could, and the login works afterwards.
func TestE2ETheLastLoginCannotBeRemoved(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{AuthMode: harness.AuthToken, NoLocalUser: true})
	do := func(method, path, body string) (int, []byte) {
		t.Helper()
		req, err := h.REST().NewRequest(method, path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+harness.AdminToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := h.REST().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	status, raw := do(http.MethodGet, "/api/v1/auth/tokens/v2", "")
	var tokens []struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.Unmarshal(raw, &tokens); err != nil || status != http.StatusOK || len(tokens) != 1 {
		t.Fatalf("list tokens: status %d, body %s, want one token", status, raw)
	}
	if status, raw := do(http.MethodDelete, "/api/v1/auth/tokens/v2/"+tokens[0].Fingerprint, ""); status != http.StatusConflict {
		t.Errorf("delete the last token: status %d, body %s, want 409", status, raw)
	}
	if status, raw := do(http.MethodPut, "/api/v1/config/sections/north.rest", `{"auth":{"bearer_enabled":false}}`); status != http.StatusConflict {
		t.Errorf("switch token logins off: status %d, body %s, want 409", status, raw)
	}
	if status, _ := do(http.MethodGet, "/api/v1/auth/me", ""); status != http.StatusOK {
		t.Errorf("the token no longer logs in: status %d", status)
	}
}
