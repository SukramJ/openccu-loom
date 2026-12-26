// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package custom

import "sync"

var (
	defaultOnce     sync.Once
	defaultRegistry *Registry
)

// DefaultRegistry returns the process-wide profile registry populated
// by [RegisterProfiles]. Package consumers should fetch the
// registry through this accessor rather than constructing their own,
// unless they need an isolated instance (tests, alternate profile
// sets).
//
// First call lazily registers every catalogued profile; subsequent
// calls reuse the cached registry.
func DefaultRegistry() *Registry {
	defaultOnce.Do(func() {
		defaultRegistry = NewRegistry()
		RegisterProfiles(defaultRegistry)
		registerDefaultBlacklist(defaultRegistry)
	})
	return defaultRegistry
}

// registerDefaultBlacklist names the models that get no custom data point
// although a catalogued model name is a prefix of theirs. HmIP-STHO is an
// outdoor sensor that the HmIP-STH thermostat entry would otherwise match
// and turn into a Climate. The list is maintained by hand.
func registerDefaultBlacklist(r *Registry) {
	r.Blacklist(
		// Climate
		"HmIP-STHO",
	)
}
