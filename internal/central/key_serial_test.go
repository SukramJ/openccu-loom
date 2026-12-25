// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package central

import "testing"

// TestUnitKeySerial pins the unit's side of the key anchor (ADR 0096): the
// live serial stands in until an anchor is pinned, the first pin sticks, a
// configured anchor is held from construction, and SetSystemInformation
// cannot overwrite it. The registry's routing suffix follows the anchor.
func TestUnitKeySerial(t *testing.T) {
	t.Parallel()

	u, err := New(Config{Name: "home"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	u.SetSystemInformation(SystemInfo{Serial: "LIVEBOX001"})
	if got := u.SystemInformation().KeySerial; got != "LIVEBOX001" {
		t.Errorf("unpinned KeySerial = %q, want the live serial", got)
	}
	if got := u.PinKeySerial("LIVEBOX001"); got != "LIVEBOX001" {
		t.Errorf("first pin = %q, want LIVEBOX001", got)
	}
	u.SetSystemInformation(SystemInfo{Serial: "NEWBOX0001", KeySerial: "IGNORED001"})
	if got := u.PinKeySerial("NEWBOX0001"); got != "LIVEBOX001" {
		t.Errorf("second pin = %q, want the first pin kept", got)
	}
	if si := u.SystemInformation(); si.Serial != "NEWBOX0001" || si.KeySerial != "LIVEBOX001" {
		t.Errorf("after a move: serial=%q key_serial=%q, want NEWBOX0001 / LIVEBOX001", si.Serial, si.KeySerial)
	}

	moved, err := New(Config{Name: "moved", KeySerial: " 3014F711A0OLDCCU0001 "})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	moved.SetSystemInformation(SystemInfo{Serial: "NEWBOX0002"})
	reg := NewRegistry()
	if err := reg.Register(moved); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if got := reg.SerialSuffix("moved"); got != "oldccu0001" {
		t.Errorf("SerialSuffix = %q, want the configured anchor's suffix oldccu0001", got)
	}
	if got := reg.CanonicalSerial("moved"); got != "NEWBOX0002" {
		t.Errorf("CanonicalSerial = %q, want the live serial", got)
	}
	if got := reg.CanonicalKeySerial("moved"); got != "OLDCCU0001" {
		t.Errorf("CanonicalKeySerial = %q, want OLDCCU0001", got)
	}
}
