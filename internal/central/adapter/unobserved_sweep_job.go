// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
)

// DefaultUnobservedSweepInterval is the cadence at which
// [StartUnobservedSweepLoop] retries the values that are still missing. Five
// minutes is enough because every interface pushes its events: the loop is
// only a slow safety net for stragglers (event DPs that have not fired since
// the last CCU restart, values that fetch_all_device_data omitted).
const DefaultUnobservedSweepInterval = 5 * time.Minute

// StartUnobservedSweepLoop runs an [UnobservedSweep] in a dedicated
// goroutine that ticks at the given interval until ctx is cancelled.
// Returns a stop closure the caller MUST defer; the closure waits
// for the in-flight tick to complete before returning so the caller
// can rely on the goroutine being fully drained.
//
// The sweep walks every central in the registry;
// [UnobservedSweep.sweepDevice] says which data points it loads.
// Already-observed DPs are skipped without a CCU round-trip, so repeated
// ticks in steady state are pure map walks.
//
// Pass interval = 0 for [DefaultUnobservedSweepInterval]. A negative
// value disables the loop (returns a no-op stop closure without
// spawning a goroutine).
//
// The loop is a plain ticker of its own rather than a [scheduler.Scheduler]
// job, which keeps its lifecycle with the south-bound wiring that produces
// the devices the sweep walks.
func StartUnobservedSweepLoop(
	ctx context.Context,
	sweep *UnobservedSweep,
	interval time.Duration,
	logger *slog.Logger,
) (stop func()) {
	noop := func() {}
	if sweep == nil {
		return noop
	}
	if interval < 0 {
		return noop
	}
	if interval == 0 {
		interval = DefaultUnobservedSweepInterval
	}

	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})

	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				loaded, errored := sweep.SweepUnobserved(loopCtx)
				if logger != nil && (loaded > 0 || errored > 0) {
					logger.Debug("unobserved_sweep.tick",
						slog.Int("loaded", loaded),
						slog.Int("errored", errored))
				}
			}
		}
	}()

	return func() {
		cancel()
		<-done
	}
}

// SweepUnobservedForCentral sweeps one central for a caller that already
// holds its [*central.Unit]. No production code calls it;
// [StartUnobservedSweepLoop] uses [UnobservedSweep.SweepUnobserved], which
// walks every central.
func (s *UnobservedSweep) SweepUnobservedForCentral(ctx context.Context, unit *central.Unit) (loaded, errored int) {
	if s == nil || unit == nil {
		return 0, 0
	}
	return s.sweepCentral(ctx, unit)
}
