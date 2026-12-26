// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// TestMCPRequestsCarryTheMCPSurface pins that a tool call's context names
// the MCP surface, so a CCU write a tool makes is attributed to it.
func TestMCPRequestsCarryTheMCPSurface(t *testing.T) {
	t.Parallel()
	var got hmenum.Surface
	h := stampMCPSurface(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = hmreqctx.SurfaceFromContext(r.Context())
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/mcp", http.NoBody))
	if got != hmenum.SurfaceMCP {
		t.Fatalf("surface = %q, want mcp", got)
	}
}
