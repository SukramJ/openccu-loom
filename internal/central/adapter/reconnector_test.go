// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"errors"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/connwatch"
)

// fakeRecoverySource serves one interface and records reconnect requests.
type fakeRecoverySource struct {
	iface string
	err   error
	calls []string
}

func (f *fakeRecoverySource) Owns(id string) bool                        { return id == f.iface }
func (f *fakeRecoverySource) InRecoveryFor(string) bool                  { return false }
func (f *fakeRecoverySource) InRecovery() bool                           { return false }
func (f *fakeRecoverySource) States() map[string]connwatch.RecoveryState { return nil }
func (f *fakeRecoverySource) Reconnect(_ context.Context, id string) error {
	f.calls = append(f.calls, id)
	return f.err
}

// registryWithRecovery registers one central.
func registryWithRecovery(t *testing.T, name string) (*central.Registry, *central.Unit) {
	t.Helper()
	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	return reg, unit
}

// TestReconnectDrivesTheServingConnection pins that a reconnect request
// reaches the connection serving the interface.
//
// An earlier form ran a synthetic pipeline whose step production never
// set, so every POST /interfaces/{id}/reconnect reported success without a
// byte reaching the CCU, masking the very outage the operator was trying
// to clear.
func TestReconnectDrivesTheServingConnection(t *testing.T) {
	t.Parallel()

	reg, unit := registryWithRecovery(t, "ccu-1")
	src := &fakeRecoverySource{iface: "ccu-1-HmIP-RF"}
	unit.Recovery.Set(src)

	if err := NewRecoveryReconnector(reg).Reconnect(context.Background(), "ccu-1", "ccu-1-HmIP-RF"); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}
	if len(src.calls) != 1 || src.calls[0] != "ccu-1-HmIP-RF" {
		t.Fatalf("connection saw reconnects %v, want exactly one for ccu-1-HmIP-RF", src.calls)
	}
}

// TestReconnectReportsTheConnectionsFailure pins that a failed
// re-registration reaches the caller instead of an empty success.
func TestReconnectReportsTheConnectionsFailure(t *testing.T) {
	t.Parallel()

	reg, unit := registryWithRecovery(t, "ccu-3")
	boom := errors.New("init refused")
	unit.Recovery.Set(&fakeRecoverySource{iface: "ccu-3-HmIP-RF", err: boom})

	err := NewRecoveryReconnector(reg).Reconnect(context.Background(), "ccu-3", "ccu-3-HmIP-RF")
	if !errors.Is(err, boom) {
		t.Fatalf("Reconnect = %v, want the connection's error", err)
	}
}

// TestReconnectOfAnUnservedInterfaceFails pins that an interface no
// connection serves reports a failure instead of an empty success.
func TestReconnectOfAnUnservedInterfaceFails(t *testing.T) {
	t.Parallel()

	reg, unit := registryWithRecovery(t, "ccu-2")
	err := NewRecoveryReconnector(reg).Reconnect(context.Background(), "ccu-2", "ccu-2-HmIP-RF")
	if !errors.Is(err, connwatch.ErrNotOwned) {
		t.Fatalf("Reconnect with no source = %v, want ErrNotOwned", err)
	}

	unit.Recovery.Set(&fakeRecoverySource{iface: "ccu-2-BidCos-RF"})
	err = NewRecoveryReconnector(reg).Reconnect(context.Background(), "ccu-2", "ccu-2-HmIP-RF")
	if !errors.Is(err, connwatch.ErrNotOwned) {
		t.Fatalf("Reconnect of an interface the source does not serve = %v, want ErrNotOwned", err)
	}
}
