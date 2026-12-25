// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// extended_events_test.go covers additional event types:
// DataPointValueReceivedEvent,
// ConnectionHealthChangedEvent, CacheInvalidatedEvent,
// RecoveryAttemptedEvent.

package hmevent_test

import (
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

func TestDataPointValueReceivedEventType(t *testing.T) {
	t.Parallel()
	e := hmevent.DataPointValueReceivedEvent{
		Base:           hmevent.NewBase(),
		CentralName:    "ccu1",
		InterfaceID:    "ccu1-HmIP-RF",
		ChannelAddress: "VCU0000001:1",
		Parameter:      "STATE",
		Value:          true,
	}
	if e.Type() != hmevent.EventTypeDataPointValueReceived {
		t.Fatalf("wrong event type: %s", e.Type())
	}
}

func TestConnectionHealthChangedEventType(t *testing.T) {
	t.Parallel()
	e := hmevent.ConnectionHealthChangedEvent{
		Base:                hmevent.NewBase(),
		CentralName:         "ccu1",
		InterfaceID:         "ccu1-HmIP-RF",
		IsHealthy:           false,
		FailureReason:       hmenum.FailureReasonNetwork,
		ConsecutiveFailures: 3,
	}
	if e.Type() != hmevent.EventTypeConnectionHealthChanged {
		t.Fatalf("wrong event type: %s", e.Type())
	}
}

func TestCacheInvalidatedEventType(t *testing.T) {
	t.Parallel()
	e := hmevent.CacheInvalidatedEvent{
		Base:            hmevent.NewBase(),
		CentralName:     "ccu1",
		CacheType:       hmenum.CacheTypeData,
		Reason:          hmenum.CacheInvalidationReasonDeviceRemoved,
		Scope:           "VCU0000001",
		EntriesAffected: 5,
	}
	if e.Type() != hmevent.EventTypeCacheInvalidated {
		t.Fatalf("wrong event type: %s", e.Type())
	}
}

func TestRecoveryAttemptedEventType(t *testing.T) {
	t.Parallel()
	e := hmevent.RecoveryAttemptedEvent{
		Base:          hmevent.NewBase(),
		CentralName:   "ccu1",
		InterfaceID:   "ccu1-HmIP-RF",
		AttemptNumber: 2,
		MaxAttempts:   10,
		StageReached:  hmenum.RecoveryStageAfterReconnect,
		Success:       true,
		ErrorMessage:  "",
	}
	if e.Type() != hmevent.EventTypeRecoveryAttempted {
		t.Fatalf("wrong event type: %s", e.Type())
	}
	if e.AttemptNumber != 2 {
		t.Fatalf("wrong attempt number: %d", e.AttemptNumber)
	}
}
