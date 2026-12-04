// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package connwatch

import (
	"context"
	"errors"
	"sync"
)

// ErrNotOwned is returned by [Recovery.Reconnect] for an interface the
// current source does not serve, and when no source is installed.
var ErrNotOwned = errors.New("recovery: interface not served by the central's connection")

// Source is the recovery of one bring-up generation: the interfaces its
// connection serves and the bookkeeping its [Watcher] rebuilt from the
// connection's events. Interface ids are wire interface ids.
type Source interface {
	// Owns reports whether the generation serves interfaceID.
	Owns(interfaceID string) bool
	// InRecoveryFor reports whether interfaceID is in recovery.
	InRecoveryFor(interfaceID string) bool
	// InRecovery reports whether any served interface is in recovery.
	InRecovery() bool
	// States returns the recovery state of every served interface that
	// has any, keyed by interface id.
	States() map[string]RecoveryState
	// Reconnect asks for interfaceID to be registered again and waits for
	// the outcome, bounded by ctx.
	Reconnect(ctx context.Context, interfaceID string) error
}

// Recovery is a central's view of its interfaces' recovery. A go-hmrpc
// ccu.Connection notices a lost registration and recovers it itself
// (ADR 0094); the view reads the [Source] of the bring-up generation that
// currently serves the central, so every reader — the central's state
// evaluation, the metrics, a reconnect request — keeps one handle across
// re-wirings. With no source installed nothing is in recovery.
type Recovery struct {
	mu  sync.RWMutex
	src Source
}

// NewRecovery returns a view with no source installed.
func NewRecovery() *Recovery { return &Recovery{} }

// Set installs the source of the generation that serves the central; nil
// removes it. The south-bound wiring installs one per bring-up and removes
// it on teardown.
func (r *Recovery) Set(s Source) {
	r.mu.Lock()
	r.src = s
	r.mu.Unlock()
}

func (r *Recovery) source() Source {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.src
}

// InRecovery reports whether any interface of the central is in recovery.
func (r *Recovery) InRecovery() bool {
	s := r.source()
	return s != nil && s.InRecovery()
}

// InRecoveryFor reports whether interfaceID is in recovery.
func (r *Recovery) InRecoveryFor(interfaceID string) bool {
	s := r.source()
	return s != nil && s.Owns(interfaceID) && s.InRecoveryFor(interfaceID)
}

// States returns the recovery state of every interface that has any,
// keyed by interface id; nil with no source installed.
func (r *Recovery) States() map[string]RecoveryState {
	s := r.source()
	if s == nil {
		return nil
	}
	return s.States()
}

// Reconnect asks the connection serving interfaceID to register it again
// and waits for the outcome. It answers [ErrNotOwned] for an interface no
// installed source serves.
func (r *Recovery) Reconnect(ctx context.Context, interfaceID string) error {
	s := r.source()
	if s == nil || !s.Owns(interfaceID) {
		return ErrNotOwned
	}
	return s.Reconnect(ctx, interfaceID)
}
