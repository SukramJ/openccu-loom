// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"testing"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestReliabilityPolicy_OverridesOnlyWhatTheOperatorSet pins the
// translation of the reliability config section: a positive value replaces
// the default, a zero keeps it, and the inter-command delay paces the
// write class only.
func TestReliabilityPolicy_OverridesOnlyWhatTheOperatorSet(t *testing.T) {
	t.Parallel()

	def := rpcrel.DefaultPolicy()
	if got := reliabilityPolicy(config.ReliabilityConfig{}); got.Retry.Initial != def.Retry.Initial ||
		got.Throttle.Write.InterCommandDelay != def.Throttle.Write.InterCommandDelay {
		t.Errorf("zero config changed the defaults: initial %v, delay %v",
			got.Retry.Initial, got.Throttle.Write.InterCommandDelay)
	}
	got := reliabilityPolicy(config.ReliabilityConfig{
		CommandRetryInitialDelay:         3 * time.Second,
		CommandThrottleInterCommandDelay: 250 * time.Millisecond,
	})
	if got.Retry.Initial != 3*time.Second {
		t.Errorf("Retry.Initial = %v, want 3s", got.Retry.Initial)
	}
	if got.Throttle.Write.InterCommandDelay != 250*time.Millisecond {
		t.Errorf("write InterCommandDelay = %v, want 250ms", got.Throttle.Write.InterCommandDelay)
	}
	if got.Throttle.Read.InterCommandDelay != 0 || got.Throttle.Control.InterCommandDelay != 0 {
		t.Errorf("inter-command delay leaked into read (%v) or control (%v)",
			got.Throttle.Read.InterCommandDelay, got.Throttle.Control.InterCommandDelay)
	}
	if got.Throttle.Write.MaxQueueDepth != def.Throttle.Write.MaxQueueDepth {
		t.Errorf("write queue depth %d, want the default %d", got.Throttle.Write.MaxQueueDepth, def.Throttle.Write.MaxQueueDepth)
	}
}
