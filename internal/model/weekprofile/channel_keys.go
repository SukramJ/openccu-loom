// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from OpenCCU-Base (src/webui), Apache-2.0.

package weekprofile

import (
	"fmt"
	"sort"
	"strings"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TypedChannel is one channel of a device as the CCU's weekly-program
// editor sees it: its number and its CHANNEL_TYPE.
type TypedChannel struct {
	No   int
	Type string
}

// scheduleRelevantChannelTypeTokens are the CHANNEL_TYPE substrings the
// CCU's weekly-program editor accepts into a device's schedule-relevant
// channel list. Both firmware editors carry the same set:
// ../OpenCCU-Base/src/webui/www_source/ise/js/iseHmIPWeeklyProgram.js:517-555
// (getRelevantChannels) and
// ../OpenCCU-Base/src/webui/www/config/easymodes/js/HmIPWeeklyProgram.js:200-236
// (getWPVirtualChannels); the first also lists UNIVERSAL_LIGHT_RECEIVER,
// which the second reaches through a per-device override.
var scheduleRelevantChannelTypeTokens = []string{
	"_VIRTUAL_RECEIVER",
	"ACCESS_RECEIVER",
	"ACCESS_TRANSCEIVER",
	"DOOR_LOCK_STATE_TRANSMITTER",
	"OPTICAL_SIGNAL_RECEIVER",
	"UNIVERSAL_LIGHT_RECEIVER",
	"PERMISSION_TRANSCEIVER",
	"SWITCH_TRANSCEIVER",
	"AUTO_RELOCK_TRANSCEIVER",
	"DOOR_LOCK_TRANSCEIVER",
}

// TargetBitOrder returns, for every schedule-relevant channel of a device,
// the bit the CCU addresses it with in `<n>_WP_TARGET_CHANNELS` and in
// WEEK_PROGRAM_CHANNEL_LOCKS (the two share one assignment, see
// iseHmIPWeeklyProgram.js:357 rendering the lock table over the same list).
// The map is keyed by channel number.
//
// The rule is the firmware's own, read from its weekly-program editor
// rather than from any device: the bit is the channel's POSITION in the
// device's schedule-relevant channel list, taken in channel order —
//
//   - HmIPWeeklyProgram.js:2899 (expert view) and :2926 give the checkbox at
//     position n the value 2^n, over getWPVirtualChannels (:200-236);
//   - iseHmIPWeeklyProgram.js:357 does the same over getRelevantChannels
//     (:517-555);
//   - the read-back at HmIPWeeklyProgram.js:360-366 tests the bit at the
//     position in the same list.
//
// The list is every channel whose CHANNEL_TYPE carries one of
// [scheduleRelevantChannelTypeTokens], ascending by channel number, except
// for the families both editors list by hand ([editorTargetChannels]): there
// the hand-written list is the list, and it is not the derivation — the glass
// wall devices add the BACKLIGHTING_RECEIVER no token matches, HmIP-SMO230
// leaves out its STATE_RESET_VIRTUAL_RECEIVER, HmIP-WKP takes every second
// ACCESS_TRANSCEIVER. A set bit in WEEK_PROGRAM_CHANNEL_LOCKS means LOCKED
// (schedule disabled) — [ParseChannelLocks] carries the inversion.
//
// Two families are not positional, and the editor says so:
//
//   - HmIP-DRG-DALI: the bit is the channel number minus one
//     (HmIPWeeklyProgram.js:2918, iseHmIPWeeklyProgram.js:351) — its list is
//     sparse (the DALI channels 33..48 follow the physical ones, :459-472),
//     so a position would not survive a device with fewer lamps. The
//     device-page editor folds HmIP-LSC into the same branch (:292-295).
//   - HmIP-FWI: positions 0..7 (the eight access-control channels) take bits
//     3..10 and positions 8..10 (the three switch receivers) take bits 0..2
//     — the value table at HmIPWeeklyProgram.js:2893 and the index remap at
//     iseHmIPWeeklyProgram.js:327-345.
//
// "Channel number minus one" was applied to every device here once, and
// was wrong for every ordinary one: an HmIP-BSL slot aimed at channel 4
// set bit 3, which is channel 8 — a signal-LED receiver — and the CCU's
// own editor showed the mistake as a different checkbox. The rule the
// firmware applies is not derivable from a channel number; it needs the
// list, so callers hand the device's channels in and take the map out.
func TargetBitOrder(model string, channels []TypedChannel) map[int]uint {
	if listed := editorTargetChannels(model); listed != nil {
		carried := make(map[int]bool, len(channels))
		for _, ch := range channels {
			carried[ch.No] = true
		}
		out := make(map[int]uint, len(listed))
		for index, no := range listed {
			if carried[no] {
				out[no] = uint(index) //nolint:gosec // slice index
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	relevant := make([]TypedChannel, 0, len(channels))
	for _, ch := range channels {
		if ch.No < 1 || !isScheduleRelevantChannelType(ch.Type) {
			continue
		}
		relevant = append(relevant, ch)
	}
	if len(relevant) == 0 {
		return nil
	}
	sort.Slice(relevant, func(i, j int) bool { return relevant[i].No < relevant[j].No })

	out := make(map[int]uint, len(relevant))
	switch {
	case isDALIUniversalLightModel(model):
		for _, ch := range relevant {
			out[ch.No] = uint(ch.No - 1) //nolint:gosec // ch.No >= 1 by the filter above
		}
	case model == "HmIP-FWI":
		for index, ch := range relevant {
			if index <= 7 {
				out[ch.No] = uint(index + 3) //nolint:gosec // 3..10
			} else {
				out[ch.No] = uint(index - 8) //nolint:gosec // index >= 8 here
			}
		}
	default:
		for index, ch := range relevant {
			out[ch.No] = uint(index) //nolint:gosec // slice index
		}
	}
	return out
}

func isScheduleRelevantChannelType(channelType string) bool {
	for _, token := range scheduleRelevantChannelTypeTokens {
		if strings.Contains(channelType, token) {
			return true
		}
	}
	return false
}

// editorTargetChannels returns the target-channel list both weekly-program
// editors write out by hand for a model, or nil where they derive it. The bit
// is the position in this list, as for a derived one
// (HmIPWeeklyProgram.js:2899 and :2926, iseHmIPWeeklyProgram.js:357).
//
// The lists, the same in the device-page editor
// (../OpenCCU-Base/src/webui/www/config/easymodes/js/HmIPWeeklyProgram.js:405-430) and
// in the WebUI editor (../OpenCCU-Base/src/webui/www_source/ise/js/iseHmIPWeeklyProgram.js:56-87):
//
//   - HmIP-WKP [1,3,5,...,15], HmIP-MOD-WD-VK [2] and the four HmIP(W)-SMO230
//     models [10,11,12] match the model exactly (_isDeviceType, :547).
//   - HmIP-WGS [7,9,10,11], HmIPW-WGS [6], HmIP-WGT [2,4,5,6] and HmIPW-WGT [2]
//     match as a substring (deviceType.id.includes), so HmIP-WGT also covers
//     HmIP-WGTC and the -A variants.
//
// These are the expert lists. The simplified view of the WebUI editor shows a
// shorter list ([7,9] for HmIP-WGS, [2,4] for HmIP-WGT) and computes its bits
// as if every list held triples of one actor (:358-364), which
// contradicts the expert view for these families; the expert view agrees with
// the device-page editor and with the read-back, so it is the one taken.
//
// HmIP-BSL is left to the derivation: its list depends on the firmware major
// version (:48-54), which this function is not given, and for firmware 2 and
// later the derivation yields the editor's list. In the operating mode
// modeBWTH an HmIP-WGT addresses channel 2 only (:76-83); the bit of channel 2
// is 0 in both modes, the switch receivers are simply no targets there.
// HmIP-RGBW is left to the derivation too: the editors shorten its list to
// the channels the operating mode uses (HmIPWeeklyProgram.js:433-451), always
// a run from channel 1, so a channel keeps its position.
func editorTargetChannels(model string) []int {
	switch model {
	case "HmIP-WKP":
		return []int{1, 3, 5, 7, 9, 11, 13, 15}
	case "HmIP-MOD-WD-VK":
		return []int{2}
	case "HmIP-SMO230", "HmIP-SMO230-A", "HmIPW-SMO230", "HmIPW-SMO230-A":
		return []int{10, 11, 12}
	}
	switch {
	case strings.Contains(model, "HmIP-WGS"):
		return []int{7, 9, 10, 11}
	case strings.Contains(model, "HmIPW-WGS"):
		return []int{6}
	case strings.Contains(model, "HmIP-WGT"):
		return []int{2, 4, 5, 6}
	case strings.Contains(model, "HmIPW-WGT"):
		return []int{2}
	}
	return nil
}

func isDALIUniversalLightModel(model string) bool {
	return model == "HmIP-DRG-DALI" || model == "HmIP-LSC"
}

// ParseChannelLocks decodes the WEEK_PROGRAM_CHANNEL_LOCKS mask into a
// per-key enabled/disabled map. Only keys carried by `known` — each with
// the bit [TargetBitOrder] assigned its channel — are populated.
//
// Inverted bit logic: a SET bit means LOCKED (returned as `false`);
// a CLEAR bit means ENABLED (returned as `true`).
func ParseChannelLocks(locksValue uint64, known TargetChannelBits) map[string]bool {
	out := make(map[string]bool, len(known))
	for key, bit := range known {
		out[key] = locksValue&(1<<bit) == 0
	}
	return out
}

// scheduleKeyPrefix is the constant middle segment of the MASTER paramset
// schedule-group keys (e.g. "01_WP_CONDITION" → prefix "WP_").
const scheduleKeyPrefix = "_WP_"

// ExtractSupportedScheduleFields scans a MASTER paramset description map
// (keys are CCU parameter names) and returns the set of schedule fields the
// device advertises.
//
// CCU devices expose schedule group parameters in the MASTER paramset under
// keys matching the pattern `\d+_WP_<FIELDNAME>` (e.g. `01_WP_CONDITION`,
// `01_WP_LEVEL`). This function extracts every unique FIELDNAME that matches
// a known [hmenum.ScheduleField] value and returns them as a slice.
// Unknown field names and keys that do not match the pattern are silently
// skipped.
//
// The returned slice is sorted for determinism.
func ExtractSupportedScheduleFields(masterParamset map[string]struct{}) []hmenum.ScheduleField {
	seen := make(map[hmenum.ScheduleField]struct{})
	for key := range masterParamset {
		// Fast path: key must contain "_WP_".
		before, after, ok := strings.Cut(key, scheduleKeyPrefix)
		if !ok {
			continue
		}
		// Everything before "_WP_" must be all digits.
		prefix := before
		if !allDigits(prefix) || prefix == "" {
			continue
		}
		fieldName := after
		if fieldName == "" {
			continue
		}
		sf := hmenum.ScheduleField(fieldName)
		switch sf {
		case hmenum.ScheduleFieldAstroOffset,
			hmenum.ScheduleFieldAstroType,
			hmenum.ScheduleFieldCondition,
			hmenum.ScheduleFieldDurationBase,
			hmenum.ScheduleFieldDurationFactor,
			hmenum.ScheduleFieldFixedHour,
			hmenum.ScheduleFieldFixedMinute,
			hmenum.ScheduleFieldLevel,
			hmenum.ScheduleFieldLevel2,
			hmenum.ScheduleFieldRampTimeBase,
			hmenum.ScheduleFieldRampTimeFactor,
			hmenum.ScheduleFieldTargetChannels,
			hmenum.ScheduleFieldWeekday,
			hmenum.ScheduleFieldColorType,
			hmenum.ScheduleFieldColorValue,
			hmenum.ScheduleFieldOutputBehaviour:
			seen[sf] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]hmenum.ScheduleField, 0, len(seen))
	for sf := range seen {
		out = append(out, sf)
	}
	// Sort for determinism.
	sortScheduleFields(out)
	return out
}

// allDigits reports whether s consists entirely of ASCII digit characters.
func allDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// sortScheduleFields sorts a slice of ScheduleField values in-place.
func sortScheduleFields(fields []hmenum.ScheduleField) {
	// Simple insertion sort — the slice holds at most one entry per
	// [hmenum.ScheduleField].
	for i := 1; i < len(fields); i++ {
		key := fields[i]
		j := i - 1
		for j >= 0 && string(fields[j]) > string(key) {
			fields[j+1] = fields[j]
			j--
		}
		fields[j+1] = key
	}
}

// FilterRawScheduleByFields removes from raw all keys whose schedule
// field suffix is not present in supported. Keys that do not match the
// "NN_WP_FIELD" pattern are kept unchanged.
//
// When supported is nil or empty the raw map is returned unmodified
// because an absent description is not a reason to strip valid data.
//
// Call this before writing a simple-schedule paramset: a device like
// HmIP-DLD advertises only a subset of the WP_* fields. According to the
// reference implementation the CCU drops a whole write that names a field
// the device lacks, without an error, and CONFIG_PENDING stays set; that
// failure has not been measured here.
func FilterRawScheduleByFields(raw map[string]any, supported []hmenum.ScheduleField) map[string]any {
	if len(supported) == 0 || len(raw) == 0 {
		return raw
	}
	// Build a fast-lookup set.
	ok := make(map[hmenum.ScheduleField]struct{}, len(supported))
	for _, f := range supported {
		ok[f] = struct{}{}
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		_, after, ok0 := strings.Cut(k, scheduleKeyPrefix)
		if !ok0 {
			// Non-WP key — keep as-is.
			out[k] = v
			continue
		}
		// Always keep the WEEKDAY and TARGET_CHANNELS deactivation
		// sentinel values so deleted slots are cleared on the CCU.
		fieldName := after
		sf := hmenum.ScheduleField(fieldName)
		if _, supported := ok[sf]; supported ||
			sf == hmenum.ScheduleFieldWeekday ||
			sf == hmenum.ScheduleFieldTargetChannels {
			out[k] = v
		}
	}
	return out
}

// BuildCombinedParameterValue renders the COMBINED_PARAMETER write
// payload for a single-channel toggle in the
// `WPTCLS=<bitmask>,WPTCL=<mode>` format where mode=0 (MANU, disable)
// or mode=2 (AUTO, enable).
//
// The CCU processes WPTCLS first (which channels to affect), then
// WPTCL (what mode to set them to) — both in a single atomic setValue.
//
// Why the mode is binary although the parameter is a three-value ENUM.
// WEEK_PROGRAM_TARGET_CHANNEL_LOCK declares
// ["MANU_MODE", "AUTO_MODE_WITH_RESET", "AUTO_MODE_WITHOUT_RESET"] on every
// device that carries it, so index 1 is inside the declared range. It is
// skipped deliberately: the CCU's own weekly-program editor does not offer
// it (the option is commented out, iseHmIPWeeklyProgram.js:432), and the
// WebUI's label for it says that the reset has no function
// (stringTableWeekProgramTargetChannelLockAutoReset in
// ../OpenCCU-Base/src/webui/www/webui/js/lang/en/translate.lang.stringtable.js:1237).
// That makes index 1 a variant of index 2 without an effect of its own
// rather than a third behaviour an operator could choose between.
//
// The format is the one the CCU's program editor stores: its dialog for a
// week-program channel builds the string from the selected channels and the
// index of the mode (iseHmIPWeeklyProgram.js:634-637) and writes it into the
// program's COMBINED_PARAMETER value
// (../OpenCCU-Base/src/webui/rega/www/pages/tabs/admin/views/programs.htm:697-706).
// The device page writes the same choice another way: a VALUES putParamset
// with the mode's name in WEEK_PROGRAM_TARGET_CHANNEL_LOCK and the channels in
// WEEK_PROGRAM_TARGET_CHANNEL_LOCKS (iseHmIPWeeklyProgram.js:198-206). On two
// real devices WPTCL=0 selected MANU and WPTCL=2 selected AUTO.
//
// The mask is a decimal number of up to 48 bits on HmIP-DRG-DALI, whose editor
// row sums 2^(channel-1) into the same string (iseHmIPWeeklyProgram.js:347).
func BuildCombinedParameterValue(bitmask uint64, enabled bool) string {
	mode := 0
	if enabled {
		mode = 2
	}
	return fmt.Sprintf("WPTCLS=%d,WPTCL=%d", bitmask, mode)
}
