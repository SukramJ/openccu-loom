// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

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
