// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package linkprofile provides a read-only store for easymode link profiles.
//
// Link profiles are predefined parameter-set templates for direct device
// links (LINK paramsets). They are the "direct link" equivalent of
// master profiles — a user picks a named preset (e.g. "Short-press → dim
// up") instead of setting individual parameters by hand.
//
// Data source: the profile archives embedded in the shared metadata module
// (ccudata.ProfilesFS), one .json.gz file per receiver channel type (the file
// name) with the sender channel types as top-level JSON keys, plus the alias
// table _receiver_type_aliases.json.
//
// Receiver-type aliases (e.g. OPTICAL_SIGNAL_RECEIVER →
// DIMMER_VIRTUAL_RECEIVER) are applied before every lookup so that CCU types
// that do not appear verbatim in the archive are still resolved.
//
// File format (per .json.gz):
//
//	{
//	  "<senderChannelType>": {
//	    "profiles": [
//	      { "id": 0, "name": {"en": "Expert", "de": "Experte"}, "description": {…}, "params": {…} },
//	      { "id": 1, … }
//	    ]
//	  },
//	  …
//	}
//
// MatchActiveProfile computes the most-specific matching profile given the
// current live LINK-paramset values — specificity = fixed_count −
// loose_count×100. The rule is that of the Python reference's
// match_active_profile (profile_store.py), with three differences: numbers
// are compared with a small relative tolerance, a numeric string counts as a
// mismatch instead of being parsed, and a "list" constraint without values is
// ignored.
package linkprofile

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
)

// profileFS serves the archives from the shared metadata module. The
// files used to be duplicated into this package, which meant a data
// refresh reached the module but not this copy: it still carried the
// CCU's HTML references and the pre-3.89.5 constraint set long after the
// module had moved on.
var profileFS = ccudata.ProfilesFS()

// aliasFile is the receiver-type alias table, alongside the archives.
const aliasFile = "_receiver_type_aliases.json"

// ErrUnsupported is returned when the link-profile store has no data for
// the requested receiver channel type:
// the embedded archives carry no file for the receiver type.
//
// Callers that display the link-edit form should treat ErrUnsupported
// as "no profiles available" — show the raw parameter editor.
var ErrUnsupported = errors.New("linkprofile: no profiles available for this channel-type pair")

// ParamConstraint is the constraint the archive places on one LINK
// parameter within a profile definition.
type ParamConstraint struct {
	// ConstraintType is one of "fixed", "list", or "range".
	ConstraintType string    `json:"constraint_type"`
	Value          *float64  `json:"value,omitempty"`
	Values         []float64 `json:"values,omitempty"`
	Default        *float64  `json:"default,omitempty"`
	MinValue       *float64  `json:"min_value,omitempty"`
	MaxValue       *float64  `json:"max_value,omitempty"`
}

// Profile is one link-profile entry: a numeric id, a localised name,
// and the LINK-paramset values to apply.
// loom:reachable:reason="the element type of what GetLinkProfiles and GetProfileByID return and the receiver of FixedParams and ApplyValues, all called from internal/central/adapter/link_profiles_adapter.go; a struct production reaches only as a slice element, which the analyzer's type heuristic cannot see used"
type Profile struct {
	// ID is the profile number as the archive carries it; 0 is the
	// "Expert" entry.
	ID int `json:"id"`
	// Name is the localised human-readable name keyed by locale ("en",
	// "de", …).
	Name map[string]string `json:"name"`
	// Description is an optional localised description.
	Description map[string]string `json:"description,omitempty"`
	// Params contains the LINK-paramset constraints for this profile.
	Params map[string]ParamConstraint `json:"params,omitempty"`
}

// LocalisedName returns the locale-keyed name, falling back to "en"
// then the first available entry.
func (p Profile) LocalisedName(locale string) string {
	return localised(p.Name, locale)
}

// LocalisedDescription returns the locale-keyed description.
func (p Profile) LocalisedDescription(locale string) string {
	return localised(p.Description, locale)
}

// FixedParams returns a map of parameter names to their fixed values.
// Only constraints with ConstraintType "fixed" and a non-nil Value are
// included. This is what gets applied to the LINK paramset when the
// user picks a profile.
func (p Profile) FixedParams() map[string]float64 {
	out := make(map[string]float64, len(p.Params))
	for name, c := range p.Params {
		if c.ConstraintType == "fixed" && c.Value != nil {
			out[name] = *c.Value
		}
	}
	return out
}

// ApplyValues returns the value set written to the LINK paramset when this
// profile is applied: every "fixed" constraint's Value, plus the Default of
// every non-fixed ("list" or "range") constraint that carries one. Nothing
// else is written.
//
// Applying a profile does not necessarily make it the profile a later read
// (see [Store.MatchActiveProfile]) reports as active. The parameters that
// distinguish sibling profiles are frequently "list" constraints without a
// default: SWITCH_VIRTUAL_RECEIVER/KEY_TRANSCEIVER's profiles carry
// SHORT_JT_ON as list [1,3] for one profile and list [4,6] for another,
// neither carrying a default, so applying either profile leaves that
// parameter at whatever the device already held. Choosing a value for it
// here would mean inventing one the archive does not carry.
func (p Profile) ApplyValues() map[string]any {
	out := make(map[string]any, len(p.Params))
	for name, c := range p.Params {
		switch {
		case c.ConstraintType == "fixed" && c.Value != nil:
			out[name] = *c.Value
		case c.ConstraintType != "fixed" && c.Default != nil:
			out[name] = *c.Default
		}
	}
	return out
}

// cloneProfile returns a deep-enough copy of p: the Name, Description and
// Params maps are cloned so a caller mutating the returned Profile cannot
// reach into the store's cached copy (the cache holds the only slice
// backing these profiles, shared across every lookup).
func cloneProfile(p Profile) Profile {
	p.Name = maps.Clone(p.Name)
	p.Description = maps.Clone(p.Description)
	p.Params = maps.Clone(p.Params)
	return p
}

func localised(m map[string]string, locale string) string {
	if v, ok := m[locale]; ok && v != "" {
		return v
	}
	if v, ok := m["en"]; ok && v != "" {
		return v
	}
	for _, v := range m {
		if v != "" {
			return v
		}
	}
	return ""
}

// Store is the lookup surface for link profiles, backed by embedded
// .json.gz archives. The cache is populated lazily per receiver
// channel type (one file = one receiver type).
//
// Use [New] to construct a store; it loads the alias table and allocates
// the caches.
// loom:reachable:reason="held as LinkProfilesAdapter.store and as the second parameter of NewLinkProfilesAdapter, constructed at cmd/openccu-loom/ws_adapters.go and passed there on every boot; the analyzer counted it reachable through TestLinkProfile until that method was removed, and it reaches the remaining methods through the adapter's field rather than a named variable"
type Store struct {
	mu      sync.Mutex
	aliases map[string]string               // receiverType → canonical receiverType
	cache   map[string]map[string][]Profile // effectiveReceiverType → senderType → []Profile
	missing map[string]struct{}             // effectiveReceiverType confirmed to have no archive
}

// New constructs a [Store] backed by the embedded archives and
// receiver-type aliases of the shared metadata module.
func New() *Store {
	s := &Store{
		aliases: make(map[string]string),
		cache:   make(map[string]map[string][]Profile),
		missing: make(map[string]struct{}),
	}
	// Load aliases once at construction time. Failure is non-fatal —
	// aliasing is best-effort; the raw type will still be tried.
	raw, err := fs.ReadFile(profileFS, aliasFile)
	if err != nil {
		s.aliases = make(map[string]string)
	} else if err := json.Unmarshal(raw, &s.aliases); err != nil {
		s.aliases = make(map[string]string)
	}
	return s
}

// effectiveReceiver resolves receiver-type aliases and returns the
// canonical type to use for archive lookup.
func (s *Store) effectiveReceiver(receiverChannelType string) string {
	if alias, ok := s.aliases[receiverChannelType]; ok {
		return alias
	}
	return receiverChannelType
}

// GetLinkProfiles returns the available easymode profiles for the given
// (receiverChannelType, senderChannelType) pair in the requested locale.
//
// Returns nil (and a nil error) when no profiles are registered
// for the pair. Callers should treat an empty list as "use the raw
// parameter editor".
//
// The ctx argument is accepted for interface compatibility; the current
// implementation is synchronous and in-memory.
func (s *Store) GetLinkProfiles(_ context.Context, receiverChannelType, senderChannelType, locale string) ([]Profile, error) {
	if s == nil {
		return nil, nil
	}
	bucket, err := s.load(receiverChannelType)
	if err != nil {
		// Unknown receiver type: not an error for callers.
		return nil, nil //nolint:nilerr // absence of a profile bucket is a legitimate "no profiles" answer
	}
	profs, ok := bucket[senderChannelType]
	if !ok || len(profs) == 0 {
		return nil, nil
	}
	_ = locale // names are stored in their locale maps; callers use LocalisedName
	out := make([]Profile, len(profs))
	for i, p := range profs {
		out[i] = cloneProfile(p)
	}
	return out, nil
}

// GetProfileByID returns a single profile by receiver type, sender type, and
// numeric ID. Returns (Profile{}, false) when the combination is not found.
func (s *Store) GetProfileByID(receiverChannelType, senderChannelType string, id int) (Profile, bool) {
	if s == nil {
		return Profile{}, false
	}
	bucket, err := s.load(receiverChannelType)
	if err != nil {
		return Profile{}, false
	}
	profs, ok := bucket[senderChannelType]
	if !ok {
		return Profile{}, false
	}
	for _, p := range profs {
		if p.ID == id {
			return cloneProfile(p), true
		}
	}
	return Profile{}, false
}

// MatchActiveProfile returns the ID of the currently active profile (0 =
// Expert / no match) given the live LINK-paramset values.
//
// Specificity is fixed_count − loose_count×100. When multiple profiles match,
// the most specific one wins.
//
// This package is where "which link profile is active" is decided, because
// two planes ask it of the same embedded archive: the WS link-profile list
// calls this method, and the SPA's link UI schema resolves the same question
// from the raw JSON constraints it forwards. Both halves of the rule are
// shared: that plane converts its constraints and calls [ProfileMatches] and
// [ProfileSpecificity] rather than restating them.
// TestW2StoMatchActiveProfile_SpecificityOrdersMatchingProfiles pins the
// weight, the per-constraint penalty and the match-before-score order through
// this method, and TestProfileSpecificityAgreesWithTheStore pins that the
// other plane scores alike. One difference remains outside the shared rule:
// the other plane parses numeric strings before it asks, this one refuses
// them (see toFloat64).
func (s *Store) MatchActiveProfile(receiverChannelType, senderChannelType string, currentValues map[string]any) int {
	if s == nil {
		return 0
	}
	bucket, err := s.load(receiverChannelType)
	if err != nil {
		return 0
	}
	profs, ok := bucket[senderChannelType]
	if !ok {
		return 0
	}
	bestID := 0
	bestScore := math.Inf(-1)
	for _, p := range profs {
		if p.ID == 0 || len(p.Params) == 0 {
			continue
		}
		if !ProfileMatches(p.Params, currentValues) {
			continue
		}
		score := profileSpecificity(p.Params)
		if score > bestScore {
			bestScore = score
			bestID = p.ID
		}
	}
	return bestID
}

// Register pre-loads profiles for a (receiverChannelType, senderChannelType)
// pair. Only tests call it; production profiles come from the archives.
//
// receiverChannelType is resolved through the same alias table as [load],
// so a pair registered under an alias spelling is reachable under both the
// alias and its canonical target — matching every lookup path.
func (s *Store) Register(receiverChannelType, senderChannelType string, profs []Profile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	effective := s.effectiveReceiver(receiverChannelType)
	if s.cache == nil {
		s.cache = make(map[string]map[string][]Profile)
	}
	if _, ok := s.cache[effective]; !ok {
		s.cache[effective] = make(map[string][]Profile)
	}
	s.cache[effective][senderChannelType] = profs
	delete(s.missing, effective)
}

// ReceiverTypes returns all receiver channel types for which the embedded
// archive contains profiles (the basenames of the .json.gz files).
func (s *Store) ReceiverTypes() ([]string, error) {
	entries, err := fs.ReadDir(profileFS, ".")
	if err != nil {
		return nil, fmt.Errorf("linkprofile: read dir: %w", err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if len(name) > 8 && name[len(name)-8:] == ".json.gz" {
			out = append(out, name[:len(name)-8])
		}
	}
	return out, nil
}

// SenderTypes returns the sorted sender-channel-type buckets present in one
// receiver's archive — the top-level JSON keys of its .json.gz file. This is
// the pair-keyed counterpart to [Store.ReceiverTypes]: a caller offering an
// operator a choice of link partners needs to know which sender types a
// given receiver actually has profiles for.
//
// receiverChannelType is resolved through the same alias table as [load], so
// callers can pass either the alias or the canonical archive name.
func (s *Store) SenderTypes(receiverChannelType string) ([]string, error) {
	bucket, err := s.load(receiverChannelType)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(bucket))
	for senderType := range bucket {
		out = append(out, senderType)
	}
	slices.Sort(out)
	return out, nil
}

// load reads (and caches) the profile archive for one receiver channel type.
// Receiver-type aliases are applied before the lookup.
//
// An effective receiver type with no archive is recorded in s.missing so
// every subsequent call for the same type answers with the same
// (nil, ErrUnsupported) result — a plain nil cache entry cannot carry that
// distinction, because the zero value of a missing map key ("not cached
// yet") and a cached "no data" result are the same nil.
func (s *Store) load(receiverChannelType string) (map[string][]Profile, error) {
	if receiverChannelType == "" {
		return nil, errors.New("linkprofile: empty receiver channel type")
	}
	effective := s.effectiveReceiver(receiverChannelType)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.missing[effective]; known {
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, effective)
	}
	if cached, ok := s.cache[effective]; ok {
		return cached, nil
	}
	f, err := profileFS.Open(effective + ".json.gz")
	if err != nil {
		if s.missing == nil {
			s.missing = make(map[string]struct{})
		}
		s.missing[effective] = struct{}{}
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, effective)
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("linkprofile: gunzip %s: %w", effective, err)
	}
	defer func() { _ = gz.Close() }()

	var raw map[string]struct {
		Profiles []Profile `json:"profiles"`
	}
	if err := json.NewDecoder(gz).Decode(&raw); err != nil {
		return nil, fmt.Errorf("linkprofile: decode %s: %w", effective, err)
	}
	bucket := make(map[string][]Profile, len(raw))
	for senderType, v := range raw {
		// Some names and descriptions carry the CCU WebUI's percent
		// sequences ("Bet%E4tigung"), and the shared decoder also resolves
		// its HTML fragments; consumers render plain text, so both are
		// decoded once here rather than in each consumer. The constraints
		// in Params are matched by parameter name and stay untouched.
		for i := range v.Profiles {
			ccudata.UnescapeUITextMap(v.Profiles[i].Name)
			ccudata.UnescapeUITextMap(v.Profiles[i].Description)
		}
		bucket[senderType] = v.Profiles
	}
	s.cache[effective] = bucket
	return bucket, nil
}

// ProfileMatches reports whether no constraint in params contradicts the
// corresponding value in current. A parameter current does not carry decides
// nothing, and neither does a constraint without its value, list or both range
// bounds; a value that is not a number contradicts every constraint on it.
//
// Exported because the decision is made on two planes — the SPA's link schema
// resolves the active profile from raw JSON constraints while this store
// resolves it from decoded ones — and the two had already drifted: the other
// side compared floats with `!=` where this one uses a relative epsilon, so a
// value that survived a wire round-trip matched here and not there. One rule,
// one home; the caller converts its constraints and asks.
func ProfileMatches(params map[string]ParamConstraint, current map[string]any) bool {
	for name, c := range params {
		raw, ok := current[name]
		if !ok {
			continue
		}
		num, ok := toFloat64(raw)
		if !ok {
			return false
		}
		switch c.ConstraintType {
		case "fixed":
			if c.Value != nil && !floatsEqual(num, *c.Value) {
				return false
			}
		case "list":
			if len(c.Values) == 0 {
				continue
			}
			found := slices.ContainsFunc(c.Values, func(v float64) bool { return floatsEqual(num, v) })
			if !found {
				return false
			}
		case "range":
			if c.MinValue != nil && c.MaxValue != nil {
				if num < *c.MinValue || num > *c.MaxValue {
					return false
				}
			}
		}
	}
	return true
}

// ProfileSpecificityOfConstraints scores this plane's own constraint shape.
// Exported so a parity test can compare the two planes through the entry point
// each of them actually uses; production calls the unexported form directly,
// and this wrapper adds nothing but the export.
//
// loom:reachable:reason="test-only export over the unexported profileSpecificity this package uses in production; it exists so the cross-plane parity test drives the same arithmetic"
func ProfileSpecificityOfConstraints(params map[string]ParamConstraint) float64 {
	return profileSpecificity(params)
}

// profileSpecificity is the internal form: it projects this package's
// constraints onto the shared scorer.
func profileSpecificity(params map[string]ParamConstraint) float64 {
	types := make([]string, 0, len(params))
	for _, c := range params {
		types = append(types, c.ConstraintType)
	}
	return ProfileSpecificity(types)
}

// ProfileSpecificity scores a profile from its constraint types alone: every
// "fixed" constraint gains a point, every other kind subtracts 100, so an
// all-fixed profile always beats one with a loose constraint regardless of how
// many parameters each carries.
//
// It takes the types rather than the constraints because that is all the score
// reads, and because the other plane holds its constraints in a different
// shape — the SPA's link schema keeps them as raw JSON. Both planes resolve
// the active profile, and a second implementation of the score would let them
// name different profiles for one channel.
func ProfileSpecificity(constraintTypes []string) float64 {
	fixed, loose := 0, 0
	for _, t := range constraintTypes {
		if t == "fixed" {
			fixed++
		} else {
			loose++
		}
	}
	return float64(fixed) - float64(loose)*100
}

// floatsEqual reports whether a and b are equal within a relative
// tolerance, so a live paramset read that round-trips through float32
// or a wire encoding still matches an archive constraint written with
// more precision than the transport preserves. Every other constraint
// type in [ProfileMatches] ("range") compares strictly.
func floatsEqual(a, b float64) bool {
	scale := math.Max(math.Max(math.Abs(a), math.Abs(b)), 1.0)
	return math.Abs(a-b) <= 1e-6*scale
}

// toFloat64 narrows whatever the CCU returned (int / float / string)
// to a float64 for numeric comparison.
func toFloat64(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int32:
		return float64(t), true
	case int64:
		return float64(t), true
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case string:
		// Not trying strconv here — numeric strings are rare in LINK paramsets
		// and misidentifying would cause silent mismatches.
	}
	return 0, false
}
