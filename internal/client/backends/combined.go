// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package backends

import (
	"slices"
	"strconv"
	"strings"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Decoding of the combined parameters, whose one wire string carries two
// values:
//
//   - COMBINED_PARAMETER (HmIP): comma-separated KEY=VALUE pairs in
//     percent, e.g. "L=100,L2=50". Keys map to LEVEL / LEVEL_2. A level of
//     101 means "leave as it is" and yields no value.
//   - LEVEL_COMBINED (blinds): a comma-separated hex pair, e.g.
//     "0x64,0x32", in steps of 1/200. Splits into LEVEL + LEVEL_SLATS.
//     A half without the 0x prefix stays the string it was.
//
// A value that does not have this shape yields no result; the caller
// then has nothing to update.

// Combined-parameter shorthand keys + their canonical Parameter names.
//
// The parameter names are taken from [hmenum] rather than written out
// again: the same membership rule is stated on the write path
// (internal/parameter.ConvertableParameters), and two independently typed
// copies of one rule can drift without either side failing to compile.
const (
	parameterCombined      = string(hmenum.ParameterCombinedParameter)
	parameterLevelCombined = string(hmenum.ParameterLevelCombined)

	parameterLevel      = string(hmenum.ParameterLevel)
	parameterLevel2     = string(hmenum.ParameterLevel2)
	parameterLevelSlats = string(hmenum.ParameterLevelSlats)

	combinedShortLevel  = "L"
	combinedShortLevel2 = "L2"

	// combinedLevelIgnore is the level that tells the actuator to keep the
	// position it has. The WebUI offers it as "ignore" next to 0..100 for both
	// levels (../OpenCCU-Base/src/webui/rega/www/pages/msg/
	// setBlindVirtualReceiverCombinedParam.htm:21 and :42).
	combinedLevelIgnore = 101
)

// CombinedParameters is the set of parameters this package decomposes on the
// callback path, exported so the membership can be compared against the write
// path's own set rather than sampled.
//
// It has to hold the same members as internal/parameter.ConvertableParameters:
// that set decides whether a write is decomposed into the command tracker,
// this one decides whether the callback coming back is decomposed into
// constituent data points. A parameter listed on one side only is written as
// sub-parameters and never reassembled, or reassembled from a value that was
// never tracked.
// loom:reachable:reason="read by IsCombinedParameter, which the callback handler gates every event on; RTA scores call edges only, so a slice read is invisible to it"
var CombinedParameters = []hmenum.Parameter{
	hmenum.ParameterCombinedParameter,
	hmenum.ParameterLevelCombined,
}

// IsCombinedParameter reports whether name designates a wire shape
// that needs structural decomposition before reaching the model layer.
//
// It reads [CombinedParameters], so the exported set is the input of this
// function and not a description of it: the contract test that compares the
// set against the write path's own (TestConvertableParameterSetsAgree)
// thereby covers what the callback path really decomposes.
func IsCombinedParameter(name string) bool {
	return slices.Contains(CombinedParameters, hmenum.Parameter(name))
}

// ParseCombinedParameter parses a CCU combined-parameter wire string into the
// values of its constituent parameters. It returns ok=false and a nil map when
// the value cannot be parsed; the caller then drops the update.
//
// It is the only decode in the daemon: the callback handler gates on
// [IsCombinedParameter] and calls this, and
// InterfaceClient.WriteUnconfirmedValue in the parent package
// resolves the values it tracks through it. The encode direction is
// internal/parameter.ConvertHMLevelToCPV.
//
// Supported parameters:
//
//   - "COMBINED_PARAMETER" → {LEVEL: float, LEVEL_2: float}
//   - "LEVEL_COMBINED"     → {LEVEL: float, LEVEL_SLATS: float}
//
// Any other name yields (nil, false).
func ParseCombinedParameter(name, value string) (map[string]any, bool) {
	switch name {
	case parameterCombined:
		return parseCombined(value)
	case parameterLevelCombined:
		return parseLevelCombined(value)
	default:
		return nil, false
	}
}

// parseCombined handles "L=100,L2=50"-style HmIP thermostat values.
// Each shorthand key (`L`, `L2`) maps to a canonical Parameter and
// the numeric component is divided by 100 (HmIP percent → 0..1
// float). Unknown shortcuts are silently dropped, and so is a level of
// [combinedLevelIgnore], which names no position. Any malformed
// pair (missing `=`, non-numeric value, …) aborts the whole parse
// and returns (nil, false).
func parseCombined(value string) (map[string]any, bool) {
	if value == "" {
		return nil, false
	}
	out := make(map[string]any, 2)
	for pair := range strings.SplitSeq(value, ",") {
		before, after, ok0 := strings.Cut(pair, "=")
		if !ok0 {
			return nil, false
		}
		short, raw := before, after
		canonical := combinedShortToParameter(short)
		if canonical == "" {
			// Unknown shorthand: skipped, the other pairs still count.
			continue
		}
		percent, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return nil, false
		}
		if percent == combinedLevelIgnore {
			continue
		}
		out[canonical] = float64(percent) / 100
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// parseLevelCombined handles "0x64,0x32"-style blind values. Both halves go
// through [convertCpvLevelHm], which hands a non-hex half back as the string it
// was. A value without a comma, or with more than two parts, yields no result.
func parseLevelCombined(value string) (map[string]any, bool) {
	if !strings.Contains(value, ",") {
		return nil, false
	}
	parts := strings.Split(value, ",")
	if len(parts) != 2 {
		return nil, false
	}
	l1 := convertCpvLevelHm(parts[0])
	l2 := convertCpvLevelHm(parts[1])
	return map[string]any{
		parameterLevel:      l1,
		parameterLevelSlats: l2,
	}, true
}

// combinedShortToParameter maps the wire-side shortcut of a
// combined-parameter pair to its canonical Parameter name. Unknown
// shortcuts return "" so callers can choose to skip them.
func combinedShortToParameter(short string) string {
	switch short {
	case combinedShortLevel:
		return parameterLevel
	case combinedShortLevel2:
		return parameterLevel2
	default:
		return ""
	}
}

// convertCpvLevelHm parses an HM-style hex level: 0xNN where the
// numeric value divided by 200 maps to 0..1 float. Input without the
// prefix comes back as the raw string, so callers must be prepared to
// receive one.
func convertCpvLevelHm(value string) any {
	v := strings.TrimSpace(value)
	if !strings.HasPrefix(v, "0x") && !strings.HasPrefix(v, "0X") {
		return v
	}
	n, err := strconv.ParseUint(v[2:], 16, 64)
	if err != nil {
		// Hex prefix but not a number: hand the raw value through, as
		// for a value without the prefix.
		return v
	}
	return float64(n) / 100 / 2
}
