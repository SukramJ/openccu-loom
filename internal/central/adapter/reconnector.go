// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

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
// The request reaches the CCU or it fails. An earlier form ran a synthetic
// single-stage pipeline whose step production never set, so every request
// reported success without a byte reaching the CCU — which masked the very
// outage the operator was trying to clear.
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
