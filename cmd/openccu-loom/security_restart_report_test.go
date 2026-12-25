// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestAnIncidentOpenedByTheRestartIsReported lets an entry delay run out
// while the daemon is down. The engine opens the intrusion while it starts,
// before the security domain listens, and it has never been reported. The
// restart after that finds the same incident open and must not report it
// again.
func TestAnIncidentOpenedByTheRestartIsReported(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	opts := panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, button: true}
	s := newPanicStack(t, opts)
	s.armFull()
	s.contact(doorChan, true)
	s.await("the entry delay", func() bool { return s.zoneState() == hmenum.AlarmZoneStatePending })
	_ = s.svc.Stop(ctx)
	_ = s.alarmSvc.Stop(ctx)
	time.Sleep(2100 * time.Millisecond)

	opts.after = s
	s = newPanicStack(t, opts)
	s.await("the engine to raise the intrusion", func() bool { return s.zoneState() == hmenum.AlarmZoneStateTriggered })
	s.settle()
	if got, want := s.reports(), []string{"event intrusion"}; !slices.Equal(got, want) {
		t.Errorf("reports after the restart = %q, want %q", got, want)
	}

	opts.after = s
	s = newPanicStack(t, opts)
	s.settle()
	if s.zoneState() != hmenum.AlarmZoneStateTriggered {
		t.Fatal("the intrusion did not survive the second restart")
	}
	if got := s.reports(); len(got) != 0 {
		t.Errorf("reported again after the second restart: %q", got)
	}
}

func (s *panicStack) armFull() {
	s.t.Helper()
	if _, err := s.alarmSvc.Engine().Arm(context.Background(), panicZone, engine.ArmRequest{
		Mode: hmenum.AlarmModeFull, SkipDelay: true, Source: engine.CodeSourceRESTOperator,
	}); err != nil {
		s.t.Fatalf("arm: %v", err)
	}
}

// reports lists what the domain has reported over MQTT, by class.
func (s *panicStack) reports() []string {
	pubs := s.securityPublishes("event")
	out := make([]string, 0, len(pubs))
	for _, p := range pubs {
		out = append(out, s.line("event", p.Payload))
	}
	return brief(out, "class")
}

// zoneState is the state the alarm engine has the zone in.
func (s *panicStack) zoneState() hmenum.AlarmZoneState {
	snap, _ := s.alarmSvc.Engine().Zone(panicZone)
	return snap.State
}
