// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"testing"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"
)

// TestReliabilityDefaultsInForce pins the reliability defaults every
// interface's call path starts from: go-hmrpc's DefaultPolicy, which the
// south-bound wiring passes on unchanged except for the operator's
// `reliability.*` overrides (ADR 0094). The values and their reasons live
// in go-hmrpc (reliability/policy.go); this snapshot makes a go-hmrpc bump
// that moves one of them fail here, so the change is decided and recorded
// (CHANGELOG, and notes/parity/by_design.md where it diverges from the
// reference) instead of arriving with a dependency update.
//
// The duty-cycle (-8) and transmission-pending (-10) delays are carried-over
// operating values: no readable CCU source states a recovery interval for
// either condition, so changing them needs evidence from a real CCU.
func TestReliabilityDefaultsInForce(t *testing.T) {
	t.Parallel()
	p := rpcrel.DefaultPolicy()
	cases := []struct {
		name      string
		got, want any
	}{
		{"Breaker.FailureThreshold", p.Breaker.FailureThreshold, 5},
		{"Breaker.OpenTimeout", p.Breaker.OpenTimeout, 30 * time.Second},
		{"Breaker.SuccessesToClose", p.Breaker.SuccessesToClose, 2},
		{"Retry.Initial", p.Retry.Initial, 2 * time.Second},
		{"Retry.Max", p.Retry.Max, 30 * time.Second},
		{"Retry.Jitter", p.Retry.Jitter, 0.2},
		{"Retry.DutyCycleDelay", p.Retry.DutyCycleDelay, 40 * time.Second},
		{"Retry.TransmissionPendingDelay", p.Retry.TransmissionPendingDelay, 5 * time.Second},
		{"Retry.RecoveryWait", p.Retry.RecoveryWait, 120 * time.Second},
		{"Throttle.Write.InterCommandDelay", p.Throttle.Write.InterCommandDelay, time.Duration(0)},
		{"Coalesce", p.Coalesce, true},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("go-hmrpc DefaultPolicy %s = %v, want %v — a dependency bump moved a reliability default; "+
				"decide it, record it in CHANGELOG.md, then update this snapshot", c.name, c.got, c.want)
		}
	}
	for name, tc := range map[string]rpcrel.ThrottleConfig{
		"read": p.Throttle.Read, "write": p.Throttle.Write, "control": p.Throttle.Control,
	} {
		if tc.MaxQueueDepth != tc.MaxInFlight*4 {
			t.Errorf("%s throttle queue depth %d is not 4× its in-flight capacity %d",
				name, tc.MaxQueueDepth, tc.MaxInFlight)
		}
		// Pacing radio traffic changes RF transmit behaviour and needs
		// measuring against a real CCU before it is switched on.
		if tc.BurstThreshold != 0 || tc.BurstWindow != 0 {
			t.Errorf("%s throttle has the burst guard on (%d per %v)", name, tc.BurstThreshold, tc.BurstWindow)
		}
	}
}
