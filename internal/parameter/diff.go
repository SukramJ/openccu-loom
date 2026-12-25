// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package parameter

import (
	"math"

	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// DiffResult summarises the comparison of an optimistic-sent value
// against what the CCU actually reports back.
type DiffResult struct {
	// Match is true when the values agree (typed, modulo float tolerance).
	Match bool
	// Kind is the kind of the compared values when both sides agree on
	// kind; ValueKindNone when the mismatch is one of kind.
	Kind hmtypes.ValueKind
	// RelDiff is the relative numeric difference for float kinds.
	// Zero for non-numeric kinds or when values match exactly.
	RelDiff float64
}

// FloatTolerance is the epsilon [Diff] applies to float values: two floats
// agree when |sent-got| / max(1, |sent|, |got|) <= FloatTolerance. It is the
// bound on what a round trip through a CCU transport can change, not a
// tuning knob:
//
//   - rfd's XML-RPC and the Tcl RPC extension print a double with exactly
//     six decimals. In the XML-RPC library that is the default format
//     (../OpenCCU-Base/src/libXmlRpc/src/XmlRpcValue.cpp:94), used by its XML
//     and its text writer (:629-641, :697-703); it can be replaced
//     (XmlRpcValue.h:156), but nothing under src/ does so. The Tcl extension
//     has the same format fixed (../OpenCCU-Base/src/tclrpc/tclrpc.cpp:215).
//     Absolute step 1e-6, rounding error at most 5e-7.
//   - BIN-RPC carries a binary exponent and a mantissa truncated to 30 bits
//     (XmlRpcValue.cpp:663-676). The mantissa is normalised into [0.5,1), so
//     the error is bounded by 2^-29 ≈ 1.9e-9 relative — a constant relative
//     step, not a growing one.
//   - The HmIP server's XML-RPC is taken not to round at all. That is
//     unverified: no capture of a double with more than six decimals is
//     recorded here.
//
// The max(1, ...) denominator is why one epsilon covers all three: for
// |v| <= 1 it degrades to an absolute 1e-6, which covers the six decimals'
// 5e-7; for |v| > 1 it stays relative, and their relative error only shrinks
// as |v| grows. The bounds are pinned by TestW2ParFloatToleranceCoversTransportQuantisation.
//
// What this constant is NOT: the daemon's optimistic-confirmation test. That
// decision is taken in internal/model/generic (valuesClose), which rounds
// both operands to two decimals before comparing — a much wider band for a
// different question, and it does not consult this constant. [Diff] and
// [FloatTolerance] are a comparison helper offered to callers that want the
// wire-quantisation bound; measured against the tree, no non-test .go file
// references either today, so tuning this value changes no shipped
// behaviour.
const FloatTolerance = 1e-6

// Diff compares sent against got and reports whether they effectively
// agree. For floats it uses [FloatTolerance]; for lists it does an
// element-wise comparison — over [hmtypes.ParamValue.List], which is
// []string, so no float ever reaches that branch.
func Diff(sent, got hmtypes.ParamValue) DiffResult {
	if sent.Kind != got.Kind {
		return DiffResult{Match: false, Kind: hmtypes.ValueKindNone}
	}
	switch sent.Kind {
	case hmtypes.ValueKindNone:
		return DiffResult{Match: true, Kind: hmtypes.ValueKindNone}
	case hmtypes.ValueKindBool:
		return DiffResult{Match: sent.Bool == got.Bool, Kind: hmtypes.ValueKindBool}
	case hmtypes.ValueKindInt:
		return DiffResult{Match: sent.Int == got.Int, Kind: hmtypes.ValueKindInt}
	case hmtypes.ValueKindFloat:
		return diffFloat(sent.Float, got.Float)
	case hmtypes.ValueKindString:
		return DiffResult{Match: sent.String == got.String, Kind: hmtypes.ValueKindString}
	case hmtypes.ValueKindList:
		if len(sent.List) != len(got.List) {
			return DiffResult{Match: false, Kind: hmtypes.ValueKindList}
		}
		for i := range sent.List {
			if sent.List[i] != got.List[i] {
				return DiffResult{Match: false, Kind: hmtypes.ValueKindList}
			}
		}
		return DiffResult{Match: true, Kind: hmtypes.ValueKindList}
	}
	return DiffResult{Match: false}
}

func diffFloat(sent, got float64) DiffResult {
	if sent == got {
		return DiffResult{Match: true, Kind: hmtypes.ValueKindFloat}
	}
	denom := math.Max(1, math.Max(math.Abs(sent), math.Abs(got)))
	rel := math.Abs(sent-got) / denom
	return DiffResult{
		Match:   rel <= FloatTolerance,
		Kind:    hmtypes.ValueKindFloat,
		RelDiff: rel,
	}
}
