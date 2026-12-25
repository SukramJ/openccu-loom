// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package chiptool

import (
	"context"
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

// TestAdminCommissioning_RESTWindowIsNotAControllersWindow opens a
// commissioning window with `POST /api/v1/node/pairing/window`, as the SPA
// does. The REST status must show it open, and WindowStatus must still read
// WindowNotOpen: the attribute reports a window an administrator opened with a
// command of the cluster, not one the node opened itself (go-fabric
// cluster/core/administrator_commissioning.go, AnyWindowReporter). The window
// is closed again afterwards.
func TestAdminCommissioning_RESTWindowIsNotAControllersWindow(t *testing.T) {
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
		t.Fatalf("open commissioning window: status=%d body=%s", status, resp)
	}
	t.Cleanup(func() { _, _ = b.RESTPost(t, "/api/v1/node/pairing/window/close", nil) })

	if st := b.MatterStatus(t); !st.WindowOpen {
		t.Errorf("the REST status shows no open window after the open call: %+v", st)
	}

	out, err := b.SharedCtl.ReadAttr(ctx, t, "administratorcommissioning", "window-status", 0)
	if err != nil {
		t.Fatalf("read window-status: %v", err)
	}
	if v, ok := harness.FindAttrUint(out, "WindowStatus"); !ok || v != 0 {
		t.Errorf("WindowStatus = %d (parsed %t) for a window the node opened, want 0:\n%s", v, ok, out)
	}
}

// TestAdminCommissioning_AdminFabricIndex_WindowClosed reads
// AdminFabricIndex with the window closed, where the value is null
// (Matter Core §11.19.7.2).
func TestAdminCommissioning_AdminFabricIndex_WindowClosed(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "administratorcommissioning", "admin-fabric-index", 0)
	if err != nil {
		t.Fatalf("read admin-fabric-index: %v", err)
	}
	if v, ok := harness.FindAttrString(out, "AdminFabricIndex"); !ok || v != "null" {
		t.Errorf("AdminFabricIndex = %q (parsed %t) with the window closed, want null:\n%s", v, ok, out)
	}
}

// TestAdminCommissioning_AdminVendorID reads AdminVendorId with the
// window closed, where the value is null (Matter Core §11.19.7.3).
func TestAdminCommissioning_AdminVendorID(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "administratorcommissioning", "admin-vendor-id", 0)
	if err != nil {
		t.Fatalf("read admin-vendor-id: %v", err)
	}
	if v, ok := harness.FindAttrString(out, "AdminVendorId"); !ok || v != "null" {
		t.Errorf("AdminVendorId = %q (parsed %t) with the window closed, want null:\n%s", v, ok, out)
	}
}
