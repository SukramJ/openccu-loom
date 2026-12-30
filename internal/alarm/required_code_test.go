// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/codes"
	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// A zone set to always ask for a code before a disarm asks for it without a
// valid PIN as well. Then only a source that identifies itself in another way
// can disarm it, and the panel says that a code is needed. The default asks
// only while a PIN exists.
func TestAnExplicitDisarmCodeIsRequiredWithoutAPIN(t *testing.T) {
	t.Parallel()
	hash, err := codes.HashPIN("1234")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	expired := sqlitestore.AlarmCodeRow{
		ID: "guest", Name: "Guest", Kind: "pin", Hash: hash, Enabled: true,
		PermsJSON: `{"arm":true,"disarm":true}`, ValidUntilMS: time.Now().Add(-time.Hour).UnixMilli(),
	}
	const always, automatic, never = `{"require_disarm":true}`, `{}`, `{"require_disarm":false}`
	for name, tc := range map[string]struct {
		policy, source string
		refused        bool
	}{
		"always, MQTT":       {always, "mqtt", true},
		"always, sysvar":     {always, "sysvar", true},
		"always, MCP":        {always, "mcp", true},
		"always, REST":       {always, engine.CodeSourceRESTOperator, false},
		"always, WebSocket":  {always, engine.CodeSourceWSOperator, false},
		"always, hmcli":      {always, engine.CodeSourceHmcli, false},
		"always, keypad":     {always, engine.CodeSourceKeypad, false},
		"always, remote key": {always, engine.CodeSourceRemote, false},
		"automatic, MQTT":    {automatic, "mqtt", false},
		"never, MQTT":        {never, "mqtt", false},
	} {
		for _, rows := range [][]sqlitestore.AlarmCodeRow{nil, {expired}} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				f := newZoneFaultFixture(t)
				f.zone("eg", `{"modes":{"full":{},"perimeter":{}},"code_policy":`+tc.policy+`}`)
				for _, row := range rows {
					if err := f.stores.Codes.Upsert(ctx, row); err != nil {
						t.Fatalf("store code: %v", err)
					}
				}
				f.start()
				eng := f.svc.Engine()
				if _, err := eng.Arm(ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, SkipDelay: true, Source: engine.CodeSourceRESTOperator}); err != nil {
					t.Fatalf("arm: %v", err)
				}
				if _, advertised := f.svc.EffectiveCodePolicy(ctx, "eg"); advertised != (tc.policy == always) {
					t.Errorf("the panel says a code is needed: %v", advertised)
				}
				_, err := eng.Arm(ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModePerimeter, SkipDelay: true, Source: tc.source})
				if errors.Is(err, engine.ErrInvalidCode) != tc.refused {
					t.Errorf("change of the mode answered %v, want refused = %v", err, tc.refused)
				}
				err = eng.Disarm(ctx, "eg", "", tc.source)
				if errors.Is(err, engine.ErrInvalidCode) != tc.refused {
					t.Errorf("disarm answered %v, want refused = %v", err, tc.refused)
				}
				if zone, _ := eng.Zone("eg"); (zone.State == hmenum.AlarmZoneStateDisarmed) == tc.refused {
					t.Errorf("zone is %s, want refused = %v", zone.State, tc.refused)
				}
			})
		}
	}
}

// Commands that are refused or change nothing do not let the journal grow with
// their number.
func TestRepeatedCommandsDoNotFillTheJournal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hash, err := codes.HashPIN("1234")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	pin := sqlitestore.AlarmCodeRow{ID: "a", Name: "Owner", Kind: "pin", Hash: hash, Enabled: true, PermsJSON: `{"arm":true}`}
	for name, tc := range map[string]struct {
		pins   []sqlitestore.AlarmCodeRow
		policy string
		do     func(*engine.Engine) error
	}{
		"no code entered": {[]sqlitestore.AlarmCodeRow{pin}, `{}`, func(e *engine.Engine) error {
			return e.Disarm(ctx, "eg", "", "mqtt")
		}},
		"no code exists": {nil, `{"require_disarm":true}`, func(e *engine.Engine) error {
			return e.Disarm(ctx, "eg", "", "mqtt")
		}},
		"code may not disarm": {[]sqlitestore.AlarmCodeRow{pin}, `{}`, func(e *engine.Engine) error {
			return e.DisarmWithCode(ctx, "eg", "", "mqtt", "1234")
		}},
		"nothing to silence": {nil, `{}`, func(e *engine.Engine) error {
			return e.Silence(ctx, "eg", "", "mqtt")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newZoneFaultFixture(t)
			f.zone("eg", `{"modes":{"full":{}},"code_policy":`+tc.policy+`}`)
			for _, row := range tc.pins {
				if err := f.stores.Codes.Upsert(ctx, row); err != nil {
					t.Fatalf("store code: %v", err)
				}
			}
			f.start()
			eng := f.svc.Engine()
			if _, err := eng.Arm(ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, SkipDelay: true, Source: engine.CodeSourceRESTOperator}); err != nil {
				t.Fatalf("arm: %v", err)
			}
			rows := func() int {
				got, err := f.stores.Journal.Query(ctx, sqlitestore.AlarmJournalFilter{Limit: 1000})
				if err != nil {
					t.Fatalf("list: %v", err)
				}
				return len(got)
			}
			before := rows()
			for range 20 {
				_ = tc.do(eng)
			}
			if got := rows() - before; got != 1 {
				t.Errorf("20 equal commands left %d entries, want 1", got)
			}
		})
	}
}
