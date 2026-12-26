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

// TestAccessControl_ACL_HasEntry reads AccessControl.ACL on endpoint 0.
// After commissioning the ACL must contain at least one entry. The check
// stops there: it looks at neither the entry's privilege nor its subject.
func TestAccessControl_ACL_HasEntry(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "accesscontrol", "acl", 0)
	if err != nil {
		t.Fatalf("read acl: %v", err)
	}
	if !harness.AttrReadOK(out) {
		t.Errorf("acl read did not succeed:\n%s", out)
	}
	if n, ok := harness.FindAttrUint(out, "ACL"); !ok || n < 1 {
		t.Errorf("ACL entries = %d (parsed %t), want at least 1:\n%s", n, ok, out)
	}
}

// TestAccessControl_SubjectsPerEntry reads
// SubjectsPerAccessControlEntry. The minimum is 4
// (Matter Core §9.10.6.5).
func TestAccessControl_SubjectsPerEntry(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "accesscontrol", "subjects-per-access-control-entry", 0)
	if err != nil {
		t.Fatalf("read subjects-per-access-control-entry: %v", err)
	}
	v, ok := harness.FindAttrUint(out, "SubjectsPerAccessControlEntry")
	if !ok {
		t.Fatalf("SubjectsPerAccessControlEntry not parsed:\n%s", out)
	}
	if v < 4 {
		t.Errorf("SubjectsPerAccessControlEntry=%d, Matter mandates ≥ 4", v)
	}
}

// TestAccessControl_TargetsPerEntry reads
// TargetsPerAccessControlEntry. The minimum is 3
// (Matter Core §9.10.6.6).
func TestAccessControl_TargetsPerEntry(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "accesscontrol", "targets-per-access-control-entry", 0)
	if err != nil {
		t.Fatalf("read targets-per-access-control-entry: %v", err)
	}
	v, ok := harness.FindAttrUint(out, "TargetsPerAccessControlEntry")
	if !ok {
		t.Fatalf("TargetsPerAccessControlEntry not parsed:\n%s", out)
	}
	if v < 3 {
		t.Errorf("TargetsPerAccessControlEntry=%d, Matter mandates ≥ 3", v)
	}
}

// TestAccessControl_AccessControlEntriesPerFabric reads
// AccessControlEntriesPerFabric. The minimum is 4
// (Matter Core §9.10.6.7).
func TestAccessControl_AccessControlEntriesPerFabric(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "accesscontrol", "access-control-entries-per-fabric", 0)
	if err != nil {
		t.Fatalf("read access-control-entries-per-fabric: %v", err)
	}
	v, ok := harness.FindAttrUint(out, "AccessControlEntriesPerFabric")
	if !ok {
		t.Fatalf("AccessControlEntriesPerFabric not parsed:\n%s", out)
	}
	if v < 4 {
		t.Errorf("AccessControlEntriesPerFabric=%d, Matter mandates ≥ 4", v)
	}
}
