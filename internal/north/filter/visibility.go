// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package filter provides outbound adapter filters that gate what the
// north-bound layer exposes to clients. Visibility is the primary concern:
// the [VisibilitySet] interface answers "should this (model, channelType,
// paramset, parameter) tuple be surfaced to the user?"
//
// The REST data-point listings and the MQTT publish path consult a
// [VisibilitySet]; the WebSocket value events are not filtered. The nil value is explicitly safe and means
// "no filter — expose everything", which preserves backward compatibility
// for tests and bare wiring paths that have no visibility registry wired.
//
// Decision: ADR 0005.
package filter

import (
	"github.com/SukramJ/openccu-loom/internal/store/visibility"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// VisibilitySet is the narrow question a filtered adapter asks:
// "Is this parameter in the user-facing visible-set?"
//
// A parameter is in the visible-set iff it is not hidden by the
// [visibility.Rules] OR is explicitly un-ignored via an UnIgnore entry.
// Concretely: a call returns true iff [visibility.Registry.IsAllowedForChannel]
// would return true for the same arguments.
//
// Adapters inject this interface rather than the full [*visibility.Registry]
// so they do not take a dependency on the un-ignore loading machinery.
type VisibilitySet interface {
	// VisibleForChannel reports whether the (model, channelType, channelNo,
	// paramset, parameter) tuple should be surfaced to API clients. The
	// channel number decides the MASTER channel whitelist. A nil receiver
	// must be treated as "everything visible" (no filter configured).
	VisibleForChannel(model, channelType string, channelNo int, paramset hmenum.ParamsetKey, p hmenum.Parameter) bool
}

// Adapter wraps a [*visibility.Registry] as a [VisibilitySet]. Nil-safe:
// when the receiver or the underlying registry is nil every call returns
// true (no filter = everything visible).
type Adapter struct {
	reg *visibility.Registry
}

// NewAdapter constructs an [Adapter] around reg. Passing nil is valid and
// produces a pass-through filter (everything visible).
func NewAdapter(reg *visibility.Registry) *Adapter {
	return &Adapter{reg: reg}
}

// VisibleForChannel implements [VisibilitySet]. Delegates to
// [visibility.Registry.IsAllowedForChannel] with the concrete channel number
// so the MASTER channel-whitelist gating can make a precise decision.
// Returns true when a is nil or the underlying registry is nil.
func (a *Adapter) VisibleForChannel(model, channelType string, channelNo int, paramset hmenum.ParamsetKey, p hmenum.Parameter) bool {
	if a == nil || a.reg == nil {
		return true
	}
	return a.reg.IsAllowedForChannel(model, channelType, channelNo, paramset, p)
}
