// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
)

// The labeler the daemon wires into the event bridge
// (cmd/openccu-loom/daemon.go) must carry the value-label half, or the
// discovery builder silently falls back to raw enum tokens — the defect
// this interface exists to fix, in a form no test would notice.
var _ mqtt.ValueListLabeler = (*MqttParameterLabelAdapter)(nil)

// ValueListLabel resolves the display label for one VALUE_LIST entry of an
// ENUM parameter. The UI schema calls it directly; the event bridge and the
// MQTT sink reach it through [MqttParameterLabelAdapter].
//
// The chain, in order:
//
//  1. the OCCU translation for the value via
//     [ccudata.Translations.ParameterValue]:
//     `<channel-type>|<parameter>=<value>`, then `<parameter>=<value>`, then
//     both again without a SHORT_/LONG_ prefix of the parameter, then the
//     value-only index;
//  2. the index-keyed translation (easymode TCL stores `parameter=N` when
//     the VALUE_LIST strings are not available at extraction time), but only
//     where the entry can be attributed to this very enum, which
//     [ccudata.Translations.ParameterValueByIndex] decides;
//  3. humanisation of the raw token ("HIGH_PRIORITY" → "High Priority"), so
//     the result is always presentable.
//
// It never returns the empty string for a non-empty value, so a caller uses
// the result directly instead of deriving a fallback of its own.
func ValueListLabel(
	t *ccudata.Translations, locale, channelType, parameter, value string, index int,
) string {
	if value == "" {
		return ""
	}
	if t != nil {
		if got := t.ParameterValue(locale, channelType, parameter, value); got != value {
			return got
		}
		// The index retry may not walk the same stages the token lookup
		// does. An index is a position inside one enum, so an entry that
		// does not describe that enum answers a different question: the
		// HmIP-DLP's door-lock modes rendered as [Inaktiv Aktiv Ein RGB],
		// the first two from another device's CHANNEL_OPERATION_MODE and
		// the last two from the value-only index, which knows nothing but
		// the digit. ParameterValueByIndex carries that reasoning.
		if got, ok := t.ParameterValueByIndex(locale, channelType, parameter, index); ok {
			return got
		}
	}
	return humanizeRaw(value)
}

// ValueListLabels maps a whole VALUE_LIST onto its labels, index-aligned
// with the input.
func ValueListLabels(
	t *ccudata.Translations, locale, channelType, parameter string, values []string,
) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = ValueListLabel(t, locale, channelType, parameter, v, i)
	}
	return out
}

// ValueListLabels implements the value-label half of the translation port
// for consumers that hold a [*ParameterLabelAdapter] (the MQTT event
// bridge reaches it through this method). A nil adapter or a nil
// translation archive still yields humanised tokens rather than nothing.
func (a *ParameterLabelAdapter) ValueListLabels(channelType, parameter string, values []string) []string {
	if a == nil {
		return ValueListLabels(nil, "", channelType, parameter, values)
	}
	return ValueListLabels(a.translations, a.locale, channelType, parameter, values)
}

// ValueListLabels implements `mqtt.ValueListLabeler` so the discovery
// builder receives localised enum options.
func (a *MqttParameterLabelAdapter) ValueListLabels(channelType, parameter string, values []string) []string {
	if a == nil || a.inner == nil {
		return ValueListLabels(nil, "", channelType, parameter, values)
	}
	return a.inner.ValueListLabels(channelType, parameter, values)
}
