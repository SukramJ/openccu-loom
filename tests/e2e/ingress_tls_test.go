// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"net/http"
	"testing"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestSidebarOfHomeAssistantWorksWithHTTPSOn boots the add-on with HTTPS
// switched on and a certificate that does not load. The Supervisor reaches the
// add-on over plain HTTP only, so its requests have to be answered and signed
// in; otherwise whoever uses the sidebar alone could not get in to upload the
// right certificate.
func TestSidebarOfHomeAssistantWorksWithHTTPSOn(t *testing.T) {
	t.Setenv("OPENCCU_LOOM_DEPLOYMENT", "ha-addon")
	// The harness waits for an answer over plain HTTP as well.
	h := harness.Start(t, harness.Options{BrokenTLSBehindIngress: true})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.RESTBase()+"/api/v1/auth/me", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Ingress-Path", "/api/hassio_ingress/token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("through the sidebar: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("through the sidebar: %d, want 200", resp.StatusCode)
	}
}
