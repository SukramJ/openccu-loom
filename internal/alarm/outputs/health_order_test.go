// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"testing"
)

// TestAFailureDuringARecoveryIsReportedLast lets an output fail while the
// recovery of another one is being reported. The recovery must not overtake
// the failure, for the system or for the zone.
func TestAFailureDuringARecoveryIsReportedLast(t *testing.T) {
	h := newHarness(t)
	reporting, goOn := make(chan struct{}), make(chan struct{})
	var system, zone []bool
	h.build(func(cfg *Config) {
		cfg.Health = func(healthy bool, _ string) {
			system = append(system, healthy)
			if healthy {
				close(reporting)
				<-goOn
			}
		}
		cfg.ZoneHealth = func(_ string, healthy bool) { zone = append(zone, healthy) }
	})
	h.mgr.noteFailure("sirA", "eg", "failed")
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.mgr.resolveFailure("sirA", "eg")
	}()
	<-reporting
	h.mgr.noteFailure("sirB", "eg", "failed")
	close(goOn)
	<-done
	if system[len(system)-1] || zone[len(zone)-1] {
		t.Errorf("reported system = %v, zone = %v; want the failure last", system, zone)
	}
}
