// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub_test

import (
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// A refresh reads every value at the start of its request; a change pushed
// after that start is newer, and the refresh's value must not replace it.
func TestOnValueObservedKeepsTheLaterObservation(t *testing.T) {
	t.Parallel()
	sv := hub.NewSysvar("ccu", "Temperatur", "", hmenum.HubValueTypeFloat, nil)
	var notified []hmtypes.ParamValue
	sv.OnUpdate(func(_, next hmtypes.ParamValue) { notified = append(notified, next) })

	refreshStart := time.Now()
	pushedAt := refreshStart.Add(200 * time.Millisecond)
	if !sv.OnValueObserved(hmtypes.FloatValue(21.5), pushedAt) {
		t.Fatal("the pushed value was not recorded")
	}
	if sv.OnValueObserved(hmtypes.FloatValue(20), refreshStart) {
		t.Error("a value read before the pushed change was recorded")
	}
	if v, _ := sv.Value(); !v.Equal(hmtypes.FloatValue(21.5)) {
		t.Errorf("value %v, want the pushed 21.5", v)
	}
	if len(notified) != 1 {
		t.Errorf("notified %v, want only the pushed value", notified)
	}

	// The same instant and a later one are recorded.
	if !sv.OnValueObserved(hmtypes.FloatValue(22), pushedAt) {
		t.Error("a value observed at the same instant was dropped")
	}
	if !sv.OnValueObserved(hmtypes.FloatValue(23), pushedAt.Add(time.Second)) {
		t.Error("a later value was dropped")
	}
	if v, _ := sv.Value(); !v.Equal(hmtypes.FloatValue(23)) {
		t.Errorf("value %v, want 23", v)
	}
}

// OnValue is an observation at the moment of the call: a refresh that
// started before it does not undo it either.
func TestOnValueCountsAsAnObservationNow(t *testing.T) {
	t.Parallel()
	sv := hub.NewSysvar("ccu", "Schalter", "", hmenum.HubValueTypeLogic, nil)
	// Strictly before the push: two time.Now calls can return the same
	// instant, and a value observed at the push's own instant is kept by
	// design (see TestOnValueObservedKeepsTheLaterObservation).
	refreshStart := time.Now().Add(-time.Millisecond)
	sv.OnValue(hmtypes.BoolValue(true))
	if sv.OnValueObserved(hmtypes.BoolValue(false), refreshStart) {
		t.Error("a refresh that started before OnValue replaced its value")
	}
	if v, _ := sv.Value(); !v.Equal(hmtypes.BoolValue(true)) {
		t.Errorf("value %v, want true", v)
	}
}
