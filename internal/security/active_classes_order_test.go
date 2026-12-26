// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package security

import (
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/model/security"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestStateChangeKeepsTheClassOrder announces a state with several active
// classes over and over. Every announcement has to list them in the same
// order, the most severe first, and leave out the inactive one.
func TestStateChangeKeepsTheClassOrder(t *testing.T) {
	t.Parallel()
	snap := security.Snapshot{Classes: map[hmenum.SecurityClass]security.ClassState{
		hmenum.SecurityClassWater:     {Active: true},
		hmenum.SecurityClassPanic:     {Active: true},
		hmenum.SecurityClassIntrusion: {Active: true},
		hmenum.SecurityClassSmoke:     {Active: true},
		hmenum.SecurityClassTamper:    {},
	}}
	bus := events.NewBus()
	var got []hmenum.SecurityClass
	defer bus.Subscribe(func(e hmevent.SecurityStateChangedEvent) { got = e.ActiveClasses })()
	svc := &Service{bus: bus}

	want := []hmenum.SecurityClass{
		hmenum.SecurityClassSmoke, hmenum.SecurityClassIntrusion, hmenum.SecurityClassPanic, hmenum.SecurityClassWater,
	}
	for range 50 {
		svc.publishState(snap)
		if !slices.Equal(got, want) {
			t.Fatalf("active classes = %v, want %v", got, want)
		}
	}
}
