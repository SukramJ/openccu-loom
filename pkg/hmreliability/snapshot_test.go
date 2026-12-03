// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package hmreliability

import (
	"testing"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"
)

// TestRecordedReliabilityDefaults pins every public default to a hard
// expected value. This is the drift-detector test from audit O10/R12:
// When an advances and a default genuinely changes
// update both the constant and this snapshot in the same commit and
// reference the upstream change in the commit message.
//
// The test fails fast and verbosely so reviewers see *which* knob
// moved without diffing the whole defaults file.
func TestRecordedReliabilityDefaults(t *testing.T) {
	type want struct {
		name string
		got  any
		want any
	}
	cases := []want{
		// circuit
		{"CircuitFailureThreshold", CircuitFailureThreshold, 5},
		{"CircuitResetTimeout", CircuitResetTimeout, 30 * time.Second},
		{"CircuitHalfOpenSuccess", CircuitHalfOpenSuccess, 2},
		// retry
		{"RetryInitialBackoff", RetryInitialBackoff, 2 * time.Second},
		{"RetryMaxBackoff", RetryMaxBackoff, 30 * time.Second},
		{"RetryDutyCycleDelay", RetryDutyCycleDelay, 40 * time.Second},
		{"RetryTransmissionPendingDelay", RetryTransmissionPendingDelay, 5 * time.Second},
		{"RetryRecoveryWait", RetryRecoveryWait, 120 * time.Second},
		// throttle
		{"ThrottleInterCommandDelay", ThrottleInterCommandDelay, 0 * time.Millisecond},
		{"ThrottleBurstThreshold", ThrottleBurstThreshold, 5},
		{"ThrottleBurstWindow", ThrottleBurstWindow, 500 * time.Millisecond},
		{"ThrottleMaxQueueDepthFactor", ThrottleMaxQueueDepthFactor, 4},
		// ping/pong
		{"PingPongTTL", PingPongTTL, 300 * time.Second},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("hmreliability.%s drifted: got %v, want %v — update the reference pin and notes/parity/by_design.md if intentional",
				c.name, c.got, c.want)
		}
	}
}

// TestReliabilityDefaultsAreTheStackInForce pins every default this package
// documents to the value the southbound call path actually runs with:
// go-hmrpc's [rpcrel.DefaultPolicy], which every interface's reliability
// stack starts from. A constant here that the stack does not use would
// document a value nothing enforces.
//
// The burst constants are absent on purpose: the burst guard is off in the
// policy in force, and the constants describe the reference pacing only.
// PingPongTTL belongs to the daemon's own ping/pong tracker.
func TestReliabilityDefaultsAreTheStackInForce(t *testing.T) {
	t.Parallel()
	p := rpcrel.DefaultPolicy()
	cases := []struct {
		name      string
		here, got any
	}{
		{"CircuitFailureThreshold", CircuitFailureThreshold, p.Breaker.FailureThreshold},
		{"CircuitResetTimeout", CircuitResetTimeout, p.Breaker.OpenTimeout},
		{"CircuitHalfOpenSuccess", CircuitHalfOpenSuccess, p.Breaker.SuccessesToClose},
		{"RetryInitialBackoff", RetryInitialBackoff, p.Retry.Initial},
		{"RetryMaxBackoff", RetryMaxBackoff, p.Retry.Max},
		{"RetryJitterFraction", RetryJitterFraction, p.Retry.Jitter},
		{"RetryDutyCycleDelay", RetryDutyCycleDelay, p.Retry.DutyCycleDelay},
		{"RetryTransmissionPendingDelay", RetryTransmissionPendingDelay, p.Retry.TransmissionPendingDelay},
		{"RetryRecoveryWait", RetryRecoveryWait, p.Retry.RecoveryWait},
		{"ThrottleInterCommandDelay", ThrottleInterCommandDelay, p.Throttle.Write.InterCommandDelay},
		{"ThrottleMaxQueueDepthFactor", ThrottleMaxQueueDepthFactor, rpcrel.DefaultQueueDepthFactor},
	}
	for _, c := range cases {
		if c.here != c.got {
			t.Errorf("hmreliability.%s = %v, but the reliability stack in force runs with %v", c.name, c.here, c.got)
		}
	}
	for name, tc := range map[string]rpcrel.ThrottleConfig{
		"read": p.Throttle.Read, "write": p.Throttle.Write, "control": p.Throttle.Control,
	} {
		if tc.MaxQueueDepth != tc.MaxInFlight*ThrottleMaxQueueDepthFactor {
			t.Errorf("%s throttle queue depth %d is not %d× its in-flight capacity %d",
				name, tc.MaxQueueDepth, ThrottleMaxQueueDepthFactor, tc.MaxInFlight)
		}
		if tc.BurstThreshold != 0 || tc.BurstWindow != 0 {
			t.Errorf("%s throttle has the burst guard on (%d per %v); the constants here document it as off",
				name, tc.BurstThreshold, tc.BurstWindow)
		}
	}
}
