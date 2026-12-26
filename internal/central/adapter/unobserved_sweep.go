// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// UnobservedSweep walks every device of every central registered in
// [central.Registry] and triggers a [device.Device.LoadValue] for each data
// point that has no observed value yet; see [UnobservedSweep.sweepDevice] for
// which ones it covers. The daemon runs it through
// [StartUnobservedSweepLoop]. It also satisfies
// [coordinators.UnobservedSweepRunner], which no production code sets on the
// reconciler.
//
// The sweep skips data points that are already observed, so a second call
// after a successful boot is a no-op map walk. CCU calls only happen for
// stragglers: values that `fetch_all_device_data` did not include and that no
// push event has delivered yet.
type UnobservedSweep struct {
	registry *central.Registry
	logger   *slog.Logger
}

// NewUnobservedSweep wires the runner against the given registry. The
// logger is optional; pass nil to silence per-DP failure traces.
func NewUnobservedSweep(reg *central.Registry, logger *slog.Logger) *UnobservedSweep {
	return &UnobservedSweep{registry: reg, logger: logger}
}

// SweepUnobserved implements [coordinators.UnobservedSweepRunner].
// Returns the count of DPs that transitioned from unobserved to
// observed during this run (loaded) and the count that errored
// (errored). Both counts cover every central in the registry.
func (s *UnobservedSweep) SweepUnobserved(ctx context.Context) (loaded, errored int) {
	if s == nil || s.registry == nil {
		return 0, 0
	}
	for _, unit := range s.registry.List() {
		if unit == nil {
			continue
		}
		l, e := s.sweepCentral(ctx, unit)
		loaded += l
		errored += e
	}
	return loaded, errored
}

// sweepCentral walks a single central, for [UnobservedSweep.SweepUnobserved]
// and [UnobservedSweep.SweepUnobservedForCentral].
func (s *UnobservedSweep) sweepCentral(ctx context.Context, unit *central.Unit) (loaded, errored int) {
	for _, d := range unit.ModelRegistry.List() {
		l, e := s.sweepDevice(ctx, d)
		loaded += l
		errored += e
	}
	return loaded, errored
}

// sweepDevice walks one device's unobserved DPs and tries
// [device.Device.LoadValue] for each. The sweep covers:
//
//  1. [hmenum.RelevantInitParameters] on channel 0 (UNREACH, STICKY_UNREACH,
//     CONFIG_PENDING).
//  2. Readable events on every channel.
//  3. Every visible readable data point on every channel. A battery device
//     that was asleep or unreachable at boot gets its values here, so its
//     entities leave `unavailable` without waiting for a push event.
//
// Every step skips DPs that are already observed.
func (s *UnobservedSweep) sweepDevice(ctx context.Context, d *device.Device) (loaded, errored int) {
	if d == nil {
		return 0, 0
	}
	// Channel-0 [hmenum.RelevantInitParameters] — the same shared set the
	// bootstrap seed walks, so a member added there takes effect on both
	// paths. This pass deliberately has no visibility gate: an invisible
	// channel-0 UNREACH is reachable only here, never through the broad
	// third pass below, which skips NoCreate data points.
	ch0 := d.Channel(d.Address + ":0")
	if ch0 != nil {
		for _, p := range hmenum.RelevantInitParameters {
			dp := ch0.Parameter(p)
			if dp == nil {
				continue
			}
			if _, observed := dp.RawValue(); observed {
				continue
			}
			l, e := s.tryLoad(ctx, d, ch0.Address, p)
			loaded += l
			errored += e
		}
	}
	// Readable events on every channel — buttons / impulse / device-error.
	for _, ch := range d.Channels() {
		for _, dp := range ch.DataPoints() {
			if !isReadableEventDP(dp) {
				continue
			}
			if _, observed := dp.RawValue(); observed {
				continue
			}
			l, e := s.tryLoad(ctx, d, ch.Address, dp.Parameter())
			loaded += l
			errored += e
		}
	}
	// All visible readable data points that have no observed value yet. What
	// the two passes above loaded is skipped by the observed check.
	for _, ch := range d.Channels() {
		for _, dp := range ch.DataPoints() {
			if _, observed := dp.RawValue(); observed {
				continue
			}
			if !isLoadableValueDP(dp) {
				continue
			}
			l, e := s.tryLoad(ctx, d, ch.Address, dp.Parameter())
			loaded += l
			errored += e
		}
	}
	return loaded, errored
}

// isLoadableValueDP reports whether the sweep should attempt a LoadValue on
// the DP. Two gates:
//
//   - Visibility: DPs the model has marked NoCreate (ignored parameters,
//     suppression passes) are skipped, so the sweep does not wake battery
//     devices for entities that won't be exposed.
//   - The READ bit in OPERATIONS: write-only DPs (ACTION, COMMAND triggers)
//     cannot answer a getValue call.
//
// The generic data points implement both methods; a DP without them passes,
// which only test fixtures rely on.
func isLoadableValueDP(dp interface {
	RawValue() (any, bool)
	Parameter() hmenum.Parameter
},
) bool {
	// Skip DPs marked NoCreate / hidden by the materializer.
	if v, ok := dp.(interface{ Visible() bool }); ok && !v.Visible() {
		return false
	}
	// Skip non-readable DPs — getValue would fail anyway.
	type pdReader interface {
		ParameterData() hmproto.ParameterData
	}
	if r, ok := dp.(pdReader); ok {
		if r.ParameterData().Operations&hmenum.OperationsRead == 0 {
			return false
		}
	}
	return true
}

// tryLoad runs a single LoadValue and counts the outcome.
func (s *UnobservedSweep) tryLoad(ctx context.Context, d *device.Device, channelAddress string, p hmenum.Parameter) (loaded, errored int) {
	dpk := hmtypes.DataPointKey{
		InterfaceID:    d.InterfaceID,
		ChannelAddress: channelAddress,
		ParamsetKey:    hmenum.ParamsetKeyValues,
		Parameter:      string(p),
	}
	_, observed, err := d.LoadValue(ctx, dpk, hmenum.CallSourceManualOrScheduled, false)
	if err != nil {
		if s.logger != nil {
			s.logger.Debug("unobserved_sweep.load.failed",
				slog.String("address", channelAddress),
				slog.String("parameter", string(p)),
				slog.String("err", err.Error()))
		}
		return 0, 1
	}
	if !observed {
		// CCU returned a sentinel (no value available) — not a real
		// "loaded" transition. Treat as neither loaded nor errored.
		return 0, 0
	}
	return 1, 0
}
