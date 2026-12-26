// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package diagnosis turns what the daemon observes about a central's
// reachability into diagnoses: conditions keyed (central, kind, scope)
// with one primary code from the shared diagnosis catalogue
// (ADR 0098). The daemon's observations are mapped onto the normalised
// signal record the upstream data module defines, so the shared fixtures
// there test this classifier and every other producer's alike; every text a user reads
// comes from the catalogue, never from this package.
package diagnosis

import (
	"errors"
	"fmt"
)

// KindCCUReachability is the first diagnosis kind: whether a central can
// be reached and can reach the daemon back.
const KindCCUReachability = "ccu-reachability"

// FailureReason is the signal record's classification of the last failed
// call. Its values are the record's own vocabulary (the data
// module's openccu_data/data/schemas/diagnosis_fixture.schema.json, signal
// record v1), mapped from
// the daemon's error taxonomy in [failureReasonOf].
type FailureReason string

// FailureReason values of signal record v1.
const (
	FailureNone           FailureReason = "none"
	FailureAuth           FailureReason = "auth"
	FailureTimeout        FailureReason = "timeout"
	FailureNetwork        FailureReason = "network"
	FailureCircuitBreaker FailureReason = "circuit_breaker"
	FailureInternal       FailureReason = "internal"
	FailureExhausted      FailureReason = "exhausted"
	FailureUnknown        FailureReason = "unknown"
)

// ReGaMarker is the outcome of the boot-marker probe.
type ReGaMarker string

// ReGaMarker values of signal record v1.
const (
	MarkerServing     ReGaMarker = "serving"
	MarkerNotServing  ReGaMarker = "not_serving"
	MarkerNoAnswer    ReGaMarker = "no_answer"
	MarkerUnsupported ReGaMarker = "unsupported"
)

// InitOutcome is the outcome of the callback registration.
type InitOutcome string

// InitOutcome values of signal record v1.
const (
	InitAccepted       InitOutcome = "accepted"
	InitRefused        InitOutcome = "refused"
	InitNoCallbackHost InitOutcome = "no_callback_host"
)

// StopReason says why a connection was stopped on purpose.
type StopReason string

// StopReason values of signal record v1.
const (
	StopOperator       StopReason = "operator"
	StopCentralRemoved StopReason = "central_removed"
)

// CCUError is the last error(code, message) callback of the CCU.
type CCUError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Signals is signal record v1 of kind ccu-reachability for one interface
// of one central. A nil pointer is the record's null.
type Signals struct {
	FailureReason  FailureReason `json:"failure_reason"`
	ReGaMarker     *ReGaMarker   `json:"rega_marker"`
	Init           *InitOutcome  `json:"init"`
	PongMissed     int           `json:"pong_missed"`
	ListenerBound  bool          `json:"listener_bound"`
	AdvertisedHost *string       `json:"advertised_host"`
	CCUError       *CCUError     `json:"ccu_error"`
	Stop           *StopReason   `json:"stop"`
	// RetryExhaustedMethod is the method of the newest call on the
	// interface that failed on its last allowed retry attempt; nil when
	// there was none or a call of that method has succeeded since.
	RetryExhaustedMethod *string `json:"retry_exhausted_method"`
	// CallbackRefused is the record's refusal of the central's CCU host by
	// the allowed callback sources. The daemon never fills it: its
	// allow-list is the resolved CCU hosts themselves
	// (cmd/openccu-loom/daemon_helpers.go, callbackAllowlist.resolve), so a
	// peer it refuses is never the CCU host of the same resolution. The
	// refused peers are reported as evidence instead (probe
	// callback-source-allowed). The field is kept so the shared fixtures
	// decode and the rule is tested like every other.
	CallbackRefused *CallbackRefused `json:"callback_refused"`
	// PongUnaskedNotOwed counts the PONGs that carried the interface's own
	// id while no keep-alive ping of it was owed, since the interface last
	// registered.
	PongUnaskedNotOwed int `json:"pong_unasked_not_owed"`
}

// CallbackRefused is the record's callback_refused object.
type CallbackRefused struct {
	// Listener is the listener of the latest refusal: `xmlrpc` or `binrpc`.
	Listener string `json:"listener"`
	// Count is the number of refusals in the capture window.
	Count int `json:"count"`
}

// sharedRegistrationThreshold is the number of unasked own-id PONGs that
// raises callback-shared-registration. The catalogue entry's signal fixes
// it at two: one alone is a PONG of an earlier run's ping still queued at
// the interface process.
const sharedRegistrationThreshold = 2

// validate rejects a value outside the record's vocabulary, so a fixture
// carrying a value this classifier does not know fails loudly instead of
// being classified as if it were absent.
func (s *Signals) validate() error {
	switch s.FailureReason {
	case FailureNone, FailureAuth, FailureTimeout, FailureNetwork, FailureCircuitBreaker,
		FailureInternal, FailureExhausted, FailureUnknown:
	default:
		return fmt.Errorf("failure_reason %q", s.FailureReason)
	}
	if m := s.ReGaMarker; m != nil {
		switch *m {
		case MarkerServing, MarkerNotServing, MarkerNoAnswer, MarkerUnsupported:
		default:
			return fmt.Errorf("rega_marker %q", *m)
		}
	}
	if i := s.Init; i != nil {
		switch *i {
		case InitAccepted, InitRefused, InitNoCallbackHost:
		default:
			return fmt.Errorf("init %q", *i)
		}
	}
	if s.PongMissed < 0 {
		return fmt.Errorf("pong_missed %d", s.PongMissed)
	}
	if st := s.Stop; st != nil {
		switch *st {
		case StopOperator, StopCentralRemoved:
		default:
			return fmt.Errorf("stop %q", *st)
		}
	}
	if m := s.RetryExhaustedMethod; m != nil && *m == "" {
		return errors.New("retry_exhausted_method is empty")
	}
	if c := s.CallbackRefused; c != nil {
		if c.Listener != "xmlrpc" && c.Listener != "binrpc" {
			return fmt.Errorf("callback_refused.listener %q", c.Listener)
		}
		if c.Count < 1 {
			return fmt.Errorf("callback_refused.count %d", c.Count)
		}
	}
	if s.PongUnaskedNotOwed < 0 {
		return fmt.Errorf("pong_unasked_not_owed %d", s.PongUnaskedNotOwed)
	}
	return nil
}
