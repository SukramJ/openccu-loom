// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// hubRefresher reloads the hub data a lost registration may have missed.
type hubRefresher interface {
	RefreshSystemUpdate(ctx context.Context) error
	RefreshSysvars(ctx context.Context) error
	RefreshPrograms(ctx context.Context) error
}

// refreshHubAfterRecovery returns the hub half of a recovered interface's
// data load: system update first, so the firmware state is current before
// the user-visible data is reloaded, then sysvars, then programs.
//
// Each refresh is best-effort. Hub metadata travels over ReGa — the CCU's
// JSON-RPC web port — which can be slow or intermittently dropped (an
// overloaded CCU, or a firewall eating bursty HTTP), while the device data
// already arrived over the interface's own transport. A failure is logged
// and skipped: failing the reconnect over it would keep the interface's
// devices hidden, and the scheduler's periodic hub jobs repeat every
// refresh anyway. A nil hub refreshes nothing.
func refreshHubAfterRecovery(hub hubRefresher, central string, logger *slog.Logger) func(context.Context) error {
	if logger == nil {
		logger = slog.Default()
	}
	return func(ctx context.Context) error {
		if hub == nil {
			return nil
		}
		for _, r := range []struct {
			op string
			fn func(context.Context) error
		}{
			{"system_update", hub.RefreshSystemUpdate},
			{"sysvars", hub.RefreshSysvars},
			{"programs", hub.RefreshPrograms},
		} {
			if err := r.fn(ctx); err != nil {
				logger.Warn("recovery.hub_refresh.best_effort_failed",
					slog.String("central", central),
					slog.String("op", r.op),
					slog.String("err", err.Error()))
			}
		}
		return nil
	}
}

// newRecoveryLoadData builds the data load that follows a recovered
// interface's registration: the hub refresh first, then a full value reseed
// of exactly that interface.
//
// The reseed is what re-measures the devices after an outage. While the CCU
// was unreachable no event could arrive, so every value (and UNREACH) that
// changed in that window stays at its pre-outage state until the next event
// or the periodic reconciliation sweep. Reading the interface's values once
// the reconnect has succeeded closes that window.
//
// Both halves are best-effort, like the hub refresh itself: a failed reseed is
// logged and does not fail the recovery, because a recovery that never completes
// leaves the interface's devices hidden, while a missed reseed is repaired by
// the periodic sweep. The hub step's own result is returned unchanged.
//
// A nil seeder (a system without a bulk value source) skips the reseed.
func newRecoveryLoadData(
	hubRefresh func(context.Context) error,
	pipeline *DevicePipeline,
	iface hmenum.Interface,
	seeder ValueSeeder,
	logger *slog.Logger,
) func(context.Context) error {
	if logger == nil {
		logger = slog.Default()
	}
	return func(ctx context.Context) error {
		var hubErr error
		if hubRefresh != nil {
			hubErr = hubRefresh(ctx)
		}
		if seeder != nil && pipeline != nil {
			if err := pipeline.Reseed(ctx, iface, seeder, SeedFull, logger); err != nil {
				logger.Warn("recovery.reseed.best_effort_failed",
					slog.String("interface", string(iface)),
					slog.String("err", err.Error()))
			}
		}
		return hubErr
	}
}
