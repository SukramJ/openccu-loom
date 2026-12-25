// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package health

import (
	"testing"
	"testing/synctest"
	"time"
)

// ── History ring ─────────────────────────────────────────────────────────────

func TestRecordAppendsToHistory(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker()

		tr.Record("c", Sample{Healthy: true, Timestamp: t0.Add(0)})
		tr.Record("c", Sample{Healthy: false, Timestamp: t0.Add(10 * time.Second)})
		tr.Record("c", Sample{Healthy: true, Timestamp: t0.Add(20 * time.Second)})

		hist := tr.History("c", 0)
		if len(hist) != 3 {
			t.Fatalf("len=%d want 3", len(hist))
		}
		// oldest first
		if !hist[0].Timestamp.Equal(t0) {
			t.Errorf("hist[0].Timestamp=%v want %v", hist[0].Timestamp, t0)
		}
		if !hist[2].Timestamp.Equal(t0.Add(20 * time.Second)) {
			t.Errorf("hist[2].Timestamp=%v want %v", hist[2].Timestamp, t0.Add(20*time.Second))
		}
	})
}

func TestHistoryRingEvictsOldest(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker(WithHistorySize(2))

		for i := range 5 {
			tr.Record("c", Sample{Healthy: true, Timestamp: t0.Add(time.Duration(i) * time.Second)})
		}

		hist := tr.History("c", 0)
		if len(hist) != 2 {
			t.Fatalf("len=%d want 2 (ring capped at 2)", len(hist))
		}
		// the two newest entries must survive
		want3 := t0.Add(3 * time.Second)
		want4 := t0.Add(4 * time.Second)
		if !hist[0].Timestamp.Equal(want3) || !hist[1].Timestamp.Equal(want4) {
			t.Errorf("hist timestamps = [%v, %v], want [%v, %v]",
				hist[0].Timestamp, hist[1].Timestamp, want3, want4)
		}
	})
}

func TestHistoryLimitClamps(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker()

		for i := range 5 {
			tr.Record("c", Sample{Healthy: true, Timestamp: t0.Add(time.Duration(i) * time.Second)})
		}

		hist := tr.History("c", 2)
		if len(hist) != 2 {
			t.Fatalf("len=%d want 2", len(hist))
		}
		// limit=2 returns the most recent 2, oldest-first within those
		want3 := t0.Add(3 * time.Second)
		want4 := t0.Add(4 * time.Second)
		if !hist[0].Timestamp.Equal(want3) || !hist[1].Timestamp.Equal(want4) {
			t.Errorf("hist timestamps = [%v, %v], want [%v, %v]",
				hist[0].Timestamp, hist[1].Timestamp, want3, want4)
		}
	})
}

func TestHistoryUnknownComponentReturnsNil(t *testing.T) {
	t.Parallel()
	tr := NewTracker()
	if got := tr.History("no-such-component", 0); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

// ── Stale decay ───────────────────────────────────────────────────────────────

func TestStaleSampleDecaysToUnknown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker(WithStaleAfter(time.Minute))

		tr.Record("c", Sample{Healthy: true, Timestamp: t0})

		// 30 s after recording: still healthy.
		time.Sleep(30 * time.Second)
		c, ok := tr.Get("c")
		if !ok {
			t.Fatal("component not found")
		}
		if c.Status != StatusHealthy {
			t.Errorf("at +30s status=%s, want healthy", c.Status)
		}

		// 90 s after recording (past the 60 s stale threshold): decays to unknown.
		time.Sleep(60 * time.Second) // total +90s
		c, ok = tr.Get("c")
		if !ok {
			t.Fatal("component not found after advance")
		}
		if c.Status != StatusUnknown {
			t.Errorf("at +90s status=%s, want unknown", c.Status)
		}
		// LastSample must remain unchanged.
		if !c.LastSample.Timestamp.Equal(t0) {
			t.Errorf("LastSample.Timestamp=%v, want %v", c.LastSample.Timestamp, t0)
		}
		if !c.LastSample.Healthy {
			t.Error("LastSample.Healthy modified; want true (original value)")
		}
	})
}

// TestStickySampleNeverDecaysToUnknown pins the boot-only-component case:
// a component recorded exactly once at boot (config secrets resolved,
// the DB config overlay applied, unroutable centrals enumerated) must
// not decay to StatusUnknown just because staleAfter elapsed with no
// second Record call — that component was never going to be
// re-recorded, so decaying it turns a permanently healthy fact into a
// permanently degraded /health after 90 s on every daemon, regardless
// of how healthy the rest of it is.
func TestStickySampleNeverDecaysToUnknown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker(WithStaleAfter(time.Minute))

		tr.Record("c", Sample{Healthy: true, Timestamp: t0, Sticky: true})

		// Advance well past the stale threshold — an ordinary sample would
		// have decayed to unknown by now (see TestStaleSampleDecaysToUnknown).
		time.Sleep(24 * time.Hour)
		c, ok := tr.Get("c")
		if !ok {
			t.Fatal("component not found")
		}
		if c.Status != StatusHealthy {
			t.Errorf("sticky component at +24h status=%s, want healthy (no decay)", c.Status)
		}

		// Overall must reflect the same: a sticky component alone in the
		// tracker must not drag Overall() down to unknown either.
		if got := tr.Overall(); got != StatusHealthy {
			t.Errorf("Overall() at +24h = %s, want healthy", got)
		}
	})
}

func TestStaleZeroDisablesDecay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker(WithStaleAfter(0))

		tr.Record("c", Sample{Healthy: true, Timestamp: t0})

		// Advance a very long time — should not decay.
		time.Sleep(365 * 24 * time.Hour)
		c, ok := tr.Get("c")
		if !ok {
			t.Fatal("component not found")
		}
		if c.Status != StatusHealthy {
			t.Errorf("status=%s, want healthy (decay disabled)", c.Status)
		}
	})
}

func TestOverallReportsUnknownWhenAllStale(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker(WithStaleAfter(time.Minute))

		tr.Record("c", Sample{Healthy: true, Timestamp: t0})

		time.Sleep(2 * time.Minute) // past stale threshold

		if got := tr.Overall(); got != StatusUnknown {
			t.Errorf("Overall=%s, want unknown (all stale)", got)
		}
	})
}

func TestOverallUnhealthyTrumpsStale(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker(WithStaleAfter(time.Minute))

		// Component "stale": recorded once, then goes silent.
		tr.Record("stale", Sample{Healthy: true, Timestamp: t0})

		// Component "bad": freshly unhealthy (two failures to reach UNHEALTHY).
		fresh := t0.Add(2 * time.Minute)
		tr.Record("bad", Sample{Healthy: true, Timestamp: fresh})
		tr.Record("bad", Sample{Healthy: false, Timestamp: fresh.Add(time.Second)})
		tr.Record("bad", Sample{Healthy: false, Timestamp: fresh.Add(2 * time.Second)})

		// Advance past stale threshold so "stale" is now Unknown.
		time.Sleep(3 * time.Minute)

		if got := tr.Overall(); got != StatusUnhealthy {
			t.Errorf("Overall=%s, want unhealthy (unhealthy trumps stale unknown)", got)
		}
	})
}

func TestUnhealthyComponentsListReflectsStaleDecay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		tr := NewTracker(WithStaleAfter(time.Minute))

		// Record a component that becomes unhealthy…
		tr.Record("gone", Sample{Healthy: true, Timestamp: t0})
		tr.Record("gone", Sample{Healthy: false, Timestamp: t0.Add(time.Second)})
		tr.Record("gone", Sample{Healthy: false, Timestamp: t0.Add(2 * time.Second)})

		// …and then goes stale (no new samples).
		time.Sleep(2 * time.Minute)

		unhealthy := tr.UnhealthyComponents()
		for _, name := range unhealthy {
			if name == "gone" {
				t.Errorf("stale component %q must not appear in UnhealthyComponents", name)
			}
		}
		degraded := tr.DegradedComponents()
		for _, name := range degraded {
			if name == "gone" {
				t.Errorf("stale component %q must not appear in DegradedComponents", name)
			}
		}
	})
}
