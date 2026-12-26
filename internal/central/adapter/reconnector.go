// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/connwatch"
)

// RecoveryReconnector implements [Reconnector]: it asks the connection
// serving the interface to register it again and waits for the outcome.
//
// A request that no connection serves is an error, never a success without a
// call: it would hide the outage the operator is trying to clear.
type RecoveryReconnector struct {
	registry *central.Registry
}

// NewRecoveryReconnector constructs a reconnector over the registry's
// centrals.
func NewRecoveryReconnector(r *central.Registry) *RecoveryReconnector {
	return &RecoveryReconnector{registry: r}
}

// Reconnect implements [Reconnector].
func (rc *RecoveryReconnector) Reconnect(ctx context.Context, centralName, interfaceID string) error {
	c, ok := rc.registry.Get(centralName)
	if !ok {
		return fmt.Errorf("reconnector: unknown central %q", centralName)
	}
	if c.Recovery == nil {
		return fmt.Errorf("reconnector: central %q has no recovery view", centralName)
	}
	err := c.Recovery.Reconnect(ctx, interfaceID)
	if errors.Is(err, connwatch.ErrNotOwned) {
		return fmt.Errorf("reconnector: interface %q is not served on central %q: %w", interfaceID, centralName, err)
	}
	if err != nil {
		return fmt.Errorf("reconnector: %w", err)
	}
	return nil
}
