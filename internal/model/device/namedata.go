// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package device

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
)

// BuildDataPointName resolves the name quadruple of a data point from its
// channel, its parameter and the parameter's translation.
//
//  1. The channel base name is the operator-assigned channel name. The CCU's
//     automatic default "<model> <address>" does not count as one; it yields
//     "<device name>:<channel no>".
//  2. The parameter name defaults to the title-cased parameter
//     (RSSI_DEVICE → "Rssi Device").
//  3. A " chN" postfix keeps two STATE entities of a 2-channel switch
//     apart. It is added when the parameter exists on several channels of the
//     device, the channel is not channel 0, and the channel name does not
//     identify the channel — because it ends in ":N", or because another
//     channel with the same parameter resolves to the same name. A unique
//     operator-assigned name needs no postfix.
//  4. A ":N" suffix is dropped from the channel name; the device prefix that
//     remains is stripped when the name is composed.
//
// `parameterTranslation` — typically the OCCU label produced by
// the channeltype-aware lookup chain — is carried unchanged into
// [naming.NameData.TranslatedParameterName] (with the same `" chN"`
// postfix appended). Pass an empty string when no translation
// exists; consumers will then fall back to the title-cased form.
//
// The returned value is the canonical [naming.NameData] consumed by
// every north-bound adapter. The DP construction pipeline calls this
// function once and caches the result on the data point itself
// (datapoint.BaseDataPointFields.SetNameData).
func BuildDataPointName(channel *Channel, parameter, parameterTranslation string) naming.NameData {
	if channel == nil {
		return naming.EmptyNameData
	}
	deviceName := ""
	model := ""
	if channel.device != nil {
		deviceName = channel.device.Name()
		model = channel.device.Model
	}
	channelName := baseChannelName(channel, model, deviceName)
	if channelName == "" {
		return naming.EmptyNameData
	}

	pName := naming.TitleCaseParameter(parameter)
	cName := stripChannelAddressSuffix(channelName)
	nameHasChannelNo := cName != channelName

	postfix := ""
	if channel.Number != 0 && channel.IsParameterInMultipleChannels(parameter) &&
		(nameHasChannelNo || isChannelNameAmbiguous(channel, parameter, channelName, model, deviceName)) {
		postfix = fmt.Sprintf(" ch%d", channel.Number)
	}

	return naming.NameData{
		DeviceName:     deviceName,
		ChannelName:    cName,
		ParameterName:  strings.TrimSpace(pName + postfix),
		ChannelPostfix: strings.TrimSpace(postfix),
	}.WithTranslatedParameter(parameterTranslation)
}

// BuildCustomDataPointName resolves the name quadruple for a channel's
// custom data point. It is the custom-DP sibling of
// [BuildDataPointName]:
//
//  1. A channel whose name carries the `:N` suffix (device-derived or
//     `<name>:<no>` scheme) and that is the device's only primary of
//     its kind — or whose custom DP opts out of multi-channel naming —
//     renders the optional postfix alone (button locks). With an empty
//     postfix the name collapses to the device name.
//  2. Any other `:N`-suffixed channel carries the channel-group marker
//     `ch<no>` (primary) / `vch<no>` (secondary); the digits follow
//     the name suffix, not the channel number.
//  3. A custom channel name without the `:N` shape is used verbatim.
//
// `postfix` is the raw wire postfix (e.g. "BUTTON_LOCK", title-cased
// here); `postfixTranslation` its locale label — empty when none
// exists.
func BuildCustomDataPointName(channel *Channel, postfix, postfixTranslation string) naming.NameData {
	if channel == nil {
		return naming.EmptyNameData
	}
	deviceName := ""
	model := ""
	if channel.device != nil {
		deviceName = channel.device.Name()
		model = channel.device.Model
	}
	channelName := baseChannelName(channel, model, deviceName)
	if channelName == "" {
		return naming.EmptyNameData
	}
	cName := stripChannelAddressSuffix(channelName)
	if cName == channelName {
		return naming.NameData{DeviceName: deviceName, ChannelName: channelName}
	}
	// The single-primary collapse only applies ON the primary channel:
	// HasSinglePrimaryCustomDP counts primaries and therefore returns
	// true even when invoked from a secondary, so the channel's own role is
	// checked as well.
	isOnlyPrimary := channel.IsCustomDPPrimaryChannel() && channel.HasSinglePrimaryCustomDP()
	if isOnlyPrimary || channel.IgnoreMultipleChannelsForName() {
		return naming.NameData{
			DeviceName:              deviceName,
			ChannelName:             cName,
			ParameterName:           naming.TitleCaseParameter(postfix),
			TranslatedParameterName: postfixTranslation,
		}
	}
	marker := "vch"
	if channel.IsCustomDPPrimaryChannel() {
		marker = "ch"
	}
	pName := marker + channelName[len(cName)+1:]
	return naming.NameData{
		DeviceName:    deviceName,
		ChannelName:   cName,
		ParameterName: pName,
	}
}

// CustomDPDisplayName is the entity name a north-bound adapter should
// publish for this channel's custom data point: the model's own
// [BuildCustomDataPointName] with no parameter postfix, composed and
// stripped of the device prefix the adapter re-adds itself.
//
// It exists so an adapter asks rather than re-derives: an operator-assigned
// channel name has to win over the `ch<N>` marker on every plane, MQTT as
// well as REST and the SPA.
func (c *Channel) CustomDPDisplayName() string {
	return BuildCustomDataPointName(c, "", "").Name()
}

// ParameterTranslator resolves a locale-aware parameter label. The
// (label, found) result distinguishes "no entry" from an explicit-empty
// translation — the "primary parameter" marker in the embedded
// translation_custom catalogue.
type ParameterTranslator interface {
	ChannelTypedParameterLabelOk(channelType, parameter string) (string, bool)
}

// TranslatedDataPointLabel resolves the locale-aware entity label for a
// (channel, parameter) and whether the label is omitted (the parameter
// is flagged "primary" → consumers collapse the entity name to the
// device name alone).
//
// It looks up the channel-typed translation, treats an explicit-empty
// translation as the primary marker, and folds the translation into the
// channel-aware name via [BuildDataPointName]. The REST handlers feed the
// returned label and flag into [naming.EntityDisplayName], the function the
// MQTT discovery builder and the Matter name resolver use too.
func TranslatedDataPointLabel(
	channel *Channel, parameter, channelType string, labels ParameterTranslator,
) (label string, labelOmitted bool) {
	nd, labelOmitted := TranslatedDataPointNameData(channel, parameter, channelType, labels)
	return nd.TranslatedName(), labelOmitted
}

// TranslatedDataPointNameData is the [TranslatedDataPointLabel] variant
// that exposes the full [naming.NameData] instead of the composed
// label. The REST data-point summary uses it to also ship the
// channel-level collapsed name ([naming.NameData.CollapsedName]) when
// the label is omitted, so REST consumers never re-compose entity
// names client-side.
func TranslatedDataPointNameData(
	channel *Channel, parameter, channelType string, labels ParameterTranslator,
) (nd naming.NameData, labelOmitted bool) {
	translation, labelOmitted := TranslatedParameterLabel(parameter, channelType, labels)
	return BuildDataPointName(channel, parameter, translation), labelOmitted
}

// TranslatedParameterLabel is the channel-independent core of
// [TranslatedDataPointLabel]: it resolves the locale-aware translation
// for a (channelType, parameter) pair and whether the label is omitted
// (the explicit-empty "primary parameter" marker in the embedded
// translation_custom catalogue).
//
// Consumers that compose the device / channel context themselves — the
// Matter endpoint assembler builds its NodeLabel from device-name +
// channel-name and only needs the parameter-level portion as a suffix —
// call this directly and feed the result into
// [naming.EntityDisplayName], so the per-parameter display name stays
// identical across MQTT, REST, and Matter.
func TranslatedParameterLabel(
	parameter, channelType string, labels ParameterTranslator,
) (translation string, labelOmitted bool) {
	if labels == nil {
		return "", false
	}
	translation, translated := labels.ChannelTypedParameterLabelOk(channelType, parameter)
	return translation, translated && translation == ""
}

// isChannelNameAmbiguous reports whether another channel of the same
// device provides the given parameter AND resolves to the same channel
// name — i.e. the name alone cannot identify the channel and the `" chN"`
// postfix is required.
func isChannelNameAmbiguous(channel *Channel, parameter, channelName, model, deviceName string) bool {
	if channel.device == nil {
		return false
	}
	for _, sibling := range channel.device.Channels() {
		if sibling.Address == channel.Address {
			continue
		}
		if sibling.HasParameter(parameter) &&
			baseChannelName(sibling, model, deviceName) == channelName {
			return true
		}
	}
	return false
}

// baseChannelName returns the operator-assigned channel name when it is a
// real label, otherwise the synthetic "<device name>:<channel no>" form.
func baseChannelName(channel *Channel, model, deviceName string) string {
	if name := channel.Name(); name != "" && !isDefaultChannelName(name, model, channel.Address) {
		return name
	}
	if deviceName == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d", deviceName, channel.Number)
}

// isDefaultChannelName reports whether name is the one the CCU generated,
// "<model> <channel address>". The CCU keeps the name it generated when the
// device was paired, and the model it reports can carry a suffix that name
// does not have ("HmIP-eTRV-2" in the name, "HmIP-eTRV-2 I9F" as the model),
// so the model without trailing words counts as well.
func isDefaultChannelName(name, model, address string) bool {
	if model == "" {
		return name == address
	}
	namedModel, found := strings.CutSuffix(name, " "+address)
	return found && namedModel != "" && strings.HasPrefix(model+" ", namedModel+" ")
}

// stripChannelAddressSuffix removes a trailing `:N` channel-number
// suffix (where N parses as an integer).
func stripChannelAddressSuffix(channelName string) string {
	base, suffix, found := strings.CutLast(channelName, ":")
	if !found || base == "" {
		return channelName
	}
	if _, err := strconv.Atoi(suffix); err != nil {
		return channelName
	}
	return base
}
