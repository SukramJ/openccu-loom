// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestAModeChangeOverMQTTWithoutTheCodeIsRefusedVisibly arms a zone and then
// asks for another mode as Home Assistant does: without a code, because the
// discovery says that arming needs none. The zone and its retained state stay
// as they are, and the journal says why. The master panel cannot carry a code
// at all; it reports the zone it could not arm.
func TestAModeChangeOverMQTTWithoutTheCodeIsRefusedVisibly(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{visibility: hmenum.DuressVisibilityFull})
	if err := sqlitestore.NewAlarmCodeStore(s.db).Upsert(t.Context(), sqlitestore.AlarmCodeRow{
		ID: "pin", Name: "pin", Kind: "pin", Hash: "$argon2id$x", Enabled: true, PermsJSON: `{"arm":true,"disarm":true}`,
	}); err != nil {
		t.Fatalf("seed code: %v", err)
	}
	s.repairZone(`{"modes":{"full":{},"perimeter":{}}}`)
	armRequired, disarmRequired := s.alarmSvc.EffectiveCodePolicy(t.Context(), panicZone)
	if armRequired || !disarmRequired {
		t.Fatalf("code required to arm = %v, to disarm = %v; want only to disarm", armRequired, disarmRequired)
	}

	sink := newAlarmMQTTSink(s.alarmSvc)
	var failed []string
	sink.setArmFailureHook(func(zoneID, _ string, _ hmenum.AlarmMode, _ []hmevent.AlarmBlockerDetail) {
		failed = append(failed, zoneID)
	})
	if err := sink.Arm(t.Context(), panicZone, hmenum.AlarmModeFull, ""); err != nil {
		t.Fatalf("arm from disarmed: %v", err)
	}
	state := func() (last string) {
		s.flushPlane()
		for _, p := range s.client.Published() {
			if p.Retain && strings.HasSuffix(p.Topic, "status/alarm/"+panicZone+"/panel") {
				last = string(p.Payload)
			}
		}
		return last
	}
	s.await("the armed state", func() bool { return strings.Contains(state(), "armed_away") })

	if err := sink.Arm(t.Context(), panicZone, hmenum.AlarmModePerimeter, ""); !errors.Is(err, engine.ErrInvalidCode) {
		t.Errorf("mode change: %v, want it refused", err)
	}
	if err := sink.MasterArm(t.Context(), hmenum.AlarmModePerimeter); !errors.Is(err, engine.ErrInvalidCode) || len(failed) != 1 {
		t.Errorf("master: %v, reported %v; want the zone refused and reported", err, failed)
	}
	if got := state(); !strings.Contains(got, "armed_away") {
		t.Errorf("retained state = %q, want armed_away", got)
	}
	faults, err := sqlitestore.NewAlarmJournalStore(s.db).Query(t.Context(), sqlitestore.AlarmJournalFilter{Class: hmenum.AlarmJournalClassFault, Limit: 10})
	// The master refusal is the same as the one before, so the journal counts it.
	if err != nil || len(faults) != 1 || faults[0].Event != "code_missing" {
		t.Errorf("faults = %+v (%v), want one missing code", faults, err)
	}
}
