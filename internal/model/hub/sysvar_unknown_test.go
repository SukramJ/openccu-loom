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

// A value the backend stops knowing leaves the variable without a value:
// no reader sees the last one as current, the handlers and the notifier see
// a none next value once, and the next known value is a first observation
// again.
func TestSysvarOnValueUnknownClearsTheValue(t *testing.T) {
	t.Parallel()
	sv := hub.NewSysvar("ccu", "Sonnenazimut", "", hmenum.HubValueTypeFloat, nil)
	var updates, notified []hmtypes.ParamValue
	sv.OnUpdate(func(_, next hmtypes.ParamValue) { updates = append(updates, next) })
	sv.ValueNotifier = func(_ string, _, next hmtypes.ParamValue) { notified = append(notified, next) }

	if sv.ValueUnknown() {
		t.Error("a variable not observed yet reports unknown")
	}
	if sv.OnValueUnknown(time.Now()) {
		t.Error("a variable without a value changed on unknown")
	}
	if !sv.ValueUnknown() {
		t.Error("unknown before the first observation was not recorded")
	}
	sv.OnValue(hmtypes.FloatValue(181.5))
	before := sv.LastChangedAt()
	time.Sleep(2 * time.Millisecond)

	if !sv.OnValueUnknown(time.Now()) {
		t.Fatal("unknown did not change a variable that held a value")
	}
	if v, ok := sv.Value(); ok || !v.IsNone() {
		t.Errorf("Value() = %v, %v; want none, false", v, ok)
	}
	if _, ok := sv.ConfirmedValue(); ok {
		t.Error("ConfirmedValue reports a value")
	}
	if _, ok := sv.Record(); ok {
		t.Error("Record reports a value a later run would recall")
	}
	if !sv.LastSeenAt().IsZero() {
		t.Error("LastSeenAt is set for a variable without a value")
	}
	if !sv.LastChangedAt().After(before) {
		t.Error("the change to unknown did not move the change time")
	}
	if p, ok := sv.PreviousValue(); !ok || !p.Equal(hmtypes.FloatValue(181.5)) {
		t.Errorf("PreviousValue = %v, %v; want 181.5", p, ok)
	}
	if !sv.ValueUnknown() {
		t.Error("ValueUnknown is false after unknown")
	}
	if sv.OnValueUnknown(time.Now()) {
		t.Error("a second unknown changed the variable again")
	}

	sv.OnValue(hmtypes.FloatValue(181.5))
	if v, ok := sv.Value(); !ok || !v.Equal(hmtypes.FloatValue(181.5)) {
		t.Errorf("Value() = %v, %v after the value came back", v, ok)
	}
	if sv.ValueUnknown() {
		t.Error("ValueUnknown is still true after the value came back")
	}
	want := []hmtypes.ParamValue{hmtypes.FloatValue(181.5), hmtypes.NoneValue(), hmtypes.FloatValue(181.5)}
	for _, got := range [][]hmtypes.ParamValue{updates, notified} {
		if len(got) != len(want) {
			t.Fatalf("saw %v, want %v", got, want)
		}
		for i := range want {
			if !got[i].Equal(want[i]) || got[i].Kind != want[i].Kind {
				t.Errorf("event %d = %v, want %v", i, got[i], want[i])
			}
		}
	}
}

// Unknown follows the order of observations both ways: a refresh that read
// unknown before a pushed value does not clear it, and a refresh that read
// a value before a pushed unknown does not bring the value back.
func TestSysvarOnValueUnknownKeepsTheLaterObservation(t *testing.T) {
	t.Parallel()
	sv := hub.NewSysvar("ccu", "Sonnenhöhe", "", hmenum.HubValueTypeFloat, nil)
	refreshStart := time.Now()
	pushedAt := refreshStart.Add(200 * time.Millisecond)

	sv.OnValueObserved(hmtypes.FloatValue(12), pushedAt)
	if sv.OnValueUnknown(refreshStart) {
		t.Error("an unknown read before the pushed value cleared it")
	}
	if _, ok := sv.Value(); !ok {
		t.Fatal("the pushed value is gone")
	}

	later := pushedAt.Add(time.Second)
	if !sv.OnValueUnknown(later) {
		t.Fatal("a later unknown was dropped")
	}
	if sv.OnValueObserved(hmtypes.FloatValue(12), pushedAt) {
		t.Error("a value read before the pushed unknown was recorded")
	}
	if _, ok := sv.Value(); ok {
		t.Error("the variable holds a value again")
	}
}
