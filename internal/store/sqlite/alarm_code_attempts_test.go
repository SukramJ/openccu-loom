// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"slices"
	"testing"
)

// TestAlarmCodeAttemptStoreRoundTrip pins that a source is stored once with
// its latest values, and that sources whose last failure is too old go.
func TestAlarmCodeAttemptStoreRoundTrip(t *testing.T) {
	t.Parallel()
	s := NewAlarmCodeAttemptStore(openTestDB(t, "attempts.db"))
	want := AlarmCodeAttemptsRow{Source: "mqtt", Fails: 0, Lockouts: 2, LockedUntilMS: 9000, LastFailureMS: 5000}
	for _, r := range []AlarmCodeAttemptsRow{
		{Source: "keypad:1", Fails: 1, LastFailureMS: 1000},
		{Source: "mqtt", Fails: 4, Lockouts: 1, LastFailureMS: 4000},
		want,
	} {
		if err := s.SaveAttempts(t.Context(), r, 2000); err != nil {
			t.Fatalf("save %+v: %v", r, err)
		}
	}
	got, err := s.LoadAttempts(t.Context())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !slices.Equal(got, []AlarmCodeAttemptsRow{want}) {
		t.Errorf("attempts = %+v, want only %+v", got, want)
	}
}
