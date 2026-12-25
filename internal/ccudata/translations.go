// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package ccudata

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// LocaleDE / LocaleEN are the locales the translation archive carries.
// Another one needs the data first.
const (
	LocaleDE = "de"
	LocaleEN = "en"
)

// Translations holds the parsed translation_extract archive.
//
// The archive's keys are lower-case; the locale-scoped maps use these
// forms:
// - channel_types_*: channel type (e.g. "shutter_transmitter")
// - device_models_*: model, sub-model or type_subtype (e.g. "263_130")
// - parameters_*: "parameter" or "channel_type|parameter" (e.g. "level")
// - parameter_values_*: "parameter=value" or "channel_type|parameter=value"
// (e.g. "control_mode=auto-mode")
// - parameter_help_*: parameter name (e.g. "acoustic_alarm_signal")
// - ui_labels_*: name of the WebUI's translation variable
type Translations struct {
	ChannelTypes    map[string]map[string]string // locale → key → label
	DeviceModels    map[string]map[string]string
	Parameters      map[string]map[string]string
	ParameterValues map[string]map[string]string
	ParameterHelp   map[string]map[string]string
	UILabels        map[string]map[string]string
	DeviceIcons     map[string]string // locale-independent: model or "type subtype" → icon file
	// valueIndices is a reverse index derived while loading: locale →
	// value_lower → shortest label. Used as the last-resort fallback in
	// ParameterValue when no parameter-specific translation is found.
	valueIndices map[string]map[string]string // locale → value_lower → label (shortest)
	// channelTypedParams is the derived set of parameters the table keys by
	// channel type at least once. It is the table's own statement that such a
	// parameter's meaning differs per channel type, which is what
	// [Translations.ParameterValueByIndex] needs to know.
	channelTypedParams map[string]map[string]struct{} // locale → param_lower → present
}

// ErrNoArchive is returned when the translation archive path is empty.
var ErrNoArchive = errors.New("ccudata: archive path is empty")

// LoadTranslations reads the gzipped JSON archive at path and overlays
// the same curated `translation_custom/` files [LoadTranslationsEmbedded]
// applies — an operator-supplied archive is a substitute for the
// embedded base extract, not for the curated overlay, so the two loaders
// must produce the same post-processed shape. Without this, an operator
// who points ccu_data.translations_path at a custom or regenerated
// extract silently loses every explicit-empty "primary parameter"
// marker the overlay carries (see [overlayCustomTranslations] and
// [Translations.ParameterLabelOk]).
//
// Returns [ErrNoArchive] when path is empty; other errors when the
// file is unreadable or the payload mismatches the expected shape. A
// corrupt overlay is not fatal — the caller still gets the base
// extract, same as [LoadTranslationsEmbedded].
func LoadTranslations(path string) (*Translations, error) {
	if path == "" {
		return nil, ErrNoArchive
	}
	f, err := os.Open(path) //nolint:gosec // operator-supplied path; see #20
	if err != nil {
		return nil, fmt.Errorf("ccudata: open %s: %w", path, err)
	}
	defer f.Close() //nolint:errcheck // read-only file

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("ccudata: gzip: %w", err)
	}
	defer gz.Close() //nolint:errcheck // read-only stream

	raw := make(map[string]map[string]string)
	if err := json.NewDecoder(gz).Decode(&raw); err != nil {
		return nil, fmt.Errorf("ccudata: decode: %w", err)
	}

	t := translationsFromRaw(raw)
	if err := overlayCustomTranslations(t); err != nil {
		return t, fmt.Errorf("ccudata: custom translations: %w", err)
	}
	return t, nil
}

// Empty returns a Translations struct with all maps non-nil. Used as
// the fallback when no archive is configured so callers don't have
// to nil-check on every lookup.
func Empty() *Translations {
	return &Translations{
		ChannelTypes:    map[string]map[string]string{},
		DeviceModels:    map[string]map[string]string{},
		Parameters:      map[string]map[string]string{},
		ParameterValues: map[string]map[string]string{},
		ParameterHelp:   map[string]map[string]string{},
		UILabels:        map[string]map[string]string{},
		DeviceIcons:     map[string]string{},
	}
}

// ChannelType returns the translated label for a channel type or the
// raw key when no translation exists. Lookups are case-insensitive.
func (t *Translations) ChannelType(locale, channelType string) string {
	if t == nil || channelType == "" {
		return channelType
	}
	table := t.ChannelTypes[locale]
	if table == nil {
		return channelType
	}
	if v, ok := table[strings.ToLower(channelType)]; ok {
		return v
	}
	if v, ok := table[channelType]; ok {
		return v
	}
	return channelType
}

// DeviceModel looks up the description for a table key as it stands (a
// `type_subtype` pair or a lower-cased model) and returns the key itself on
// a miss.
func (t *Translations) DeviceModel(locale, typeSubtype string) string {
	if v, ok := t.DeviceModels[locale][typeSubtype]; ok {
		return v
	}
	return typeSubtype
}

// DeviceModelLabel returns the description of a device model. It looks for
// the lower-cased full model (e.g. "hmip-swdo") and in the end for the
// lower-cased sub-model, the CCU's SUBTYPE (e.g. "swdo"). An empty string
// means no translation exists, so callers can keep the raw model.
//
// In between it tries the model without its vendor prefix (e.g. "HmIP-")
// and without trailing variant tags (e.g. "-2", "-B-2 R4M"), and at last
// the sub-model without them, because the table keys many devices by the
// bare family only (e.g. "trv", "psm", "smo").
func (t *Translations) DeviceModelLabel(locale, model, subModel string) string {
	if t == nil {
		return ""
	}
	table := t.DeviceModels[locale]
	if table == nil {
		return ""
	}
	// Stage 1: full lower-cased model.
	if model != "" {
		lo := strings.ToLower(model)
		if v, ok := table[lo]; ok {
			return v
		}
		// Stage 2: stripped vendor prefix (HmIP-, HmIPW-, HM-).
		if stripped, ok := stripVendorPrefix(lo); ok {
			if v, ok := table[stripped]; ok {
				return v
			}
			// Stage 3: stripped prefix + space-tail dropped (handles
			// e.g. "HmIP-eTRV-B-2 R4M" → first "etrv-b-2 r4m", then
			// the head before the space "etrv-b-2").
			head := stripped
			if i := strings.IndexByte(stripped, ' '); i > 0 {
				head = stripped[:i]
				if v, ok := table[head]; ok {
					return v
				}
			}
			// Stage 4: stripped prefix + iteratively drop trailing
			// "-X" tokens until we hit a key in the table. Handles
			// "etrv-b-2" → "etrv-b" → "etrv".
			parts := strings.Split(head, "-")
			for k := len(parts) - 1; k > 0; k-- {
				cand := strings.Join(parts[:k], "-")
				if v, ok := table[cand]; ok {
					return v
				}
			}
		}
	}
	// Stage 5: lower-cased SUBTYPE (CCU-supplied sub-model).
	if subModel != "" {
		lo := strings.ToLower(subModel)
		if v, ok := table[lo]; ok {
			return v
		}
		// Stage 6: SUBTYPE with trailing "-X" tokens dropped.
		// Handles SUBTYPE="TRV-B-2" → "trv-b" → "trv".
		parts := strings.Split(lo, "-")
		for k := len(parts) - 1; k > 0; k-- {
			cand := strings.Join(parts[:k], "-")
			if v, ok := table[cand]; ok {
				return v
			}
		}
	}
	return ""
}

// stripVendorPrefix drops a leading vendor / family prefix from model.
// Returns the stripped form and true on success, or "" and false when
// no known prefix matches. The model is expected to be lower-cased.
func stripVendorPrefix(model string) (string, bool) {
	for _, p := range vendorPrefixes {
		if strings.HasPrefix(model, p) {
			return model[len(p):], true
		}
	}
	return "", false
}

// vendorPrefixes lists the lower-cased vendor / family prefixes that
// precede a CCU TYPE for HomeMatic and HomeMatic IP devices. Order
// matters: longer prefixes must come before shorter ones so the longest
// match wins.
var vendorPrefixes = []string{"hmipw-", "hmip-", "hmw-", "hm-"}

// DeviceModelIcon returns the icon filename for a lowercase model key
// (e.g. "hmip-swdo"). Returns empty when none is known.
func (t *Translations) DeviceModelIcon(model string) string {
	if t == nil || model == "" {
		return ""
	}
	if v, ok := t.DeviceIcons[strings.ToLower(model)]; ok {
		return v
	}
	return ""
}

// ParameterLabel looks up the human-readable parameter name, in this
// order:
//
// 1. `<channel_type>|<parameter>` (both lower-cased)
// 2. bare `<parameter>`
// 3. if the parameter has a SHORT_/LONG_ prefix (LINK paramset),
// strip it and retry (1) + (2), then append a localised
// "(short)/(long)" suffix.
//
// Returns an empty string when nothing matches; callers decide
// whether to fall back to the raw parameter name.
func (t *Translations) ParameterLabel(locale, channelType, parameter string) string {
	label, _ := t.ParameterLabelOk(locale, channelType, parameter)
	return label
}

// ParameterLabelOk is the (label, found) variant of [ParameterLabel].
// The second return value distinguishes a missing entry ("", false)
// from an explicitly-empty translation ("", true).
//
// An explicitly-empty entry signals that the parameter is "primary"
// — north-bound adapters can use it to omit the entity name (so HA
// renders friendly_name + entity_id from the device name alone),
// the same effect HA-native integrations achieve via
// `_attr_translation_key` plus an HA-translation `"name": ""` entry.
func (t *Translations) ParameterLabelOk(locale, channelType, parameter string) (string, bool) {
	if t == nil || parameter == "" {
		return "", false
	}
	table := t.Parameters[locale]
	if table == nil {
		return "", false
	}
	param := strings.ToLower(parameter)
	ct := strings.ToLower(channelType)

	if ct != "" {
		if v, ok := table[ct+"|"+param]; ok {
			return v, true
		}
	}
	if v, ok := table[param]; ok {
		return v, true
	}
	// LINK-paramset SHORT_/LONG_ fallback.
	if base, ok := stripLinkPrefix(parameter); ok {
		baseLower := strings.ToLower(base)
		var (
			label string
			seen  bool
		)
		if ct != "" {
			if v, ok := table[ct+"|"+baseLower]; ok {
				label, seen = v, true
			}
		}
		if !seen {
			if v, ok := table[baseLower]; ok {
				label, seen = v, true
			}
		}
		if seen {
			if label == "" {
				// Stripped LINK base maps to an explicit empty: treat
				// the parameter as found-but-omitted; the LINK suffix
				// is purely decorative without a base label.
				return "", true
			}
			return label + " (" + linkPrefixSuffix(parameter, locale) + ")", true
		}
	}
	return "", false
}

// stripLinkPrefix reports the parameter without its SHORT_/LONG_
// prefix. The prefix matching is case-insensitive; the returned base
// preserves the original casing of the suffix.
func stripLinkPrefix(parameter string) (string, bool) {
	for _, p := range []string{"SHORT_", "LONG_", "short_", "long_"} {
		if strings.HasPrefix(parameter, p) {
			return parameter[len(p):], true
		}
	}
	return "", false
}

// linkPrefixSuffix returns the localised word that tells the short- from
// the long-press variant of a LINK parameter once the prefix is stripped.
func linkPrefixSuffix(parameter, locale string) string {
	lower := strings.ToLower(parameter)
	switch {
	case strings.HasPrefix(lower, "short_"):
		if locale == LocaleDE {
			return "kurz"
		}
		return "short"
	case strings.HasPrefix(lower, "long_"):
		if locale == LocaleDE {
			return "lang"
		}
		return "long"
	}
	return ""
}

// Parameter returns the translated parameter label; wraps
// [ParameterLabel] with an empty channel type and falls back to the
// raw parameter string on miss. No production code calls it.
func (t *Translations) Parameter(locale, parameter string) string {
	if v := t.ParameterLabel(locale, "", parameter); v != "" {
		return v
	}
	return parameter
}

// ParameterValue returns the translated label for a parameter-value
// combination (e.g. CONTROL_MODE=AUTO-MODE → "Auto-Modus"). The table's key is
// that of the WebUI's stringtable
// (../OpenCCU-Base/src/webui/www/config/stringtable_de.txt:3-9),
// lower-cased: `=` before the value, `|` after an optional channel type.
//
// Lookup order:
// 1. `<channel_type_lower>|<param_lower>=<value_lower>` — channel-specific
// 2. `<param_lower>=<value_lower>` — parameter-specific
// 3. Strip SHORT_/LONG_ prefix and retry (1)+(2)
// 4. Value-only index: shortest label for value_lower across all params
//
// Returns the raw value when no translation is found.
func (t *Translations) ParameterValue(locale, channelType, parameter, value string) string {
	if t == nil {
		return value
	}
	table := t.ParameterValues[locale]
	if table == nil {
		return value
	}
	paramL := strings.ToLower(parameter)
	valueL := strings.ToLower(value)
	ctL := strings.ToLower(channelType)

	// Stage 1 : channel-type + param + value.
	if ctL != "" {
		if v, ok := table[ctL+"|"+paramL+"="+valueL]; ok {
			return v
		}
	}
	// Stage 2: param + value.
	if v, ok := table[paramL+"="+valueL]; ok {
		return v
	}
	// Stage 3: LINK-paramset SHORT_/LONG_ prefix strip, then retry stages 1+2.
	if stripped, ok := stripLinkPrefix(parameter); ok {
		base := strings.ToLower(stripped)
		if ctL != "" {
			if v, ok := table[ctL+"|"+base+"="+valueL]; ok {
				return v
			}
		}
		if v, ok := table[base+"="+valueL]; ok {
			return v
		}
	}
	// Stage 4 : value-only fallback via the derived index.
	if v := t.valueIndexLookup(locale, valueL); v != "" {
		return v
	}
	return value
}

// ParameterValueSimple is [ParameterValue] without a channel type. No
// production code calls it.
func (t *Translations) ParameterValueSimple(locale, parameter, value string) string {
	return t.ParameterValue(locale, "", parameter, value)
}

// rebuildDerivedIndices re-derives everything computed from the
// ParameterValues tables: the value-only reverse index and the set of
// channel-typed parameters. Every writer of ParameterValues has to call
// it, otherwise the derivations keep serving the pre-write contents.
func (t *Translations) rebuildDerivedIndices() {
	if t == nil {
		return
	}
	t.valueIndices = buildValueIndices(t.ParameterValues)
	t.channelTypedParams = buildChannelTypedParams(t.ParameterValues)
}

// valueIndexLookup returns the shortest label for valueLower from the
// derived value-only index. Returns empty when no label is found.
// Thread-safety: the index is built at [translationsFromRaw] time and
// re-derived once more after the curated overlay has been merged; it is
// never written after the loader hands the table out.
func (t *Translations) valueIndexLookup(locale, valueLower string) string {
	if t.valueIndices == nil {
		return ""
	}
	if idx := t.valueIndices[locale]; idx != nil {
		return idx[valueLower]
	}
	return ""
}

// buildValueIndices constructs the value-only reverse index for every
// locale's parameter_values table. For each entry "param=value → label" the
// entry keyed only on "value" is kept when it is the shortest label seen for
// that value.
//
// Ties are broken by the label itself, not by iteration order, which in Go
// differs from one process start to the next: the value "off" carries both
// "Aus" and "aus" at three characters, so the enum label an operator sees —
// in the SPA, in a REST DTO, in an MQTT discovery payload — would change
// across restarts with nothing in the data having changed.
func buildValueIndices(parameterValues map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(parameterValues))
	for locale, table := range parameterValues {
		idx := make(map[string]string)
		for k, label := range table {
			_, val, found := strings.CutLast(k, "=")
			if !found {
				continue
			}
			existing, ok := idx[val]
			if !ok || len(label) < len(existing) || (len(label) == len(existing) && label < existing) {
				idx[val] = label
			}
		}
		out[locale] = idx
	}
	return out
}

// buildChannelTypedParams derives, per locale, the set of parameters the
// table keys by channel type at least once — every key of the form
// `<channel_type>|<parameter>=<value>` contributes its parameter.
//
// The set is the table telling us which parameters it considers
// channel-type-dependent. In the embedded archive (data release 2026.12.7)
// it holds 7 parameters that also carry unqualified index keys:
// channel_operation_mode, data_transmission_condition, level_status,
// msg_for_pos_a / _b / _c and voltage_status.
func buildChannelTypedParams(parameterValues map[string]map[string]string) map[string]map[string]struct{} {
	out := make(map[string]map[string]struct{}, len(parameterValues))
	for locale, table := range parameterValues {
		params := make(map[string]struct{})
		for k := range table {
			pipe := strings.IndexByte(k, '|')
			if pipe < 0 {
				continue
			}
			eq := strings.LastIndexByte(k, '=')
			if eq <= pipe {
				continue
			}
			params[k[pipe+1:eq]] = struct{}{}
		}
		out[locale] = params
	}
	return out
}

// ParameterValueByIndex resolves the label for the index-th entry of an
// ENUM's VALUE_LIST, for the entries the extract keys by position rather
// than by token (e.g. "acoustic_alarm_signal=0"). It reports whether an
// entry existed that may be attributed to this enum.
//
// "May be attributed" is deliberately narrow, and the narrowness is the
// whole point: an index is a position inside one specific enum, so a table
// entry only answers for it when the entry is known to describe that same
// enum.
//
//   - `<channel_type>|<parameter>=<index>` always qualifies — it names both.
//   - `<parameter>=<index>` qualifies only while the table never keys that
//     parameter by channel type. Once it does anywhere, the table is saying
//     the parameter's enum differs per channel type, and an entry naming no
//     channel type cannot be attributed to this one.
//   - the value-only reverse index never qualifies. It answers "the shortest
//     label any parameter carries for this VALUE", and an index is not a
//     value: the label it holds for "3" belongs to some other enum.
//
// The token lookup in [Translations.ParameterValue] keeps all four of its
// stages — a token is a value, so the value-only index is a legitimate last
// resort there.
func (t *Translations) ParameterValueByIndex(locale, channelType, parameter string, index int) (string, bool) {
	if t == nil || parameter == "" {
		return "", false
	}
	table := t.ParameterValues[locale]
	if table == nil {
		return "", false
	}
	paramL := strings.ToLower(parameter)
	idx := strconv.Itoa(index)
	if ctL := strings.ToLower(channelType); ctL != "" {
		if v, ok := table[ctL+"|"+paramL+"="+idx]; ok {
			return v, true
		}
		if stripped, ok := stripLinkPrefix(parameter); ok {
			if v, ok := table[ctL+"|"+strings.ToLower(stripped)+"="+idx]; ok {
				return v, true
			}
		}
	}
	if t.isChannelTypedParam(locale, paramL) {
		return "", false
	}
	if v, ok := table[paramL+"="+idx]; ok {
		return v, true
	}
	if stripped, ok := stripLinkPrefix(parameter); ok {
		base := strings.ToLower(stripped)
		if t.isChannelTypedParam(locale, base) {
			return "", false
		}
		if v, ok := table[base+"="+idx]; ok {
			return v, true
		}
	}
	return "", false
}

// isChannelTypedParam reports whether the table keys paramLower by channel
// type anywhere in this locale.
func (t *Translations) isChannelTypedParam(locale, paramLower string) bool {
	if t.channelTypedParams == nil {
		return false
	}
	_, ok := t.channelTypedParams[locale][paramLower]
	return ok
}

// ParameterHelpText returns the translated help text or the empty string when
// none is available.
func (t *Translations) ParameterHelpText(locale, parameter string) string {
	if t == nil || parameter == "" {
		return ""
	}
	table := t.ParameterHelp[locale]
	if table == nil {
		return ""
	}
	param := strings.ToLower(parameter)
	if v, ok := table[param]; ok {
		return v
	}
	if base, ok := stripLinkPrefix(parameter); ok {
		if v, ok := table[strings.ToLower(base)]; ok {
			return v
		}
	}
	return ""
}

// UILabel returns a translated UI string by key. Keys are
// case-insensitive; the extractor lower-cases them during indexing.
func (t *Translations) UILabel(locale, key string) string {
	if t == nil || key == "" {
		return key
	}
	if v, ok := t.UILabels[locale][strings.ToLower(key)]; ok {
		return v
	}
	return key
}

// DeviceIcon returns the icon file name for a `type subtype` key; the icon
// table separates the two with a space, where the model table has an
// underscore. No production code calls it; the device pipeline uses
// [Translations.DeviceModelIcon].
func (t *Translations) DeviceIcon(typeSubtype string) string {
	if v, ok := t.DeviceIcons[typeSubtype]; ok {
		return v
	}
	// Fall back to the TYPE-only prefix if a full key was supplied.
	if i := strings.IndexByte(typeSubtype, ' '); i > 0 {
		if v, ok := t.DeviceIcons[typeSubtype[:i]]; ok {
			return v
		}
	}
	return ""
}

// Locales returns the locales that carry any data. The daemon logs their
// number when it has loaded the archive.
func (t *Translations) Locales() []string {
	seen := make(map[string]struct{})
	for _, m := range []map[string]map[string]string{
		t.ChannelTypes, t.DeviceModels, t.Parameters,
		t.ParameterValues, t.ParameterHelp, t.UILabels,
	} {
		for l := range m {
			seen[l] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for l := range seen {
		out = append(out, l)
	}
	return out
}

// translationsFromRaw splits the flat locale-suffixed map shape
// used by the archive into the per-locale maps [Translations] expects.
// After parsing it builds the value-only index for stage-4 lookups
// in [ParameterValue].
func translationsFromRaw(raw map[string]map[string]string) *Translations {
	out := Empty()
	for key, table := range raw {
		switch {
		case key == "device_icons":
			out.DeviceIcons = table
		case strings.HasPrefix(key, "channel_types_"):
			out.ChannelTypes[localeSuffix(key)] = table
		case strings.HasPrefix(key, "device_models_"):
			out.DeviceModels[localeSuffix(key)] = table
		case strings.HasPrefix(key, "parameters_"):
			out.Parameters[localeSuffix(key)] = table
		case strings.HasPrefix(key, "parameter_values_"):
			out.ParameterValues[localeSuffix(key)] = table
		case strings.HasPrefix(key, "parameter_help_"):
			out.ParameterHelp[localeSuffix(key)] = table
		case strings.HasPrefix(key, "ui_labels_"):
			out.UILabels[localeSuffix(key)] = table
		}
	}
	// Build the value-only reverse index for stage-4 ParameterValue fallback.
	out.rebuildDerivedIndices()
	return out
}

// ResolveChannelType resolves the effective channel type for
// translation lookups. When isHmIP is true it appends "_HMIP" to the
// channel type and checks whether any per-locale translation key
// starts with "<CHANNEL_TYPE_HMIP>|". If a match is found the
// remapped name is returned; otherwise the original is returned
// unchanged.
//
// The WebUI's string tables hold such entries where a parameter means
// something else on an HmIP device than on its BidCoS counterpart
// (SHUTTER_CONTACT and SHUTTER_CONTACT_HMIP).
//
// Only the parameters table is checked. parameter_values has _HMIP keys of
// its own; a channel type that appears there alone is not remapped. No
// production code calls this function.
func (t *Translations) ResolveChannelType(channelType string, isHmIP bool) string {
	if !isHmIP || channelType == "" || t == nil {
		return channelType
	}
	candidate := strings.ToUpper(channelType) + "_HMIP"
	prefix := strings.ToLower(candidate) + "|"
	for _, table := range t.Parameters {
		for key := range table {
			if strings.HasPrefix(key, prefix) {
				return candidate
			}
		}
	}
	return channelType
}

// ProfileLabel resolves a localized profile name from a ProfileStore
// entry. It is a convenience wrapper around [ProfileStore.ResolvedProfile]
// that returns only the Name string: the store's generic label
// when the profile has no name, and an empty string when there is no such
// profile. No production code calls it.
func (t *Translations) ProfileLabel(store *ProfileStore, receiverType string, id int, locale string) string {
	if store == nil {
		return ""
	}
	rp, ok := store.ResolvedProfile(receiverType, id, locale)
	if !ok {
		return ""
	}
	return rp.Name
}

func localeSuffix(key string) string {
	if before, after, found := strings.CutLast(key, "_"); found && before != "" {
		return after
	}
	return key
}
