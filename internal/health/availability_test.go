// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package health_test

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/health"
)

// TestIsAvailable covers the four required verdicts.
func TestIsAvailable(t *testing.T) {
	t.Run("empty tracker returns false", func(t *testing.T) {
		tr := health.NewTracker()
		if tr.IsAvailable() {
			t.Error("empty tracker: IsAvailable() = true, want false")
		}
	})

	t.Run("two healthy components returns true", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		tr.Record("b", health.Sample{Healthy: true})
		if !tr.IsAvailable() {
			t.Errorf("two healthy: IsAvailable() = false, want true (Overall=%s)", tr.Overall())
		}
	})

	t.Run("one degraded component returns false", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		tr.Record("b", health.Sample{Healthy: true})
		// One failure after healthy → DEGRADED.
		tr.Record("b", health.Sample{Healthy: false})
		if tr.IsAvailable() {
			t.Errorf("degraded component: IsAvailable() = true, want false (Overall=%s)", tr.Overall())
		}
	})

	t.Run("one unhealthy component returns false", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		tr.Record("b", health.Sample{Healthy: true})
		// Two consecutive failures → UNHEALTHY.
		tr.Record("b", health.Sample{Healthy: false})
		tr.Record("b", health.Sample{Healthy: false})
		if tr.IsAvailable() {
			t.Errorf("unhealthy component: IsAvailable() = true, want false (Overall=%s)", tr.Overall())
		}
	})
}

// TestIsDegraded covers the four required verdicts.
func TestIsDegraded(t *testing.T) {
	t.Run("empty tracker returns false", func(t *testing.T) {
		tr := health.NewTracker()
		if tr.IsDegraded() {
			t.Error("empty tracker: IsDegraded() = true, want false")
		}
	})

	t.Run("all healthy returns false", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		if tr.IsDegraded() {
			t.Errorf("healthy tracker: IsDegraded() = true, want false (Overall=%s)", tr.Overall())
		}
	})

	t.Run("one degraded component returns true", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		tr.Record("a", health.Sample{Healthy: false})
		if !tr.IsDegraded() {
			t.Errorf("degraded component: IsDegraded() = false, want true (Overall=%s)", tr.Overall())
		}
	})

	t.Run("unhealthy component returns false (unhealthy takes precedence)", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		// Two failures → UNHEALTHY, not DEGRADED.
		tr.Record("a", health.Sample{Healthy: false})
		tr.Record("a", health.Sample{Healthy: false})
		if tr.IsDegraded() {
			t.Errorf("unhealthy component: IsDegraded() = true, want false (Overall=%s)", tr.Overall())
		}
	})
}

// TestIsFailed covers the three required verdicts.
func TestIsFailed(t *testing.T) {
	t.Run("empty tracker returns false", func(t *testing.T) {
		tr := health.NewTracker()
		if tr.IsFailed() {
			t.Error("empty tracker: IsFailed() = true, want false")
		}
	})

	t.Run("one unhealthy component returns true", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		tr.Record("a", health.Sample{Healthy: false})
		tr.Record("a", health.Sample{Healthy: false})
		if !tr.IsFailed() {
			t.Errorf("unhealthy component: IsFailed() = false, want true (Overall=%s)", tr.Overall())
		}
	})

	t.Run("only degraded returns false", func(t *testing.T) {
		tr := health.NewTracker()
		tr.Record("a", health.Sample{Healthy: true})
		tr.Record("a", health.Sample{Healthy: false})
		if tr.IsFailed() {
			t.Errorf("degraded component: IsFailed() = true, want false (Overall=%s)", tr.Overall())
		}
	})
}

// TestDefaultHistorySize asserts the constant is 200.
func TestDefaultHistorySize(t *testing.T) {
	const want = 200
	if health.DefaultHistorySize != want {
		t.Errorf("DefaultHistorySize = %d, want %d", health.DefaultHistorySize, want)
	}
}
