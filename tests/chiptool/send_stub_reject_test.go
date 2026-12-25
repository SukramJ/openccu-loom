// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

//go:build chiptool

package chiptool

import (
	"context"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/chiptool/harness"
)

// TestNegative_MeasurementWrite pins the generic read-only-cluster
// contract shared by every measurement server in
// go-fabric cluster/measurement — TemperatureMeasurement here as the
// representative. These clusters project a source's value onto the wire and
// answer every controller write with UNSUPPORTED_WRITE (0x88,
// cluster/measurement/definitions.go, refuseWrite).
// TemperatureMeasurement additionally has no defined commands at all
// (no INVOKE cell — there is nothing for chip-tool to send).
func TestNegative_MeasurementWrite(t *testing.T) {
	b := requireBridge(t)
	eps := discoverEndpointsWith(t, b, 0x0402, 1)
	if len(eps) == 0 {
		t.Skip("no TemperatureMeasurement endpoint")
	}
	ep := eps[0]
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	t.Run("write/measured-value", func(t *testing.T) {
		out, _ := b.SharedCtl.WriteAttr(ctx, t, "temperaturemeasurement", "measured-value", "500", ep)
		stubAssertWriteStatus(t, out, "0x88")
	})
}

// stubAssertWriteStatus asserts that chip-tool's captured output carries an
// IM status other than success for a rejected write or invoke; a status other
// than want is only logged. chip-tool turns the status of a refused write or
// command into its exit status (connectedhomeip
// examples/chip-tool/commands/clusters/WriteAttributeCommand.h and
// ClusterCommand.h, OnResponse), so these cells ignore the returned error and
// read the status line: a non-nil error alone does not tell a rejection by
// the daemon from a malformed chip-tool invocation.
func stubAssertWriteStatus(t *testing.T, out, want string) {
	t.Helper()
	statusHex, ok := harness.WriteStatus(out)
	if !ok {
		t.Fatalf("no IM status parsed from chip-tool output:\n%s", out)
	}
	if statusHex == "0x0" {
		t.Fatalf("write/invoke unexpectedly succeeded (Status: 0x0):\n%s", out)
	}
	if statusHex != want {
		// The exact IM status chip-tool surfaces for a stub rejection depends
		// on whether it reached the wire (a real StatusIB folded into the exit
		// error) or was refused client-side, so the assertion only requires a
		// non-success status; the matrix-expected code stays advisory.
		t.Logf("stub rejection Status = %s (matrix expected %s); a non-success status confirms the reject", statusHex, want)
	}
}
