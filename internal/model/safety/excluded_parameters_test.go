// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package safety

import (
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// exclusionReason is why a parameter sits in [excludedParameters].
// The first two follow OPERATIONS in the parameter's paramset description.
type exclusionReason string

const (
	// exclusionWritten: write-only by its OPERATIONS —
	// the alarm engine or an operator writes it, so reading it back as a
	// cause feeds the domain's own output into its input.
	exclusionWritten exclusionReason = "written"
	// exclusionReported: read+event, with no write bit —
	// device-reported feedback about an actuator's own state, which is not
	// evidence of a sensed condition.
	exclusionReported exclusionReason = "reported"
	// exclusionInert: not a parameter identifier on any CCU surface,
	// so the key can never match a lookup.
	exclusionInert exclusionReason = "inert"
)

// exclusionReasons is the reason recorded for every entry in
// [excludedParameters], transcribed from the CCU's parameter registration
// (see the comments on the map itself for the per-entry citation).
var exclusionReasons = map[hmenum.Parameter]exclusionReason{
	hmenum.ParameterAcousticAlarmActive:    exclusionReported,
	"OPTICAL_ALARM_ACTIVE":                 exclusionReported,
	"EMERGENCY_OPERATION":                  exclusionReported,
	hmenum.ParameterAcousticAlarmSelection: exclusionWritten,
	"OPTICAL_ALARM_SELECTION":              exclusionWritten,
	hmenum.ParameterSmokeDetectorCommand:   exclusionWritten,
	"INTRUSION_ALARM":                      exclusionInert,
}

// TestEveryExcludedParameterDeclaresItsReason pins that each exclusion
// carries a reason, and that the reason set stays the one the CCU's own
// registration distinguishes.
//
// The list's rationale is the admission test a future reader applies to a new
// entry, so it is the load-bearing part of a hand-maintained list. It used to
// read "every entry is a parameter the alarm engine or an operator *writes*",
// which is false for three of the seven — ACOUSTIC_ALARM_ACTIVE,
// OPTICAL_ALARM_ACTIVE and EMERGENCY_OPERATION are registered read+event with
// no write bit — and for a fourth, INTRUSION_ALARM, which is a value label
// rather than a parameter id. An entry admitted under that false test would
// exclude a genuine sensor reading from ever raising an alarm.
func TestEveryExcludedParameterDeclaresItsReason(t *testing.T) {
	for p := range excludedParameters {
		reason, ok := exclusionReasons[p]
		if !ok {
			t.Errorf("excludedParameters has %q with no recorded reason — an exclusion is admitted "+
				"either because the CCU registers the parameter write-only (written), because it is "+
				"device-reported feedback (reported), or because no such parameter id exists (inert). "+
				"Record which, with the registration it was read from.", p)
			continue
		}
		switch reason {
		case exclusionWritten, exclusionReported, exclusionInert:
		default:
			t.Errorf("%q: unknown exclusion reason %q", p, reason)
		}
	}
	for p := range exclusionReasons {
		if _, ok := excludedParameters[p]; !ok {
			t.Errorf("%q has a recorded exclusion reason but is no longer excluded", p)
		}
	}
}

// TestExcludedParametersAreNeverClassified pins the effect the list is
// there for: no excluded parameter yields a classification, whatever table
// would otherwise match.
func TestExcludedParametersAreNeverClassified(t *testing.T) {
	for p := range excludedParameters {
		for _, channelType := range []string{"", "ALARM_SWITCH_VIRTUAL_RECEIVER", "SMOKE_DETECTOR"} {
			if _, ok := Classify("", channelType, p); ok {
				t.Errorf("Classify(%q, %q) returned a classification — the parameter is excluded", channelType, p)
			}
		}
	}
}

// TestExcludedParametersAreBeltAndBraces pins the claim the map's
// comment makes about its own reach: no excluded parameter is in either
// classification table, so removing the exclusions would change no output
// today. When this fails, one exclusion has become load-bearing — that is a
// legitimate change, but the comment stops being true and has to say so.
func TestExcludedParametersAreBeltAndBraces(t *testing.T) {
	for p := range excludedParameters {
		if _, ok := byParameter[p]; ok {
			t.Errorf("%q is both excluded and in byParameter — the exclusion is now load-bearing", p)
		}
		for key := range byChannelAndParameter {
			if key.parameter == p {
				t.Errorf("%q is both excluded and in byChannelAndParameter[%q] — "+
					"the exclusion is now load-bearing", p, key.channelType)
			}
		}
	}
}
