// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestAlarmPanelWritesAreRecorded wants the audit row of its REST twin from
// every alarm write over the socket: once, with the operator, and never with
// the code that came with it.
func TestAlarmPanelWritesAreRecorded(t *testing.T) {
	t.Parallel()
	const pin = "4711"
	code := map[string]any{"name": "Anna", "kind": "pin", "pin": pin}
	for _, tc := range []struct {
		command string
		args    map[string]any
		action  audit.Action
		note    string
	}{
		{"alarm_panel.arm", map[string]any{"zone_id": "eg", "mode": "full", "skip_delay": true, "code": pin}, audit.ActionAlarmArm, "zone=eg mode=full"},
		{"alarm_panel.acknowledge", map[string]any{"zone_id": "eg", "code": pin}, audit.ActionAlarmAcknowledge, "zone=eg"},
		{"alarm_panel.silence", map[string]any{"zone_id": "eg", "code": pin}, audit.ActionAlarmSilence, "zone=eg"},
		{"alarm_panel.silence_all", nil, audit.ActionAlarmSilence, "zone=all"},
		{"alarm_panel.disarm", map[string]any{"zone_id": "eg", "code": pin}, audit.ActionAlarmDisarm, "zone=eg"},
		{"alarm_panel.codes_create", map[string]any{"code": code}, audit.ActionAlarmCodeChange, "code_create=c1"},
		{"alarm_panel.codes_update", map[string]any{"id": "c1", "code": code}, audit.ActionAlarmCodeChange, "code_update=c1"},
		{"alarm_panel.codes_delete", map[string]any{"id": "c1"}, audit.ActionAlarmCodeChange, "code_delete=c1"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			t.Parallel()
			h := newAlarmPanelHarness(t)
			h.seedZone("eg", "Erdgeschoss", oneModeZoneConfig())
			h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
			h.start()
			codes := newFakeWSAlarmCodeAdmin()
			buf := audit.NewBuffer(10)
			r := NewRouter()
			RegisterAlarmPanelCommands(r, AlarmPanelCommandsConfig{Panel: h, Codes: codes, Audit: buf})
			if tc.action != audit.ActionAlarmArm && tc.action != audit.ActionAlarmCodeChange {
				if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, SkipDelay: true}); err != nil {
					t.Fatal(err)
				}
				h.eng.HandleSensorEvent(h.ctx, "window", true)
			}
			if tc.note != "code_create=c1" && tc.action == audit.ActionAlarmCodeChange {
				if res := dispatchJSON(opCtx(), t, codesRouter(codes), "alarm_panel.codes_create", map[string]any{"code": code}); res.Error != nil {
					t.Fatal(res.Error)
				}
			}
			if res := dispatchJSON(opCtx(), t, r, tc.command, tc.args); res.Error != nil {
				t.Fatalf("%s: %+v", tc.command, res.Error)
			}
			rows := buf.List(10)
			if len(rows) != 1 || rows[0].Action != tc.action || rows[0].Note != tc.note || rows[0].User != alarmActor(opCtx()) {
				t.Fatalf("entries = %+v, want one %s %q by %q", rows, tc.action, tc.note, alarmActor(opCtx()))
			}
			if strings.Contains(fmt.Sprintf("%+v", rows[0]), pin) {
				t.Errorf("the entry carries the code: %+v", rows[0])
			}
		})
	}
}

type okAddonUpdater struct{ err error }

func (okAddonUpdater) Check(context.Context) error          { return nil }
func (u okAddonUpdater) InstallAsync(context.Context) error { return u.err }

func TestAddonUpdateInstallIsRecorded(t *testing.T) {
	t.Parallel()
	for _, err := range []error{nil, errors.New("refused")} {
		buf := audit.NewBuffer(4)
		r := NewRouter()
		RegisterExtendedCommands(r, ExtendedCommandsConfig{AddonUpdater: okAddonUpdater{err: err}, Audit: buf})
		dispatchJSON(opCtx(), t, r, "addon_update.install", nil)
		rows := buf.List(4)
		if err != nil {
			if len(rows) != 0 {
				t.Errorf("a refused install was recorded: %+v", rows)
			}
			continue
		}
		if len(rows) != 1 || rows[0].Action != audit.ActionAddonUpdateInstall {
			t.Errorf("entries = %+v, want one addon_update_install", rows)
		}
	}
}
