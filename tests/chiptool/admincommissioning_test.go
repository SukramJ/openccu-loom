// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package chiptool

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/chiptool/harness"
)

// TestAdminCommissioning_WindowStatus_Closed reads
// AdministratorCommissioning.WindowStatus. After commissioning the
// fabric is established and the commissioning window must be
// closed (status 0, Matter Core §11.19.7.1).
func TestAdminCommissioning_WindowStatus_Closed(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "administratorcommissioning", "window-status", 0)
	if err != nil {
		t.Fatalf("read window-status: %v", err)
	}
	v, ok := harness.FindAttrUint(out, "WindowStatus")
	if !ok {
		t.Fatalf("WindowStatus not parsed:\n%s", out)
	}
	if v != 0 {
		t.Errorf("WindowStatus=%d after commissioning, want 0 (closed)", v)
	}
}

// TestAdminCommissioning_RESTOpenWindow opens a commissioning
// window with `POST /api/v1/node/pairing/window`, as the SPA does, and
// reads WindowStatus back. The check is that the read answers; it does
// not compare the value. The window is closed again afterwards so that
// later tests see WindowStatus=0.
func TestAdminCommissioning_RESTOpenWindow(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Open a window. The daemon chooses the credentials: the configured
	// ones, or fresh ones with `ephemeral_window: true`. It takes a
	// duration of 180 to 900 s (Matter Core §11.19.8.1).
	body := map[string]any{
		"duration_seconds": 180,
	}
	resp, status := b.RESTPost(t, "/api/v1/node/pairing/window", body)
	if status < 200 || status >= 300 {
		// A daemon that refuses the window skips the test instead of
		// failing it, so a skip here is not a pass.
		t.Skipf("open commissioning window not supported on this daemon build: status=%d body=%s", status, resp)
	}

	// chip-tool sees the window open.
	out, err := b.SharedCtl.ReadAttr(ctx, t, "administratorcommissioning", "window-status", 0)
	if err != nil {
		t.Fatalf("read window-status: %v", err)
	}
	if !strings.Contains(out, "WindowStatus") {
		t.Errorf("WindowStatus marker missing after open:\n%s", out)
	}

	// Cleanup: close the window so the next test sees WindowStatus=0.
	_, _ = b.RESTPost(t, "/api/v1/node/pairing/window/close", nil)
}

// TestAdminCommissioning_AdminFabricIndex_AfterOpen reads
// AdminFabricIndex with the window closed, where the value is null
// (Matter Core §11.19.7.2). The check is that the read succeeds.
func TestAdminCommissioning_AdminFabricIndex_AfterOpen(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "administratorcommissioning", "admin-fabric-index", 0)
	if err != nil {
		t.Fatalf("read admin-fabric-index: %v", err)
	}
	if !harness.AttrReadOK(out) {
		t.Errorf("admin-fabric-index read did not succeed:\n%s", out)
	}
}

// TestAdminCommissioning_AdminVendorID reads AdminVendorId with the
// window closed, where the value is null (Matter Core §11.19.7.3). The
// check is that the read succeeds.
func TestAdminCommissioning_AdminVendorID(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "administratorcommissioning", "admin-vendor-id", 0)
	if err != nil {
		t.Fatalf("read admin-vendor-id: %v", err)
	}
	if !harness.AttrReadOK(out) {
		t.Errorf("admin-vendor-id read did not succeed:\n%s", out)
	}
}
