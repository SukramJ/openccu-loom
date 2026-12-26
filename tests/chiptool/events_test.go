// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package chiptool

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestEvents_BasicInformation_StartUp reads the BasicInformation
// StartUp event (Matter Core §11.1.6.1) on endpoint 0. The bridge fires
// it on boot, so the controller's read-event returns it with its
// SoftwareVersion field.
func TestEvents_BasicInformation_StartUp(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadEvent(ctx, t, "basicinformation", "start-up", 0)
	if err != nil {
		t.Fatalf("read-event start-up: %v", err)
	}
	if !strings.Contains(out, "StartUp") {
		t.Errorf("StartUp event marker missing:\n%s", out)
	}
	if !strings.Contains(out, "SoftwareVersion") {
		t.Errorf("StartUp payload missing SoftwareVersion field:\n%s", out)
	}
}

// TestEvents_GeneralDiagnostics_BootReason reads the
// GeneralDiagnostics BootReason event (0x03, Matter Core §11.12.8.4) on
// endpoint 0, which the bridge fires on boot. A bridge that logged it under
// another event ID would answer this read with no event.
func TestEvents_GeneralDiagnostics_BootReason(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadEvent(ctx, t, "generaldiagnostics", "boot-reason", 0)
	if err != nil {
		t.Fatalf("read-event boot-reason: %v", err)
	}
	if !strings.Contains(out, "BootReason") {
		t.Errorf("BootReason event marker missing:\n%s", out)
	}
	// chip-tool prints a priority with every event it received, so the
	// word shows that the answer held one. Its value is not compared.
	if !strings.Contains(out, "Priority") {
		t.Errorf("BootReason event missing Priority field:\n%s", out)
	}
}

// TestEvents_BootReason_PayloadShape inspects the BootReason event
// body for the `BootReason: <n>` payload field: the event arrives with a
// body chip-tool can decode.
func TestEvents_BootReason_PayloadShape(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadEvent(ctx, t, "generaldiagnostics", "boot-reason", 0)
	if err != nil {
		t.Fatalf("read-event boot-reason: %v", err)
	}
	if !strings.Contains(out, "BootReason") {
		t.Errorf("BootReason payload field missing — empty event body? Output:\n%s", out)
	}
	// The value is not compared; BootReasonEnum is Matter Core §11.12.5.5.
	if !strings.Contains(out, "BootReason:") {
		t.Errorf("BootReason value-line missing:\n%s", out)
	}
}
