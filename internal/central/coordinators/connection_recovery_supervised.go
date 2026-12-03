// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package coordinators

import (
	"context"
	"errors"
)

// SupervisedRecovery is the recovery of the interfaces a supervised
// connection owns: a go-hmrpc ccu.Connection notices a lost registration
// and recovers it itself (ADR 0094), and the connection's watcher keeps the
// bookkeeping this coordinator keeps for the interfaces it recovers.
//
// The coordinator reads it wherever it answers about recovery — whether an
// interface is in recovery, the metrics snapshot, the per-interface state,
// a reconnect request — so every reader sees the interfaces of both kinds
// through one surface. It never runs a pipeline for an interface the
// source owns.
type SupervisedRecovery interface {
	// Owns reports whether the source recovers interfaceID.
	Owns(interfaceID string) bool
	// InRecoveryFor reports whether interfaceID is in recovery.
	InRecoveryFor(interfaceID string) bool
	// InRecovery reports whether any owned interface is in recovery.
	InRecovery() bool
	// States returns the recovery state of every owned interface that has
	// any, keyed by interface id.
	States() map[string]SupervisedRecoveryState
	// Reconnect asks for interfaceID to be registered again and waits for
	// the outcome, bounded by ctx.
	Reconnect(ctx context.Context, interfaceID string) error
}

// SupervisedRecoveryState is one interface's recovery state as a
// [SupervisedRecovery] reports it.
type SupervisedRecoveryState struct {
	InterfaceRecoveryState
	// Exhausted is true once recovery reached its attempt cap.
	Exhausted bool
}

// ErrNotSupervised is returned by [ConnectionRecoveryCoordinator.ReconnectSupervised]
// for an interface no supervised connection owns.
var ErrNotSupervised = errors.New("recovery: interface not owned by a supervised connection")

// SetSupervised installs the source of the interfaces a supervised
// connection recovers; nil removes it. The south-bound wiring installs one
// per bring-up generation and removes it on teardown.
func (c *ConnectionRecoveryCoordinator) SetSupervised(s SupervisedRecovery) {
	c.mu.Lock()
	c.supervised = s
	c.mu.Unlock()
}

// supervisedSource returns the installed source, or nil.
func (c *ConnectionRecoveryCoordinator) supervisedSource() SupervisedRecovery {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.supervised
}

// ownedBySupervised reports whether a supervised connection recovers
// interfaceID, so no pipeline of this coordinator may run for it.
func (c *ConnectionRecoveryCoordinator) ownedBySupervised(interfaceID string) bool {
	s := c.supervisedSource()
	return s != nil && s.Owns(interfaceID)
}

// ReconnectSupervised asks the supervised connection that owns interfaceID
// to register it again and waits for the outcome. It answers
// [ErrNotSupervised] for an interface no such connection owns.
func (c *ConnectionRecoveryCoordinator) ReconnectSupervised(ctx context.Context, interfaceID string) error {
	s := c.supervisedSource()
	if s == nil || !s.Owns(interfaceID) {
		return ErrNotSupervised
	}
	return s.Reconnect(ctx, interfaceID)
}
