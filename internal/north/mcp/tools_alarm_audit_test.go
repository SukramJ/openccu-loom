// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

type auditAlarm struct{ err error }

func (auditAlarm) Zones() []engine.ZoneSnapshot { return nil }

func (auditAlarm) TriggeredMotionSensors(string) []engine.TriggeredMotionSensor { return nil }

func (a auditAlarm) Arm(context.Context, string, hmenum.AlarmMode) error { return a.err }

func (a auditAlarm) Disarm(context.Context, string) error { return a.err }

func (auditAlarm) ResetMotion(context.Context, string) (reset, failed int) { return 1, 0 }

// TestToolWritesAreRecorded wants from each tool the entry its REST twin
// writes, by the account behind the assistant.
func TestToolWritesAreRecorded(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tool   string
		args   map[string]any
		action audit.Action
		note   string
	}{
		{"arm_alarm_zone", map[string]any{"zone_id": "eg", "mode": "full"}, audit.ActionAlarmArm, "zone=eg mode=full"},
		{"disarm_alarm_zone", map[string]any{"zone_id": "eg"}, audit.ActionAlarmDisarm, "zone=eg"},
		{"reset_motion", map[string]any{}, audit.ActionAlarmMotionReset, "zone=all"},
		{"trigger_matter_diagnosis", map[string]any{"kind": "startup"}, audit.ActionDiagnosticReport, "matter kind=startup source=mcp"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			t.Parallel()
			run := func(alarm auditAlarm) (*audit.Buffer, bool) {
				buf := audit.NewBuffer(4)
				cs := serveMCPAs(t, matterAdmin, mcp.Deps{
					Alarm: alarm, AlarmControl: alarm, MatterDiagnostics: &fakeMatterDiagnostics{}, Audit: buf, AllowWrites: true,
				})
				return buf, callTool(t, cs, tc.tool, tc.args).IsError
			}
			buf, failed := run(auditAlarm{})
			rows := buf.List(4)
			if failed || len(rows) != 1 || rows[0].Action != tc.action || rows[0].Note != tc.note || rows[0].User != "admin" {
				t.Fatalf("failed=%t entries=%+v, want one %s %q by admin", failed, rows, tc.action, tc.note)
			}
			if tc.action != audit.ActionAlarmArm && tc.action != audit.ActionAlarmDisarm {
				return // these two have no failure to refuse
			}
			if buf, failed = run(auditAlarm{err: errors.New("refused")}); !failed || buf.Len() != 0 {
				t.Errorf("failed=%t with %d entries, want a failure and none", failed, buf.Len())
			}
		})
	}
}
