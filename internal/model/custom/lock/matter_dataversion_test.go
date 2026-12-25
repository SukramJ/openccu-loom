// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package lock

import (
	"context"
	"testing"

	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/datatype"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// combinedSrv holds a single DoorLockServer instance for both invoke and
// DataVersion checks. The device is built once per lock; tests still pin the one
// instance they read the counter from.
type combinedSrv struct {
	interfaces.MatterClusterServer
	interfaces.MatterClusterDataVersion
}

func getCombinedSrv(l *Lock) combinedSrv {
	servers := matterServers(l)
	s := servers[0]
	dv := s.(interfaces.MatterClusterDataVersion)
	return combinedSrv{s, dv}
}

// TestParityMatterJS_LockDataVersionBumpsOnInvokeLock verifies that a
// successful LockDoor invoke increments the cluster's DataVersion.
func TestParityMatterJS_LockDataVersionBumpsOnInvokeLock(t *testing.T) {
	t.Parallel()
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{})
	c := getCombinedSrv(r.lock)
	before := c.MatterDataVersion()

	if _, err := c.MatterInvoke(requesterCtx(), doorlockdef.CmdLockDoor, nil); err != nil {
		t.Fatalf("MatterInvoke(LockDoor): %v", err)
	}
	if after := c.MatterDataVersion(); after <= before {
		t.Fatalf("MatterDataVersion did not bump after LockDoor: before=%d after=%d", before, after)
	}
}

// TestParityMatterJS_LockDataVersionBumpsOnInvokeUnlock verifies that a
// successful UnlockDoor invoke increments DataVersion.
func TestParityMatterJS_LockDataVersionBumpsOnInvokeUnlock(t *testing.T) {
	t.Parallel()
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{})
	c := getCombinedSrv(r.lock)
	before := c.MatterDataVersion()

	if _, err := c.MatterInvoke(requesterCtx(), doorlockdef.CmdUnlockDoor, nil); err != nil {
		t.Fatalf("MatterInvoke(UnlockDoor): %v", err)
	}
	if after := c.MatterDataVersion(); after <= before {
		t.Fatalf("MatterDataVersion did not bump after UnlockDoor: before=%d after=%d", before, after)
	}
}

// TestParityMatterJS_LockDataVersionBumpsOnInvokeUnbolt verifies that a
// successful UnboltDoor invoke increments DataVersion.
func TestParityMatterJS_LockDataVersionBumpsOnInvokeUnbolt(t *testing.T) {
	t.Parallel()
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{SupportsOpen: true})
	c := getCombinedSrv(r.lock)
	before := c.MatterDataVersion()

	if _, err := c.MatterInvoke(requesterCtx(), doorlockdef.CmdUnboltDoor, nil); err != nil {
		t.Fatalf("MatterInvoke(UnboltDoor): %v", err)
	}
	if after := c.MatterDataVersion(); after <= before {
		t.Fatalf("MatterDataVersion did not bump after UnboltDoor: before=%d after=%d", before, after)
	}
}

// TestParityMatterJS_LockDataVersionMonotonicallyRises verifies that
// consecutive successful invokes each increment the counter strictly.
func TestParityMatterJS_LockDataVersionMonotonicallyRises(t *testing.T) {
	t.Parallel()
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{})
	c := getCombinedSrv(r.lock)

	cmds := []datatype.CommandID{doorlockdef.CmdLockDoor, doorlockdef.CmdUnlockDoor, doorlockdef.CmdLockDoor}
	for i, cmd := range cmds {
		prev := c.MatterDataVersion()
		if _, err := c.MatterInvoke(requesterCtx(), cmd, nil); err != nil {
			t.Fatalf("cmd %d: %v", i, err)
		}
		if next := c.MatterDataVersion(); next <= prev {
			t.Fatalf("cmd %d: DataVersion not monotonically rising: prev=%d next=%d", i, prev, next)
		}
	}
}

// TestParityMatterJS_LockDataVersionStableOnRead verifies that
// MatterRead does not alter DataVersion.
func TestParityMatterJS_LockDataVersionStableOnRead(t *testing.T) {
	t.Parallel()
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{})
	c := getCombinedSrv(r.lock)
	before := c.MatterDataVersion()

	c.MatterRead(context.Background(), doorlockdef.AttrLockState)
	c.MatterRead(context.Background(), doorlockdef.AttrLockType)
	c.MatterRead(context.Background(), 0xFFFD)

	if after := c.MatterDataVersion(); after != before {
		t.Fatalf("MatterRead bumped DataVersion: before=%d after=%d", before, after)
	}
}

// TestParityMatterJS_LockDataVersionStableOnFailedInvoke verifies that
// an invoke with an unknown command ID does not increment DataVersion.
func TestParityMatterJS_LockDataVersionStableOnFailedInvoke(t *testing.T) {
	t.Parallel()
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{})
	c := getCombinedSrv(r.lock)
	before := c.MatterDataVersion()

	if _, err := c.MatterInvoke(requesterCtx(), 0x99, nil); err == nil {
		t.Fatal("invoke of an unknown command succeeded")
	}

	if after := c.MatterDataVersion(); after != before {
		t.Fatalf("failed invoke bumped DataVersion: before=%d after=%d", before, after)
	}
}
