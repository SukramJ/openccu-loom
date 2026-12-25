// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package visibility

import "github.com/SukramJ/openccu-loom/pkg/hmenum"

// ignoreCacheKey is the composite key used to memoise
// [ParameterDecider.IsParameterIgnored] lookups.
//
// Using a typed struct as the map key (instead of a concatenated string)
// eliminates separator-ambiguity (model names that contain '|') and avoids
// a heap allocation per lookup after warm-up.
//
// central carries the querying central's name so a verdict computed for one
// CCU's un-ignore rules is never served back to a different CCU sharing the
// same decider instance (multi-CCU is first class, ADR 0002).
type ignoreCacheKey struct {
	central     string
	model       string
	channelType string
	channelNo   int
	paramsetKey hmenum.ParamsetKey
	parameter   hmenum.Parameter
}

// IgnoreCacheKey is the exported variant of [ignoreCacheKey]. Nothing uses
// it.
type IgnoreCacheKey struct {
	Central     string
	Model       string
	ChannelType string
	ChannelNo   int
	ParamsetKey hmenum.ParamsetKey
	Parameter   hmenum.Parameter
}

// UnIgnoreCacheKey is a composite key for an un-ignore lookup. Nothing uses
// it: un-ignore lookups are not memoised on their own.
//
// CustomOnly distinguishes a lookup that considers only operator-provided
// rules from one that includes the built-in device rules.
type UnIgnoreCacheKey struct {
	Central     string
	Model       string
	ChannelType string
	ParamsetKey hmenum.ParamsetKey
	Parameter   hmenum.Parameter
	CustomOnly  bool
}

// ParsedUnIgnoreRules is the container returned by [ParseUnIgnore]. It wraps
// the parsed entries and carries a count of lines that were skipped due to
// parse errors.
type ParsedUnIgnoreRules struct {
	// Entries holds the successfully parsed un-ignore rules.
	Entries []UnIgnoreEntry
	// SkippedLines is the number of non-empty, non-comment lines that
	// could not be parsed.
	SkippedLines int
}
