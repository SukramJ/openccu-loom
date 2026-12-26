// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

// Retained-flag drop tests for the CommandSubscriber. The MQTT broker
// replays every retained message on a topic at subscribe time, so a
// stale `mosquitto_pub -r` against any `*/set` topic would otherwise
// re-apply itself on every daemon restart. These tests assert each
// inbound write handler verbatim ignores retained messages.

import (
	"context"
	"testing"
)

func TestHandleDataPoint_RetainedDropped(t *testing.T) {
	t.Parallel()
	noop := NewNoopClient()
	topics := NewTopicBuilder("openccu-loom")
	sink := &fakeSink{}
	sub := NewCommandSubscriber(noop, topics, sink, nil)
	if err := sub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !noop.DeliverInboundRetained("openccu-loom/set/+/+/+/+/+/+",
		"openccu-loom/set/ccu-01/HmIP-RF/0001ABCD/1/values/STATE", []byte("true")) {
		t.Fatal("retained delivery rejected by subscriber lookup")
	}
	if got := sink.setValues.Load(); got != 0 {
		t.Fatalf("retained set produced sink call: setValues=%d", got)
	}
	// Sanity: a non-retained replay of the same shape DOES propagate.
	noop.DeliverInbound("openccu-loom/set/+/+/+/+/+/+",
		"openccu-loom/set/ccu-01/HmIP-RF/0001ABCD/1/values/STATE", []byte("true"))
	sub.WaitIdle()
	if got := sink.setValues.Load(); got != 1 {
		t.Fatalf("non-retained set blocked too: setValues=%d, want 1", got)
	}
}

func TestHandleSysvar_RetainedDropped(t *testing.T) {
	t.Parallel()
	noop := NewNoopClient()
	topics := NewTopicBuilder("openccu-loom")
	sink := &fakeSink{}
	sub := NewCommandSubscriber(noop, topics, sink, nil)
	if err := sub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	noop.DeliverInboundRetained("openccu-loom/set/+/hub/sysvars/+",
		"openccu-loom/set/ccu-01/hub/sysvars/Anwesenheit", []byte("true"))
	if got := sink.setSysvars.Load(); got != 0 {
		t.Fatalf("retained sysvar set produced sink call: setSysvars=%d", got)
	}
	noop.DeliverInbound("openccu-loom/set/+/hub/sysvars/+",
		"openccu-loom/set/ccu-01/hub/sysvars/Anwesenheit", []byte("true"))
	sub.WaitIdle()
	if got := sink.setSysvars.Load(); got != 1 {
		t.Fatalf("non-retained sysvar blocked: setSysvars=%d, want 1", got)
	}
}

func TestHandleProgram_RetainedDropped(t *testing.T) {
	t.Parallel()
	noop := NewNoopClient()
	topics := NewTopicBuilder("openccu-loom")
	sink := &fakeSink{}
	sub := NewCommandSubscriber(noop, topics, sink, nil)
	if err := sub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	noop.DeliverInboundRetained("openccu-loom/set/+/hub/programs/+/trigger",
		"openccu-loom/set/ccu-01/hub/programs/123/trigger", []byte("true"))
	if got := sink.triggers.Load(); got != 0 {
		t.Fatalf("retained program trigger fired sink: triggers=%d", got)
	}
	noop.DeliverInbound("openccu-loom/set/+/hub/programs/+/trigger",
		"openccu-loom/set/ccu-01/hub/programs/123/trigger", []byte("true"))
	sub.WaitIdle()
	if got := sink.triggers.Load(); got != 1 {
		t.Fatalf("non-retained trigger blocked: triggers=%d, want 1", got)
	}
}

func TestHandleServiceMethod_RetainedDropped(t *testing.T) {
	t.Parallel()
	noop := NewNoopClient()
	topics := NewTopicBuilder("openccu-loom")
	sink := &fakeSink{}
	cdp := &fakeCDPSink{}
	sub := NewCommandSubscriber(noop, topics, sink, nil).WithCDPSink(cdp)
	if err := sub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	noop.DeliverInboundRetained("openccu-loom/set/+/+/+/+/custom/+/+",
		"openccu-loom/set/ccu-01/HmIP-RF/0001ABCD/1/custom/climate/boost", []byte("true"))
	// The drop happens on a worker, not on the delivering goroutine, so a
	// zero-call assertion without this barrier would pass vacuously.
	sub.WaitIdle()
	if got := cdp.calls.Load(); got != 0 {
		t.Fatalf("retained service method dispatched: calls=%d", got)
	}
}

func TestHandleCDPInvoke_RetainedDropped(t *testing.T) {
	t.Parallel()
	noop := NewNoopClient()
	topics := NewTopicBuilder("openccu-loom")
	sink := &fakeSink{}
	cdp := &fakeCDPSink{}
	sub := NewCommandSubscriber(noop, topics, sink, nil).WithCDPSink(cdp)
	if err := sub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	noop.DeliverInboundRetained("openccu-loom/set/+/+/+/+/+/+",
		"openccu-loom/set/ccu-01/devices/0001ABCD/cdps/climate/boost", []byte(`{}`))
	// The drop happens on a worker, not on the delivering goroutine, so a
	// zero-call assertion without this barrier would pass vacuously.
	sub.WaitIdle()
	if got := cdp.calls.Load(); got != 0 {
		t.Fatalf("retained CDP invoke dispatched: calls=%d", got)
	}
}

func TestHandleWeekProfile_RetainedDropped(t *testing.T) {
	t.Parallel()
	noop := NewNoopClient()
	topics := NewTopicBuilder("openccu-loom")
	sink := &fakeSink{}
	wp := &fakeWPSink{}
	sub := NewCommandSubscriber(noop, topics, sink, nil).WithWeekProfileSink(wp)
	if err := sub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	noop.DeliverInboundRetained("openccu-loom/set/+/+/+/+/week_profile",
		"openccu-loom/set/ccu-01/HmIP-RF/0001ABCD/1/week_profile", []byte("P2"))
	// The drop happens on a worker, not on the delivering goroutine, so a
	// zero-call assertion without this barrier would pass vacuously.
	sub.WaitIdle()
	if got := wp.calls.Load(); got != 0 {
		t.Fatalf("retained week-profile set dispatched: calls=%d", got)
	}
}
