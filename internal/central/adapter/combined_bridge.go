// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"log/slog"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// CombinedDataPoint is the narrow contract a combined data point
// must satisfy so [BridgeCombinedDataPoint] can publish its updates as
// [hmevent.DataPointValueChangedEvent] on the central event bus.
// combined.HSColor and combined.LevelCombined satisfy it.
//
// A combined type with only a typed `OnUpdate(fn func(old, next T))
// func()` fits through [AnyUpdateAdapter].
type CombinedDataPoint interface {
	OnAnyUpdate(fn func(old, next any)) func()
}

// BridgeCombinedDataPoint registers an OnAnyUpdate listener on the
// combined data point and translates each emission into a
// [hmevent.DataPointValueChangedEvent] on bus. The event reuses
// the synthetic parameter id (e.g. `HS_COLOR`) as the wire `Parameter` so MQTT topics render
// uniformly with regular data point topics under the channel
// address.
//
// Returns the unsubscribe closure. Idempotent re-registration is
// the caller's responsibility — typical use is one bridge per
// (channel, combined-DP) pair, installed at materialise time.
//
// Installed by materialiseCombinedDataPoints in device_pipeline.go, which
// runs from finishIngest — the shared post-ingest path both interface
// bring-up and hot-plug go through.
func BridgeCombinedDataPoint(
	bus *events.Bus,
	dp CombinedDataPoint,
	interfaceID, channelAddress, parameter string,
	logger *slog.Logger,
) func() {
	if bus == nil || dp == nil {
		return nil
	}
	return dp.OnAnyUpdate(func(_, next any) {
		newVal, err := hmtypes.NewParamValue(next)
		if err != nil {
			if logger != nil {
				logger.Debug("combined.bridge.skip",
					slog.String("channel", channelAddress),
					slog.String("param", parameter),
					slog.String("err", err.Error()))
			}
			return
		}
		bus.Publish(hmevent.DataPointValueChangedEvent{
			Base: hmevent.NewBase(),
			Key: hmtypes.DataPointKey{
				InterfaceID:    interfaceID,
				ChannelAddress: channelAddress,
				// Combined data points sit on a synthetic paramset
				// distinct from the wire VALUES paramset, so adapters
				// that route by paramset can tell derived aggregates
				// from raw wire values.
				ParamsetKey: hmenum.ParamsetKeyCombined,
				Parameter:   parameter,
			},
			OldValue: hmtypes.NoneValue(),
			NewValue: newVal,
		})
	})
}

// TypedCombinedSubscriber is the typed flavour of [CombinedDataPoint].
// [AnyUpdateAdapter] converts its callback into the `any`-typed signature
// [BridgeCombinedDataPoint] expects.
type TypedCombinedSubscriber[T any] interface {
	OnUpdate(fn func(old, next T)) func()
}

// AnyUpdateAdapter wraps a typed [TypedCombinedSubscriber] into a
// [CombinedDataPoint]. The wrapper allocates a small closure on
// each `OnAnyUpdate` call so the typed combined DP keeps its
// strongly-typed `OnUpdate` signature while fitting into the
// adapter's `any`-keyed bus-bridge plumbing. Only tests use it.
type AnyUpdateAdapter[T any] struct {
	Inner TypedCombinedSubscriber[T]
}

// OnAnyUpdate satisfies [CombinedDataPoint].
func (a AnyUpdateAdapter[T]) OnAnyUpdate(fn func(old, next any)) func() {
	if a.Inner == nil {
		return func() {}
	}
	return a.Inner.OnUpdate(func(old, next T) {
		fn(old, next)
	})
}
