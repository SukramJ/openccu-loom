// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"errors"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/codes"
	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestAModeChangeNeedsTheCodeOfADisarm arms a zone in full protection and
// arms it again from every source, over the real code store. The change to
// perimeter takes the interior away, so whoever cannot disarm without a code
// cannot do that without one either.
func TestAModeChangeNeedsTheCodeOfADisarm(t *testing.T) {
	t.Parallel()
	const (
		both, armOnly, disarmOnly, duress, duressArms = "1111", "2222", "3333", "4444", "5555"

		automatic = `{}`
		armCode   = `{"require_arm":true}`
		never     = `{"require_disarm":false}`
		neverArm  = `{"require_disarm":false,"require_arm":true}`
	)
	hashes := map[string]string{}
	for _, pin := range []string{both, armOnly, disarmOnly, duress, duressArms} {
		hash, err := codes.HashPIN(pin)
		if err != nil {
			t.Fatalf("hash: %v", err)
		}
		hashes[pin] = hash
	}
	perms := map[string]string{
		both: `{"arm":true,"disarm":true}`, armOnly: `{"arm":true}`, disarmOnly: `{"disarm":true}`, duress: `{"arm":true,"disarm":true}`,
		duressArms: `{"arm":true}`,
	}
	const full, perimeter, disarmed = hmenum.AlarmModeFull, hmenum.AlarmModePerimeter, hmenum.AlarmModeDisarmed
	for name, tc := range map[string]struct {
		policy  string
		noCodes bool
		from    hmenum.AlarmMode
		to      hmenum.AlarmMode
		source  string
		code    string
		exit    bool
		refused bool
		duress  bool
	}{
		"MQTT without a code":             {policy: automatic, from: full, to: perimeter, source: "mqtt", refused: true},
		"MQTT during the exit delay":      {policy: automatic, from: full, to: perimeter, source: "mqtt", exit: true, refused: true},
		"MQTT to more protection":         {policy: automatic, from: perimeter, to: full, source: "mqtt", refused: true},
		"MQTT with a code":                {policy: automatic, from: full, to: perimeter, source: "mqtt", code: both},
		"a wrong code":                    {policy: automatic, from: full, to: perimeter, source: "mqtt", code: "9999", refused: true},
		"a code that only arms":           {policy: automatic, from: full, to: perimeter, source: "mqtt", code: armOnly, refused: true},
		"a code that only disarms":        {policy: automatic, from: full, to: perimeter, source: "mqtt", code: disarmOnly, refused: true},
		"arm code required, only arms":    {policy: armCode, from: full, to: perimeter, source: "mqtt", code: armOnly, refused: true},
		"arm code required, none":         {policy: neverArm, from: full, to: perimeter, source: "mqtt", refused: true},
		"a duress code":                   {policy: automatic, from: full, to: perimeter, source: "mqtt", code: duress, duress: true},
		"a duress code that only arms":    {policy: automatic, from: full, to: perimeter, source: "mqtt", code: duressArms, refused: true, duress: true},
		"no code needed to disarm":        {policy: never, from: full, to: perimeter, source: "mqtt"},
		"no codes exist":                  {policy: automatic, noCodes: true, from: full, to: perimeter, source: "mqtt"},
		"from disarmed":                   {policy: automatic, from: disarmed, to: perimeter, source: "mqtt"},
		"from disarmed, only arms":        {policy: automatic, from: disarmed, to: perimeter, source: "mqtt", code: armOnly},
		"the running mode":                {policy: automatic, from: full, to: full, source: "mqtt"},
		"system variable":                 {policy: automatic, from: full, to: perimeter, source: "sysvar", refused: true},
		"system variable from disarmed":   {policy: automatic, from: disarmed, to: perimeter, source: "sysvar"},
		"system variable, no code needed": {policy: never, from: full, to: perimeter, source: "sysvar"},
		"MCP":                             {policy: automatic, from: full, to: perimeter, source: "mcp", refused: true},
		"REST":                            {policy: automatic, from: full, to: perimeter, source: engine.CodeSourceRESTOperator},
		"REST with a code that only arms": {policy: automatic, from: full, to: perimeter, source: engine.CodeSourceRESTOperator, code: armOnly},
		"WebSocket":                       {policy: automatic, from: full, to: perimeter, source: engine.CodeSourceWSOperator},
		"hmcli":                           {policy: automatic, from: full, to: perimeter, source: engine.CodeSourceHmcli},
		"keypad slot":                     {policy: automatic, from: full, to: perimeter, source: engine.CodeSourceKeypad},
		"remote key":                      {policy: automatic, from: full, to: perimeter, source: engine.CodeSourceRemote},
		"schedule":                        {policy: automatic, from: full, to: perimeter, source: alarmSourceSchedule},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f := newZoneFaultFixture(t)
			f.zone("eg", `{"modes":{"full":{"exit_delay_s":60},"perimeter":{"exit_delay_s":60}},"code_policy":`+tc.policy+`}`)
			for pin, hash := range hashes {
				if tc.noCodes {
					break
				}
				if err := f.stores.Codes.Upsert(ctx, sqlitestore.AlarmCodeRow{
					ID: pin, Name: pin, Kind: "pin", Hash: hash, Enabled: true, Duress: pin == duress || pin == duressArms, PermsJSON: perms[pin],
				}); err != nil {
					t.Fatalf("store code: %v", err)
				}
			}
			f.start()
			reports := 0
			f.svc.Bus().Subscribe(func(e hmevent.AlarmDuressEvent) { reports++ })
			eng := f.svc.Engine()
			if tc.from != disarmed {
				if _, err := eng.Arm(ctx, "eg", engine.ArmRequest{Mode: tc.from, SkipDelay: !tc.exit, Source: engine.CodeSourceRESTOperator}); err != nil {
					t.Fatalf("arm: %v", err)
				}
			}
			before, _ := eng.Zone("eg")
			_, err := eng.Arm(ctx, "eg", engine.ArmRequest{Mode: tc.to, SkipDelay: true, Source: tc.source, Code: tc.code})
			after, _ := eng.Zone("eg")
			if (reports == 1) != tc.duress || reports > 1 {
				t.Errorf("%d duress reports, want one = %v", reports, tc.duress)
			}
			if tc.refused {
				if !errors.Is(err, engine.ErrInvalidCode) || after.Mode != before.Mode || after.State != before.State {
					t.Errorf("answered %v, zone %s/%s, want a refusal and %s/%s", err, after.State, after.Mode, before.State, before.Mode)
				}
				return
			}
			if err != nil || after.Mode != tc.to || after.State != hmenum.AlarmZoneStateArmed {
				t.Errorf("answered %v, zone %s/%s, want armed/%s", err, after.State, after.Mode, tc.to)
			}
		})
	}
}
