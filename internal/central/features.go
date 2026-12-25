// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package central

import (
	"maps"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// FeatureState is one feature's availability on a central.
type FeatureState struct {
	Available bool
	// Reason is empty when Available.
	Reason hmenum.FeatureReason
	// Scope is the missing credential scope when Reason is
	// [hmenum.FeatureReasonMissingScope].
	Scope string
	// Addon names the add-on that is not running when Reason is
	// [hmenum.FeatureReasonAddonNotRunning].
	Addon string
}

// Features answers "can this central do X right now, and if not, why". It is
// per central — not per interface backend — because what is offered depends
// on the system behind the central and, on a token-authenticated system, on
// the scopes of the daemon's credential, both of which can change at runtime.
//
// A Features value is immutable; a change builds a new one. The zero value
// reports every feature unavailable with [hmenum.FeatureReasonNotReady]: a
// central that has not finished its first bring-up offers nothing yet.
type Features struct {
	system  hmenum.SystemType
	variant hmenum.SystemVariant
	states  map[hmenum.Feature]FeatureState
}

// NewFeatures builds a feature set for system, in the feature catalog's
// column variant, from states. A key missing from states reads as not
// supported by the system.
func NewFeatures(system hmenum.SystemType, variant hmenum.SystemVariant, states map[hmenum.Feature]FeatureState) Features {
	return Features{system: system, variant: variant, states: maps.Clone(states)}
}

// SystemType reports the system the set describes; empty before the first
// bring-up.
func (f Features) SystemType() hmenum.SystemType { return f.system }

// Variant reports the feature catalog's column the central belongs to;
// empty before the first bring-up and while the product is not resolved.
func (f Features) Variant() hmenum.SystemVariant { return f.variant }

// Known reports whether the set describes a resolved system rather than the
// not-yet-ready placeholder.
func (f Features) Known() bool { return f.states != nil }

// State returns one feature's availability.
func (f Features) State(k hmenum.Feature) FeatureState {
	if f.states == nil {
		return FeatureState{Reason: hmenum.FeatureReasonNotReady}
	}
	if s, ok := f.states[k]; ok {
		return s
	}
	return FeatureState{Reason: hmenum.FeatureReasonNotSupported}
}

// Available is shorthand for State(k).Available.
func (f Features) Available(k hmenum.Feature) bool { return f.State(k).Available }

// Require returns nil when k is available, otherwise a
// [*hmerr.FeatureUnavailableError] for central that wraps legacy — the error
// the caller's existing code branches on.
func (f Features) Require(central string, k hmenum.Feature, legacy error) error {
	s := f.State(k)
	if s.Available {
		return nil
	}
	return &hmerr.FeatureUnavailableError{
		Central: central,
		Feature: k,
		Reason:  s.Reason,
		Scope:   s.Scope,
		Addon:   s.Addon,
		Legacy:  legacy,
	}
}

// Equal reports whether two sets describe the same system with the same
// states.
func (f Features) Equal(o Features) bool {
	if f.system != o.system || f.variant != o.variant || (f.states == nil) != (o.states == nil) {
		return false
	}
	return maps.Equal(f.states, o.states)
}

// Features returns what the central can do right now.
func (u *Unit) Features() Features {
	u.featuresMu.RLock()
	defer u.featuresMu.RUnlock()
	return u.features
}

// SetFeatures records the feature set the south-bound profile resolved and
// publishes [hmevent.CentralFeaturesChangedEvent] when the central's set
// differs from the previous one, so a bring-up that re-resolves the same set
// on every generation does not wake every north-bound surface. Probe results
// recorded earlier stay applied (see [Unit.RecordFeatureProbe]).
func (u *Unit) SetFeatures(f Features) {
	u.featuresMu.Lock()
	u.featureBase = f
	changed := u.applyFeaturesLocked()
	u.featuresMu.Unlock()
	u.publishFeaturesChanged(changed)
}

// RecordFeatureProbe records what a probe of the system found for k: a
// feature whose availability the system does not state up front, only an
// attempt reveals (the ValueChange methods of a CCU). The result applies
// only where the resolved set leaves k open — reported as
// [hmenum.FeatureReasonNotReady] in a known set — so a feature the system
// lacks or the configuration leaves off stays so whatever a probe finds. It
// outlives a bring-up generation: the next generation's probe replaces it.
func (u *Unit) RecordFeatureProbe(k hmenum.Feature, s FeatureState) {
	u.featuresMu.Lock()
	if u.featureProbes == nil {
		u.featureProbes = map[hmenum.Feature]FeatureState{}
	}
	u.featureProbes[k] = s
	changed := u.applyFeaturesLocked()
	u.featuresMu.Unlock()
	u.publishFeaturesChanged(changed)
}

// applyFeaturesLocked rebuilds the effective set from the base set and the
// probe results and reports whether it changed. featuresMu must be held.
func (u *Unit) applyFeaturesLocked() bool {
	next := u.featureBase
	if next.Known() && len(u.featureProbes) > 0 {
		states := maps.Clone(next.states)
		for k, s := range u.featureProbes {
			if cur, ok := states[k]; ok && !cur.Available && cur.Reason == hmenum.FeatureReasonNotReady {
				states[k] = s
			}
		}
		next.states = states
	}
	changed := !u.features.Equal(next)
	u.features = next
	return changed
}

func (u *Unit) publishFeaturesChanged(changed bool) {
	if changed && u.EventBus != nil {
		u.EventBus.Publish(hmevent.CentralFeaturesChangedEvent{
			Base:        hmevent.NewBase(),
			CentralName: u.Name(),
		})
	}
}
