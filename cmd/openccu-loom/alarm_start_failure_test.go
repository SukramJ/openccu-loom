// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"fmt"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestPanicIsReportedWhenTheAlarmServiceFailedToStart starts the domains on
// a database the alarm service cannot come up on. It opens no incident then,
// so the security domain has to report every panic itself, as it does with
// the alarm system switched off.
func TestPanicIsReportedWhenTheAlarmServiceFailedToStart(t *testing.T) {
	t.Parallel()
	for _, silent := range []bool{false, true} {
		for _, button := range []bool{false, true} {
			t.Run(fmt.Sprintf("silent %v button %v", silent, button), func(t *testing.T) {
				t.Parallel()
				s := newPanicStack(t, panicStackOptions{
					visibility: hmenum.DuressVisibilityNotifyOnly, silent: silent, button: button,
					sql: `ALTER TABLE alarm_outputs RENAME TO alarm_outputs_gone`,
				})
				if s.alarmSvc.Running() {
					t.Fatal("the alarm service came up without its outputs table")
				}
				s.await("the plane to show that the alarm system is down", func() bool { return len(s.securityPublishes("health")) > 0 && s.retained("health").Val == true })
				if button {
					s.press()
				} else {
					s.contact(panicChannel, true)
				}
				s.await("the report", func() bool { return len(s.securityPublishes("event")) > 0 })
				s.settle()
				if n := len(s.securityPublishes("event")); n != 1 {
					t.Errorf("%d reports, want one", n)
				}
				if silent && len(s.securityPublishes("last_alarm")) != 0 {
					t.Error("the silent panic was retained")
				}
			})
		}
	}
}

// TestHiddenPanicReachesTheWebhookWhenTheAlarmServiceFailedToStart is the
// same at the level that allows the webhook only.
func TestHiddenPanicReachesTheWebhookWhenTheAlarmServiceFailedToStart(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{
		visibility: hmenum.DuressVisibilityHidden, silent: true, button: true,
		sql: `ALTER TABLE alarm_outputs RENAME TO alarm_outputs_gone`,
	})
	posts := s.webhookSink()
	s.press()
	s.await("the post", func() bool { return len(posts()) > 0 })
}

// TestOneUnreadableOutputLeavesTheAlarmSystemRunning stores an output
// nobody can read. The alarm service has to run without it: its sensors and
// every other output still protect the house.
func TestOneUnreadableOutputLeavesTheAlarmSystemRunning(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{
		visibility: hmenum.DuressVisibilityFull, button: true,
		sql: `INSERT INTO alarm_outputs (id, zone_id, class, config_json, created_at_ms, updated_at_ms)
VALUES ('bad', 'eg', 'notification', '{"broken":', 1, 1)`,
	})
	s.await("the plane to show the broken output", func() bool { return len(s.securityPublishes("health")) > 0 && s.retained("health").Val == true })
	s.press()
	s.await("the engine to raise the panic", func() bool { return s.triggers.Load() == 1 })
}
