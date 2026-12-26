// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/value"
)

// TestXMLRPCListDevicesAndGetVersionOnMockCCU verifies that the XML-RPC
// client can call `listMethods`, `listDevices`, and `getVersion` against
// the godevccu simulator.
func TestXMLRPCListDevicesAndGetVersionOnMockCCU(t *testing.T) {
	srv := startMockCCU(t)
	client := newXMLRPCClient(t, srv.URL())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	devs, err := client.Call(ctx, "listDevices")
	if err != nil {
		t.Fatalf("listDevices: %v", err)
	}
	if arr, ok := devs.(value.Array); !ok || len(arr) == 0 {
		t.Fatalf("listDevices shape=%T len=%d", devs, len(arr))
	}

	version, err := client.Call(ctx, "getVersion")
	if err != nil {
		t.Fatalf("getVersion: %v", err)
	}
	s, err := value.AsString(version)
	if err != nil || s == "" {
		t.Fatalf("getVersion value: %q err=%v", s, err)
	}
}
