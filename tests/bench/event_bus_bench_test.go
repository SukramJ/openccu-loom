// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build bench

package bench

import (
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// BenchmarkEventBusPublish measures per-publish overhead for the typed
// generic event bus.
func BenchmarkEventBusPublish(b *testing.B) {
	bus := events.NewBus()
	bus.Subscribe(func(hmevent.DataPointValueChangedEvent) {})
	ev := hmevent.DataPointValueChangedEvent{
		Base:     hmevent.NewBaseAt(time.Now()),
		Key:      hmtypes.DataPointKey{ChannelAddress: "0001:1", Parameter: "STATE"},
		NewValue: hmtypes.BoolValue(true),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		bus.Publish(ev)
	}
}

// BenchmarkEventBusSubscribeUnsubscribe measures the cost of the
// subscription lifecycle — a hot path during daemon startup.
func BenchmarkEventBusSubscribeUnsubscribe(b *testing.B) {
	bus := events.NewBus()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		unsub := bus.Subscribe(func(hmevent.DataPointValueChangedEvent) {})
		unsub()
	}
}
