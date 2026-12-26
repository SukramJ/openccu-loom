// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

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

// TestAHiddenPanicOpenedByTheRestartIsReported finds a silent panic contact
// active that was not when the daemon went down. The contact also belongs to
// the armed mode, as a stored configuration may say; it opens a hidden panic
// all the same, never an intrusion anybody can see.
func TestAHiddenPanicOpenedByTheRestartIsReported(t *testing.T) {
	t.Parallel()
	opts := panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, silent: true}
	opts.config = `{"always_on":true,"panic_silent":true,"modes":["full"]}`
	s := newPanicStack(t, opts)
	s.armFull()
	opts.after, opts.pressedAtBoot = s, true
	s = newPanicStack(t, opts)
	s.settle()
	if got, want := s.reports(), []string{"event panic"}; !slices.Equal(got, want) {
		t.Errorf("reports after the restart = %q, want %q", got, want)
	}
	if st := s.zoneState(); st != hmenum.AlarmZoneStateArmed {
		t.Errorf("the zone shows %s, want armed", st)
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
