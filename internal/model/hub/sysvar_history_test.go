// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub_test

import (
	"context"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// memHistory is an in-memory [hub.SysvarHistory].
type memHistory struct {
	recall map[string]hub.SysvarRecord
	stored map[string]hub.SysvarRecord
}

func (m *memHistory) Recall(key string) (hub.SysvarRecord, bool) {
	r, ok := m.recall[key]
	return r, ok
}

func (m *memHistory) Store(_ context.Context, records map[string]hub.SysvarRecord) error {
	m.stored = records
	return nil
}

// A change moves the change time; an observation repeating the value moves
// only the seen time.
func TestSysvarChangeTimeMovesOnlyOnAChange(t *testing.T) {
	t.Parallel()
	sv := hub.NewSysvar("ccu", "Modus", "", hmenum.HubValueTypeInteger, nil)
	if !sv.LastChangedAt().IsZero() || !sv.LastSeenAt().IsZero() {
		t.Fatal("an unobserved variable reports a time")
	}
	sv.OnValue(hmtypes.IntValue(1))
	first := sv.LastChangedAt()
	if first.IsZero() {
		t.Fatal("the first observation set no change time")
	}
	time.Sleep(2 * time.Millisecond)
	sv.OnValue(hmtypes.IntValue(1))
	if !sv.LastChangedAt().Equal(first) {
		t.Errorf("a repeated value moved the change time to %v", sv.LastChangedAt())
	}
	if !sv.LastSeenAt().After(first) {
		t.Errorf("a repeated value left the seen time at %v", sv.LastSeenAt())
	}
	time.Sleep(2 * time.Millisecond)
	sv.OnValue(hmtypes.IntValue(2))
	if !sv.LastChangedAt().After(first) {
		t.Errorf("a change left the change time at %v", sv.LastChangedAt())
	}
}

// A variable created after a restart keeps the stored change time when its
// first value equals the stored one, and is stamped anew when it differs.
func TestSysvarRecallKeepsTheChangeTimeOfAnUnchangedValue(t *testing.T) {
	t.Parallel()
	changed := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	stored := hub.SysvarRecord{Value: hmtypes.FloatValue(21.5), LastSeenAt: changed.Add(time.Hour), LastChangedAt: changed}

	for _, tc := range []struct {
		name    string
		first   hmtypes.ParamValue
		recalls bool
	}{
		{"unchanged", hmtypes.FloatValue(21.5), true},
		{"changed", hmtypes.FloatValue(19), false},
		{"other kind", hmtypes.IntValue(21), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := hub.NewHub("ccu")
			sv := hub.NewSysvar("ccu", "Temperatur", "", hmenum.HubValueTypeFloat, nil)
			h.SetSysvarHistory(&memHistory{recall: map[string]hub.SysvarRecord{sv.KeySegment(): stored}})
			h.PrimeSysvar(sv)
			sv.OnValue(tc.first)
			if got := sv.LastChangedAt().Equal(changed); got != tc.recalls {
				t.Errorf("change time %v, recalled = %v, want %v", sv.LastChangedAt(), got, tc.recalls)
			}
			if sv.LastSeenAt().Equal(stored.LastSeenAt) {
				t.Error("the seen time came from the record, not from the observation")
			}
		})
	}
}

// A record is consumed by the first observation: a later change back to
// the stored value is a change.
func TestSysvarRecallAppliesOnlyToTheFirstObservation(t *testing.T) {
	t.Parallel()
	changed := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	h := hub.NewHub("ccu")
	sv := hub.NewSysvar("ccu", "Modus", "", hmenum.HubValueTypeInteger, nil)
	h.SetSysvarHistory(&memHistory{recall: map[string]hub.SysvarRecord{
		sv.KeySegment(): {Value: hmtypes.IntValue(1), LastChangedAt: changed},
	}})
	h.PrimeSysvar(sv)
	sv.OnValue(hmtypes.IntValue(2))
	sv.OnValue(hmtypes.IntValue(1))
	if sv.LastChangedAt().Equal(changed) {
		t.Error("a change back to the stored value took the stored change time")
	}
}

// On the first observation after a restart, a value that differs from the
// record takes the backend's write time when it lies between the record's
// last sighting (less one second) and now; any other write time leaves
// the observation's own stamp.
func TestSysvarObserveTakesTheWriteTimeOfAChangeWhileDown(t *testing.T) {
	t.Parallel()
	now := time.Now()
	seen := now.Add(-time.Hour).Truncate(time.Second).Add(400 * time.Millisecond)
	changed := seen.Add(-time.Hour)
	stored := hub.SysvarRecord{Value: hmtypes.FloatValue(21.5), LastSeenAt: seen, LastChangedAt: changed}
	inWindow := now.Add(-10 * time.Minute)

	for _, tc := range []struct {
		name     string
		record   bool
		observed bool
		value    hmtypes.ParamValue
		written  time.Time
		want     string // "written", "recalled" or "now"
	}{
		{"write in window", true, false, hmtypes.FloatValue(19), inWindow, "written"},
		{"write a second before the last sighting", true, false, hmtypes.FloatValue(19), seen.Add(-time.Second), "written"},
		{"write before the last sighting", true, false, hmtypes.FloatValue(19), seen.Add(-1100 * time.Millisecond), "now"},
		{"write in the future", true, false, hmtypes.FloatValue(19), now.Add(time.Hour), "now"},
		{"no write time", true, false, hmtypes.FloatValue(19), time.Time{}, "now"},
		{"unchanged value", true, false, hmtypes.FloatValue(21.5), inWindow, "recalled"},
		{"no record", false, false, hmtypes.FloatValue(19), inWindow, "now"},
		{"already observed", true, true, hmtypes.FloatValue(19), inWindow, "now"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := hub.NewHub("ccu")
			sv := hub.NewSysvar("ccu", "Temperatur", "", hmenum.HubValueTypeFloat, nil)
			hist := &memHistory{recall: map[string]hub.SysvarRecord{}}
			if tc.record {
				hist.recall[sv.KeySegment()] = stored
			}
			h.SetSysvarHistory(hist)
			h.PrimeSysvar(sv)
			if tc.observed {
				sv.OnValue(hmtypes.FloatValue(20))
			}
			before := time.Now()
			sv.Observe(hub.SysvarObservation{Value: tc.value, ObservedAt: before, WrittenAt: tc.written})
			got := sv.LastChangedAt()
			switch tc.want {
			case "written":
				if !got.Equal(tc.written) {
					t.Errorf("change time %v, want the write time %v", got, tc.written)
				}
			case "recalled":
				if !got.Equal(changed) {
					t.Errorf("change time %v, want the recalled %v", got, changed)
				}
			default:
				if got.Before(before) {
					t.Errorf("change time %v, want the observation's own stamp (>= %v)", got, before)
				}
			}
		})
	}
}

// StoreSysvars hands the history every observed variable, keyed by its key
// segment, and leaves out one never observed.
func TestStoreSysvarsWritesEveryObservedVariable(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	mem := &memHistory{}
	h.SetSysvarHistory(mem)
	seen := hub.NewSysvar("ccu", "Seen", "", hmenum.HubValueTypeInteger, nil)
	seen.OnValue(hmtypes.IntValue(7))
	h.PutSysvar(seen)
	h.PutSysvar(hub.NewSysvar("ccu", "Never", "", hmenum.HubValueTypeInteger, nil))
	if err := h.StoreSysvars(context.Background()); err != nil {
		t.Fatalf("StoreSysvars: %v", err)
	}
	if len(mem.stored) != 1 {
		t.Fatalf("stored %v, want only the observed variable", mem.stored)
	}
	r, ok := mem.stored[seen.KeySegment()]
	if !ok || !r.Value.Equal(hmtypes.IntValue(7)) || !r.LastChangedAt.Equal(seen.LastChangedAt()) {
		t.Errorf("stored record %+v", r)
	}
}
