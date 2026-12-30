// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package auth

import (
	"context"
	"runtime"

	"golang.org/x/crypto/bcrypt"
)

// PasswordGate bounds how many password hashes are compared at the same time.
//
// A compare costs hundreds of milliseconds of CPU on purpose. The throttles in
// front of it count per source, so many sources together could still keep every
// core busy and starve the callbacks of the CCU. The gate leaves at least half
// of the cores to the rest of the daemon, where there is more than one; further
// compares wait for their turn.
//
// loom:reachable:reason="the field type of sqlite.UserStore.gate and MemoryUserStore.gate, both filled by NewPasswordGate"
type PasswordGate struct {
	slots chan struct{}
}

// NewPasswordGate returns a gate sized for this host.
func NewPasswordGate() *PasswordGate {
	return &PasswordGate{slots: make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2))}
}

// Compare reports whether password belongs to the bcrypt hash. It returns the
// error of ctx when that ended before it was this compare's turn. A nil gate
// compares at once.
func (g *PasswordGate) Compare(ctx context.Context, hash, password string) (bool, error) {
	if g != nil {
		select {
		case g.slots <- struct{}{}:
			defer func() { <-g.slots }()
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil, nil
}
