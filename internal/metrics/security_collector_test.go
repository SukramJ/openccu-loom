// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package metrics

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestSecurityCollectorCountsNoCovertReport sends a report that may be kept
// and one that may not, a silent panic or a duress code below the full
// visibility. A counter keeps what it counted, and anybody who may read the
// metrics sees it move.
func TestSecurityCollectorCountsNoCovertReport(t *testing.T) {
	t.Parallel()
	const class = hmenum.SecurityClassPanic
	bus := events.NewBus()
	c, stop := NewSecurityCollector(NewRegistry(), bus)
	defer stop()
	bus.Publish(hmevent.SecurityNotificationEvent{Base: hmevent.NewBase(), Class: class})
	if n := c.notifications[class].Value(); n != 0 {
		t.Errorf("a covert report moved the counter to %v", n)
	}
	bus.Publish(hmevent.SecurityNotificationEvent{Base: hmevent.NewBase(), Class: class, Retainable: true})
	if n := c.notifications[class].Value(); n != 1 {
		t.Errorf("counter = %v after an ordinary report, want 1", n)
	}
}
