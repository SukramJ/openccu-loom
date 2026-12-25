// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package siren

import (
	"context"
	"sync"
	"testing"

	"thingfabric.dev/go-fabric/datatype"

	smokecoalarmdef "thingfabric.dev/go-fabric/cluster/spec/smokecoalarm"

	"thingfabric.dev/go-fabric/cluster/alarm"
	"thingfabric.dev/go-fabric/contract"
)

// recordingEmitter captures every event the alarm server emits.
type recordingEmitter struct {
	mu     sync.Mutex
	events []datatype.EventID
}

func (e *recordingEmitter) MatterEmitEvent(_ context.Context, _ datatype.EndpointNumber, _ datatype.ClusterID, event datatype.EventID, _ any, _ contract.EventPriority) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, event)
}

func (e *recordingEmitter) snapshot() []datatype.EventID {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]datatype.EventID(nil), e.events...)
}

// TestSmokeSirenEmitsSmokeAlarmEventOnConfirmedStatusChange pins that a
// CCU-confirmed status change reaches the alarm server's event path: the
// status DP's confirmed update must tell the server to diff, otherwise a
// subscribed controller never sees the SmokeAlarm event.
func TestSmokeSirenEmitsSmokeAlarmEventOnConfirmedStatusChange(t *testing.T) {
	t.Parallel()

	s, _, statusDP := newSmokeSirenRig(t)
	srv, ok := matterServers(t, s)[0].(*alarm.Server)
	if !ok {
		t.Fatalf("SmokeSiren assembles %T, want *alarm.Server", matterServers(t, s)[0])
	}
	rec := &recordingEmitter{}
	srv.SetMatterEventEmitter(rec)

	fireSmokeStatus(t, statusDP, string(SmokeStatusPrimaryAlarm))

	var got int
	for _, id := range rec.snapshot() {
		if id == smokecoalarmdef.EventSmokeAlarm {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("SmokeAlarm events emitted = %d (all events %v), want 1", got, rec.snapshot())
	}
}
