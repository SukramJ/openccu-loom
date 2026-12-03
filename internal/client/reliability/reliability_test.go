// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package reliability

import (
	"testing"
	"testing/synctest"
	"time"
)

// --- Circuit breaker ---

// --- Retrier ---

// --- Throttle ---

// --- Coalescer ---

// --- PingPong ---

func TestPingPongMatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPingPongTracker(PingPongConfig{})
		tr.RecordPing("a")
		matched, _ := tr.RecordPong("a")
		if !matched {
			t.Fatal("matching pong should succeed")
		}
		if tr.PendingCount() != 0 {
			t.Fatal("pending should be empty")
		}
	})
}

func TestPingPongUnmatchedPong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPingPongTracker(PingPongConfig{})
		if matched, _ := tr.RecordPong("orphan"); matched {
			t.Fatal("should report no match")
		}
		if tr.UnknownCount() != 1 {
			t.Fatal("orphan should be in unknown table")
		}
	})
}

func TestPingPongSweepExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPingPongTracker(PingPongConfig{
			PendingTTL: 100 * time.Millisecond,
			UnknownTTL: 100 * time.Millisecond,
		})
		tr.RecordPing("a")
		tr.RecordPong("orphan")
		synctest.Sleep(200 * time.Millisecond)
		out := tr.Sweep()
		if len(out) != 2 {
			t.Fatalf("sweep returned %d", len(out))
		}
	})
}

func TestPingPongRTTComputed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPingPongTracker(PingPongConfig{})
		tr.RecordPing("a")
		synctest.Sleep(123 * time.Millisecond)
		matched, rtt := tr.RecordPong("a")
		if !matched {
			t.Fatal("matched expected")
		}
		if rtt != 123*time.Millisecond {
			t.Fatalf("rtt=%v want 123ms", rtt)
		}
	})
}

func TestPingPongStatsSeverity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPingPongTracker(PingPongConfig{
			PendingTTL:        time.Hour, // disable expiry
			UnknownTTL:        time.Hour,
			MismatchThreshold: 2,
		})
		if got := tr.Stats().Severity; got != "ok" {
			t.Fatalf("empty severity=%q want ok", got)
		}
		// Exactly at the threshold is not over it: the severity boundary is
		// the same strict one every emit decision uses.
		tr.RecordPing("a")
		tr.RecordPing("b")
		if got := tr.Stats().Severity; got != "ok" {
			t.Fatalf("pending=2 (== threshold) severity=%q want ok", got)
		}
		// Three unmatched PINGs → pending=3, unknown=0 → degraded.
		tr.RecordPing("c")
		if got := tr.Stats().Severity; got != "degraded" {
			t.Fatalf("pending=3 severity=%q want degraded", got)
		}
		// Three orphan PONGs → unknown=3 → both tables over → critical.
		tr.RecordPong("orphan1")
		tr.RecordPong("orphan2")
		tr.RecordPong("orphan3")
		if got := tr.Stats().Severity; got != "critical" {
			t.Fatalf("both severity=%q want critical", got)
		}
	})
}

func TestPingPongJournalRingBuffer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPingPongTracker(PingPongConfig{
			JournalSize: 3,
		})
		tr.RecordPing("a")
		tr.RecordPing("b")
		tr.RecordPing("c")
		tr.RecordPing("d") // overruns the ring → "a" sent entry drops out
		j := tr.Journal()
		if len(j) != 3 {
			t.Fatalf("len=%d want 3", len(j))
		}
		wantIDs := []string{"b", "c", "d"}
		for i, e := range j {
			if e.ID != wantIDs[i] || e.Kind != JournalEventSent {
				t.Fatalf("entry[%d]=%+v want id=%q sent", i, e, wantIDs[i])
			}
		}
	})
}

func TestPingPongStatsCounters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPingPongTracker(PingPongConfig{})
		tr.RecordPing("a")
		tr.RecordPing("b")
		tr.RecordPong("a")     // matched
		tr.RecordPong("ghost") // unknown
		s := tr.Stats()
		if s.TotalSent != 2 || s.TotalReceived != 2 || s.MatchedTotal != 1 || s.Pending != 1 || s.Unknown != 1 {
			t.Fatalf("stats=%+v", s)
		}
	})
}

// --- Stats.SuccessRate ---

func TestStats_SuccessRate_ZeroTotal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Stats{TotalSent: 0, MatchedTotal: 0}
		if got := s.SuccessRate(); got != 0 {
			t.Errorf("SuccessRate with TotalSent=0: got %f, want 0", got)
		}
	})
}

func TestStats_SuccessRate_NonZero(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Stats{TotalSent: 4, MatchedTotal: 3}
		got := s.SuccessRate()
		want := 0.75
		if got != want {
			t.Errorf("SuccessRate: got %f, want %f", got, want)
		}
	})
}

func TestStats_SuccessRate_AllMatched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Stats{TotalSent: 10, MatchedTotal: 10}
		got := s.SuccessRate()
		if got != 1.0 {
			t.Errorf("SuccessRate(all matched): got %f, want 1.0", got)
		}
	})
}
