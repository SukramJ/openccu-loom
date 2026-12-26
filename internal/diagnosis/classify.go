// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

// Catalogue codes of kind ccu-reachability this classifier emits.
const (
	CodeCancelled                  = "cancelled"
	CodeCallbackPortUnavailable    = "callback-port-unavailable"
	CodeCCUBooting                 = "ccu-booting"
	CodeCallbackHostUndetermined   = "callback-host-undetermined"
	CodeCCUAuthRefused             = "ccu-auth-refused"
	CodeCCUNotAnswering            = "ccu-not-answering"
	CodeCCUUnreachable             = "ccu-unreachable"
	CodeRecoveryExhausted          = "recovery-exhausted"
	CodeCircuitOpen                = "circuit-open"
	CodeCCUInternalError           = "ccu-internal-error"
	CodeInternal                   = "internal"
	CodeCCUReportedError           = "ccu-reported-error"
	CodeCallbackUnreachableFromCCU = "callback-unreachable-from-ccu"
	CodeCallRetryExhausted         = "call-retry-exhausted"
	CodeCallbackSourceRefused      = "callback-source-refused"
	CodeCallbackSharedRegistration = "callback-shared-registration"
)

// precedence is the order in which Classify tests the signals; the first
// rule that holds names the code. The shared fixtures vary one signal at a
// time, so they do not fix an order between two failing signals: this one
// is the classifier's own, and the reasons are these.
//
//   - A deliberate stop explains everything after it.
//   - An unbound listener and a CCU still booting are root causes the
//     failures that follow merely report: a call fails because the CCU
//     boots, not the other way round.
//   - No callback host means the registration never had an address to
//     announce; the call errors after it are its consequence.
//   - The failure reason names what the last call ran into; among the
//     reasons a credential refusal is the most specific, and a timeout is
//     told apart from a network failure by the mapping already.
//   - A call that exhausted its retries is a call failure the connection
//     did not see; every failure reason above explains it, so it ranks
//     below them.
//   - A refused CCU host explains the overdue PONGs that follow it, so it
//     ranks above them; it is evidence from a connection whose calls
//     still succeed, so below every call failure.
//   - A CCU error callback and overdue PONGs are evidence from a
//     connection whose calls still succeed, so they rank below every call
//     failure.
//   - A second client under the same id explains missing callbacks less
//     directly than any of the above, so it ranks last.
var precedence = []string{
	CodeCancelled,
	CodeCallbackPortUnavailable,
	CodeCCUBooting,
	CodeCallbackHostUndetermined,
	CodeCCUAuthRefused,
	CodeCCUNotAnswering,
	CodeCCUUnreachable,
	CodeRecoveryExhausted,
	CodeCircuitOpen,
	CodeCCUInternalError,
	CodeInternal,
	CodeCallRetryExhausted,
	CodeCallbackSourceRefused,
	CodeCCUReportedError,
	CodeCallbackUnreachableFromCCU,
	CodeCallbackSharedRegistration,
}

// rank is a code's position in [precedence]; lower wins. It decides
// between interfaces whose codes share one central-wide key.
func rank(code string) int {
	for i, c := range precedence {
		if c == code {
			return i
		}
	}
	return len(precedence)
}

// Classify derives the code of one signal record, or "" when the record
// raises no diagnosis. Rules are tested in [precedence] order.
func Classify(s Signals) string {
	for _, code := range precedence {
		if holds(code, &s) {
			return code
		}
	}
	return ""
}

// holds reports whether the rule for code holds on s.
func holds(code string, s *Signals) bool {
	switch code {
	case CodeCancelled:
		return s.Stop != nil
	case CodeCallbackPortUnavailable:
		return !s.ListenerBound
	case CodeCCUBooting:
		return s.ReGaMarker != nil && *s.ReGaMarker == MarkerNotServing
	case CodeCallbackHostUndetermined:
		return s.Init != nil && *s.Init == InitNoCallbackHost
	case CodeCCUAuthRefused:
		return s.FailureReason == FailureAuth
	case CodeCCUNotAnswering:
		return s.FailureReason == FailureTimeout
	case CodeCCUUnreachable:
		return s.FailureReason == FailureNetwork
	case CodeRecoveryExhausted:
		return s.FailureReason == FailureExhausted
	case CodeCircuitOpen:
		return s.FailureReason == FailureCircuitBreaker
	case CodeCCUInternalError:
		return s.FailureReason == FailureInternal
	case CodeInternal:
		return s.FailureReason == FailureUnknown
	case CodeCallRetryExhausted:
		return s.RetryExhaustedMethod != nil
	case CodeCCUReportedError:
		return s.CCUError != nil
	case CodeCallbackUnreachableFromCCU:
		return s.Init != nil && *s.Init == InitAccepted && s.PongMissed > 0
	case CodeCallbackSourceRefused:
		return s.CallbackRefused != nil
	case CodeCallbackSharedRegistration:
		return s.PongUnaskedNotOwed >= sharedRegistrationThreshold
	default:
		return false
	}
}
