// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/store/linkprofile"
)

// profileDoc is the outer shape of a link-profile archive: a map from sender channel type to the profile set that
// applies when that sender is linked to the receiver. Only the keys
// used by the matcher and the filter are unmarshalled — everything
// else stays as json.RawMessage so the SPA receives the full payload
// verbatim.
type profileDoc map[string]senderProfileSet

type senderProfileSet struct {
	Profiles []profileDef `json:"profiles"`
}

type profileDef struct {
	ID     int                               `json:"id"`
	Name   map[string]string                 `json:"name"`
	Desc   map[string]string                 `json:"description,omitempty"`
	Params map[string]profileParamConstraint `json:"params,omitempty"`
}

// profileParamConstraint is one parameter's constraint as the archive states it.
// `Value` / `Default` / `MinValue` / `MaxValue` are json.RawMessage
// because the archives sometimes ship integers, sometimes floats, and
// the matcher normalises them to float64 itself.
type profileParamConstraint struct {
	ConstraintType string            `json:"constraint_type"`
	Value          json.RawMessage   `json:"value,omitempty"`
	Values         []json.RawMessage `json:"values,omitempty"`
	Default        json.RawMessage   `json:"default,omitempty"`
	MinValue       json.RawMessage   `json:"min_value,omitempty"`
	MaxValue       json.RawMessage   `json:"max_value,omitempty"`
}

// senderTypeAliases maps CCU-reported sender channel types that do not appear
// as a key in the profile archives to the key that carries the same profiles.
// The archives come from the CCU WebUI's easymode files and use a subset of the
// channel types devices report: there is a PRESENCEDETECTOR_TRANSCEIVER key but
// none for the motion detectors, and a SHUTTER_CONTACT key but none for its
// transceiver form. The Python reference has no such table. Without this
// mapping the link editor shows all sender variants (no filter) and the
// active-profile detector returns 0 for links from those senders.
//
// The lookup chain resolveSenderType() walks: exact → alias →
// strip `_VIRTUAL_` token → alias of stripped form.
var senderTypeAliases = map[string]string{
	"MOTIONDETECTOR_TRANSCEIVER":         "PRESENCEDETECTOR_TRANSCEIVER",
	"MOTIONDETECTOR_VIRTUAL_TRANSCEIVER": "PRESENCEDETECTOR_TRANSCEIVER",
	"SHUTTER_CONTACT_TRANSCEIVER":        "SHUTTER_CONTACT",
}

// resolveSenderType picks the first sender-type key that exists in
// `doc` from the lookup chain applied to `raw`. Returns "" when no
// variant resolves — i.e. the archive genuinely has no profile for
// this pairing.
func resolveSenderType(doc profileDoc, raw string) string {
	if raw == "" {
		return ""
	}
	candidates := []string{raw}
	if alias, ok := senderTypeAliases[raw]; ok {
		candidates = append(candidates, alias)
	}
	// Generic _VIRTUAL_ → "" normalisation (KEY_VIRTUAL_TRANSCEIVER
	// → KEY_TRANSCEIVER): HmIP exposes virtual-channel forms that
	// have no key of their own in the archives.
	if stripped := strings.ReplaceAll(raw, "_VIRTUAL_", "_"); stripped != raw {
		candidates = append(candidates, stripped)
		if alias, ok := senderTypeAliases[stripped]; ok {
			candidates = append(candidates, alias)
		}
	}
	for _, c := range candidates {
		if _, ok := doc[c]; ok {
			return c
		}
	}
	return ""
}

// filterProfileDocBySender extracts only the sub-document for the
// given sender type. Returns the narrowed raw JSON, the parsed
// profile list, and the **resolved** sender key (the key that
// actually exists in the archive — may differ from the caller's
// senderType when the resolution chain aliased or normalised it).
// Empty result when no alias can be resolved against the archive.
func filterProfileDocBySender(raw json.RawMessage, senderType string) (narrowed json.RawMessage, profiles []profileDef, resolvedKey string, err error) {
	if len(raw) == 0 || senderType == "" {
		return nil, nil, "", nil
	}
	var doc profileDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, "", err
	}
	key := resolveSenderType(doc, senderType)
	if key == "" {
		return nil, nil, "", nil
	}
	set := doc[key]
	out, err := json.Marshal(profileDoc{key: set})
	if err != nil {
		return nil, nil, "", err
	}
	return out, set.Profiles, key, nil
}

// matchActiveProfile returns the id of the most specific profile whose
// constraints are satisfied by `current`.
//
//   - Profiles with id == 0 or no params are skipped (they are the "Expert"
//     fallback).
//   - A profile matches when every parameter present in `current` that also
//     appears in the profile satisfies its constraint (fixed / list / range).
//     Missing keys in `current` are ignored.
//   - The match with the highest [linkprofile.ProfileSpecificity] wins; the
//     first one keeps a tie.
//
// Returns 0 when nothing matches.
func matchActiveProfile(profiles []profileDef, current map[string]any) int {
	bestID := 0
	bestScore := math.Inf(-1)
	for _, p := range profiles {
		if p.ID == 0 || len(p.Params) == 0 {
			continue
		}
		if !profileMatches(p.Params, current) {
			continue
		}
		if score := profileSpecificity(p.Params); score > bestScore {
			bestScore = score
			bestID = p.ID
		}
	}
	return bestID
}

// profileMatches reports whether every constraint in `params` is
// satisfied by the corresponding value in `current`. Missing keys in
// `current` are ignored (no decision either way).
//
// The rule itself lives in [linkprofile.ProfileMatches]; this converts the raw
// JSON constraints the schema carries into the decoded ones the store uses and
// asks it, so both apply one rule.
//
// What is shared is the rule; what stays here is the input preparation, and
// the difference is deliberate. This plane reads values straight off the wire,
// where a number may arrive as a string (unverified for LINK paramsets), so it
// parses one before asking. The store reads values it decoded itself and refuses strings
// on purpose (see its toFloat64): whether a LINK paramset can carry one there
// is not decidable from the CCU sources, and reading a string as a number in
// the wrong place risks a silent mismatch. Same rule, different inputs, both
// stated.
func profileMatches(params map[string]profileParamConstraint, current map[string]any) bool {
	converted := make(map[string]linkprofile.ParamConstraint, len(params))
	for name := range params {
		c := params[name]
		converted[name] = linkprofile.ParamConstraint{
			ConstraintType: c.ConstraintType,
			Value:          decodeFloatPtr(c.Value),
			Values:         decodeFloatSlice(c.Values),
			Default:        decodeFloatPtr(c.Default),
			MinValue:       decodeFloatPtr(c.MinValue),
			MaxValue:       decodeFloatPtr(c.MaxValue),
		}
	}
	return linkprofile.ProfileMatches(converted, normalizeProfileValues(current))
}

// normalizeProfileValues parses numeric strings so a wire value that arrived
// as `"1"` is compared as the number it denotes. Applied on this plane only —
// see [profileMatches].
func normalizeProfileValues(current map[string]any) map[string]any {
	out := make(map[string]any, len(current))
	for name, raw := range current {
		if str, ok := raw.(string); ok {
			if f, err := strconv.ParseFloat(str, 64); err == nil {
				out[name] = f
				continue
			}
		}
		out[name] = raw
	}
	return out
}

// decodeFloatPtr decodes a raw JSON number, or nil when absent or unreadable.
func decodeFloatPtr(raw json.RawMessage) *float64 {
	v, ok := decodeFloat(raw)
	if !ok {
		return nil
	}
	return &v
}

// decodeFloatSlice decodes a list of raw JSON numbers, dropping unreadable
// entries rather than failing the whole constraint.
func decodeFloatSlice(raws []json.RawMessage) []float64 {
	if len(raws) == 0 {
		return nil
	}
	out := make([]float64, 0, len(raws))
	for _, raw := range raws {
		if v, ok := decodeFloat(raw); ok {
			out = append(out, v)
		}
	}
	return out
}

// profileSpecificity scores a profile through the one implementation, in
// [linkprofile.ProfileSpecificity]: both planes resolve the active profile, so
// two scorers could name different profiles for one channel.
func profileSpecificity(params map[string]profileParamConstraint) float64 {
	types := make([]string, 0, len(params))
	for name := range params {
		types = append(types, params[name].ConstraintType)
	}
	return linkprofile.ProfileSpecificity(types)
}

// toFloat narrows whatever the CCU returned (int / float / string)
// to a float64 for numeric comparison. Returns ok=false when the
// value is not numeric. Only tests call it.
func toFloat(v any) (float64, bool) {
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
		if f, err := strconv.ParseFloat(t, 64); err == nil {
			return f, true
		}
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f, true
		}
	}
	return 0, false
}

// decodeFloat unmarshals a raw JSON number. Returns ok=false on
// empty / non-numeric payloads.
func decodeFloat(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return 0, false
	}
	return f, true
}

// peerChannelType resolves the sender channel's type for a given
// peer address. Walks the registry so cross-device peers resolve
// too. Returns "" when the peer is unknown.
//
// The type is returned as the CCU reports it. [resolveSenderType] maps it to a
// key of the profile archive; the receiver side is aliased separately, through
// _receiver_type_aliases.json.
func (a *UISchemaAdapter) peerChannelType(ctx context.Context, peerAddress string) string {
	if a.registry == nil || peerAddress == "" {
		return ""
	}
	devAddr := deviceAddressOf(peerAddress)
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(devAddr)
		if !ok {
			continue
		}
		ch := dev.Channel(peerAddress)
		if ch == nil {
			return ""
		}
		if ch.Type != "" {
			return ch.Type
		}
		// Only fall back to the device model when the channel itself
		// carries no type — this happens for bare placeholder channels
		// created via adapter stubs. Never alias-resolve here.
		return dev.Model
	}
	return ""
}
