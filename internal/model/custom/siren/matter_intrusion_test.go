// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package siren

import (
	"context"
	"slices"
	"testing"

	"thingfabric.dev/go-fabric/datatype"

	smokecoalarmdef "thingfabric.dev/go-fabric/cluster/spec/smokecoalarm"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// alarmServerFor builds a SmokeSiren whose status reads st and returns the
// SmokeCOAlarm server the siren assembles, so a test asserts what a
// controller reads rather than an internal mapping.
func alarmServerFor(t *testing.T, st SmokeAlarmStatus) interface {
	MatterRead(ctx context.Context, attrID datatype.AttributeID) (any, bool)
} {
	t.Helper()
	s, _, statusDP := newSmokeSirenRig(t)
	srv := matterServers(t, s)[0]
	fireSmokeStatus(t, statusDP, string(st))
	return srv
}

// TestIntrusionIsNotReportedAsSmoke pins that an intrusion alarm driving the
// detector as a siren is not published to a Matter controller as a fire.
//
// SMOKE_DETECTOR_ALARM_STATUS carries INTRUSION_ALARM when the installation
// drove this smoke detector as a *siren* for a burglar alarm. It is a command
// the domain sent, not a detection the device made — which is why
// hmenum.SmokeDetectorAlarmStatusSmokeLabels deliberately excludes it, and why
// the safety classifier and the derived SMOKE_ALARM sensor both exclude it.
//
// On the Matter side both attributes are about smoke: SmokeState follows the
// smoke sensor, and ExpressedState SmokeAlarm says that the alarm being shown
// and sounded is a smoke alarm (matter.js
// packages/types/src/clusters/smoke-co-alarm.d.ts, SmokeAlarmAttributes and
// ExpressedState). An intrusion reported there tells a controller there is a
// fire, against the rule the rest of the domain follows.
func TestIntrusionIsNotReportedAsSmoke(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		status        SmokeAlarmStatus
		wantAlarm     smokecoalarmdef.AlarmStateEnum
		wantExpressed smokecoalarmdef.ExpressedStateEnum
		why           string
	}{
		{SmokeStatusIdleOff, smokecoalarmdef.AlarmStateNormal, smokecoalarmdef.ExpressedStateNormal, "idle"},
		{SmokeStatusPrimaryAlarm, smokecoalarmdef.AlarmStateCritical, smokecoalarmdef.ExpressedStateSmokeAlarm, "this detector sensed smoke"},
		{SmokeStatusSecondaryAlarm, smokecoalarmdef.AlarmStateWarning, smokecoalarmdef.ExpressedStateSmokeAlarm, "a peer detector sensed smoke"},
		{SmokeStatusIntrusion, smokecoalarmdef.AlarmStateNormal, smokecoalarmdef.ExpressedStateNormal, "the installation is using the sounder; no smoke was sensed"},
	} {
		srv := alarmServerFor(t, tc.status)
		if got, ok := srv.MatterRead(context.Background(), smokecoalarmdef.AttrSmokeState); !ok || got != uint8(tc.wantAlarm) {
			t.Errorf("SmokeState(%s) = (%v, %v), want (%d, true) — %s", tc.status, got, ok, tc.wantAlarm, tc.why)
		}
		if got, ok := srv.MatterRead(context.Background(), smokecoalarmdef.AttrExpressedState); !ok || got != uint8(tc.wantExpressed) {
			t.Errorf("ExpressedState(%s) = (%v, %v), want (%d, true) — %s", tc.status, got, ok, tc.wantExpressed, tc.why)
		}
	}
}

// TestSmokeMatterPlaneAgreesWithTheDomainsSmokeLabels pins the two planes
// against each other: whatever the domain counts as smoke is exactly what the
// Matter projection reports as a smoke alarm. Tests of either side alone
// cannot see a label on which the two disagree.
func TestSmokeMatterPlaneAgreesWithTheDomainsSmokeLabels(t *testing.T) {
	t.Parallel()

	for _, st := range []SmokeAlarmStatus{
		SmokeStatusIdleOff, SmokeStatusPrimaryAlarm, SmokeStatusSecondaryAlarm, SmokeStatusIntrusion,
	} {
		domainSaysSmoke := slices.Contains(hmenum.SmokeDetectorAlarmStatusSmokeLabels(), string(st))
		matterSaysSmoke := smokeStatusToAlarmState(st) != smokecoalarmdef.AlarmStateNormal
		if domainSaysSmoke != matterSaysSmoke {
			t.Errorf("%s: the domain says smoke=%v, the Matter projection says smoke=%v",
				st, domainSaysSmoke, matterSaysSmoke)
		}
	}
}
