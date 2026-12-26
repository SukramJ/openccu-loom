// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

// This file keeps the week-program slots out of the parameter surface and
// puts one entity in their place. A thermostat declares 182 slot keys per
// profile, up to 1092 with six profiles; [isWeekProfileSlotParameter] drops
// them during MASTER paramset hydration, so REST, WS, MQTT and the UI never
// see them one by one. The schedule surfaces as a single
// [weekprofile.ProfileDataPoint] on the channel that carries it, which the
// attach helpers below install, refine and move to the canonical channel.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/model/weekprofile"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// parseFloat decodes a JSON-RawMessage as a float64. Returns ok=false
// for empty / null / non-numeric payloads. Used to extract MIN / MAX
// from [hmproto.ParameterData] descriptors.
func parseFloat(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return 0, false
	}
	return f, true
}

// attachWeekProfileToChannel installs a [weekprofile.ProfileDataPoint] on ch
// when none is attached yet. The MASTER paramset hydration calls it for each
// P*_* slot parameter; every call after the first is a no-op.
//
// The descriptor starts with defaults (ScheduleType=Climate, ProfileCount=6,
// MinTemp/MaxTemp=0). [DevicePipeline.refineAttachedWeekProfiles] replaces
// the count and the temperature bounds once the device is hydrated.
func attachWeekProfileToChannel(ch *device.Channel, centralName string) {
	if ch == nil || ch.HasWeekProfile() {
		return
	}
	wp := weekprofile.NewProfileDataPoint(weekprofile.ProfileDataPointConfig{
		CentralName:    centralName,
		ChannelAddress: ch.Address,
		ScheduleType:   weekprofile.ScheduleTypeClimate,
		// 6 == max profiles per device (P1..P6); the actual cap may be lower
		// (RF thermostats expose only P1..P3) and is set by
		// [DevicePipeline.refineAttachedWeekProfiles] once the ACTIVE_PROFILE
		// / WEEK_PROGRAM_POINTER descriptor has been hydrated.
		ProfileCount: 6,
	})
	// Override the constructor's NoCreate default: a pipeline-attached
	// week profile is the canonical schedule entity for the channel
	// and should surface on REST + MQTT-Discovery + UI. Test fixtures
	// that build a DP via NewProfileDataPoint directly keep the
	// NoCreate default — only the pipeline path opts in here.
	wp.SetForcedUsage(hmenum.DataPointUsageDataPoint)
	ch.AttachWeekProfile(wp)
}

// attachNonClimateWeekProfileToDevice scans dev for a non-climate
// schedule channel (one carrying WEEK_PROGRAM_CHANNEL_LOCKS) and
// installs a ScheduleType=Default ProfileDataPoint plus the
// per-channel ScheduleChannelSwitches.
//
// Idempotent: re-running on a device that already carries
// ScheduleChannelSwitches replaces them in place. No-op when no
// schedule channel is detected.
//
// Writes go through [scheduleWriteForwarder] to the writer the pipeline has
// installed on the schedule channel.
func attachNonClimateWeekProfileToDevice(dev *device.Device, centralName string) {
	if dev == nil {
		return
	}
	scheduleCh := findScheduleChannel(dev)
	if scheduleCh == nil {
		return
	}
	// A climate week profile elsewhere on the device is a second, separate
	// schedule (HmIP-WGT: heating on channel 8, switching on channel 7) and
	// does not stop this one. Only a climate profile on the schedule channel
	// itself would be overwritten, so that one is left alone.
	if wp := scheduleCh.WeekProfile(); wp != nil && wp.ScheduleType() == weekprofile.ScheduleTypeClimate {
		return
	}
	// Suppress the redundant target-lock wire DPs on the schedule channel
	// in every case, even when no CDP-backed target map can be derived
	// below (e.g. HmIP-MIO16-PCB, which carries no custom DPs), so they
	// surface as entities on no device.
	suppressRedundantScheduleDPs(scheduleCh)
	targets := deriveTargetChannels(dev)
	if len(targets) == 0 {
		return
	}
	wp := scheduleCh.WeekProfile()
	if wp == nil {
		wp = weekprofile.NewProfileDataPoint(weekprofile.ProfileDataPointConfig{
			CentralName:    centralName,
			ChannelAddress: scheduleCh.Address,
			ScheduleType:   weekprofile.ScheduleTypeDefault,
			ProfileCount:   1,
		})
		wp.SetForcedUsage(hmenum.DataPointUsageDataPoint)
		scheduleCh.AttachWeekProfile(wp)
	}
	wp.SetAvailableTargetChannels(targets)
	wp.AttachWriter(&scheduleWriteForwarder{ch: scheduleCh}, scheduleCh.Address)
	// Wire MASTER-paramset Load/Save so the Zeitplan sensor can surface
	// the actual schedule entries decoded from `<NN>_WP_<FIELD>` slots.
	// The resolved domain lets the loader decode lock-specific fields.
	bindDefaultScheduleIO(scheduleCh, wp, resolveScheduleDomain(dev, scheduleCh.Number))
	// Register every target key on the DP so SetScheduleEnabled has the
	// full enumeration when broadcasting (empty channelKey).
	for k := range targets {
		wp.RegisterChannel(k, true)
	}
	// Build the switches in a stable order, one per target key.
	keys := make([]string, 0, len(targets))
	for k := range targets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	switches := make([]*weekprofile.ChannelSwitch, 0, len(keys))
	for _, k := range keys {
		switches = append(switches, weekprofile.NewChannelSwitch(centralName, dev.Address, k, wp))
	}
	dev.SetScheduleChannelSwitches(switches)
}

// suppressRedundantScheduleDPs marks the WEEK_PROGRAM_TARGET_CHANNEL_LOCK
// and WEEK_PROGRAM_TARGET_CHANNEL_LOCKS generic DPs as NoCreate so HA
// only sees the per-channel ScheduleChannelSwitch surface. Idempotent.
//
// WEEK_PROGRAM_CHANNEL_LOCKS is deliberately NOT suppressed here: on a device
// without a custom DP (HmIP-MIO16-PCB) the bitfield is the only view of the
// lock state and stays a regular sensor. On CDP-carrying devices the
// undefined-generic-DP suppression pass already marks it NoCreate, so no
// extra forcing is needed in either case.
func suppressRedundantScheduleDPs(ch *device.Channel) {
	if ch == nil {
		return
	}
	for _, param := range scheduleSurfaceSuppressed {
		dp := ch.Parameter(param)
		if dp == nil {
			continue
		}
		if f, ok := dp.(interface {
			SetForcedUsage(hmenum.DataPointUsage)
		}); ok {
			f.SetForcedUsage(hmenum.DataPointUsageNoCreate)
		}
	}
}

// scheduleSurfaceSuppressed enumerates the wire parameters the non-climate
// ScheduleChannelSwitch surface replaces. In the simulator's device corpus
// every schedule channel that has WEEK_PROGRAM_CHANNEL_LOCKS declares both.
var scheduleSurfaceSuppressed = []hmenum.Parameter{
	"WEEK_PROGRAM_TARGET_CHANNEL_LOCK",
	"WEEK_PROGRAM_TARGET_CHANNEL_LOCKS",
}

// findScheduleChannel returns the channel that carries the
// WEEK_PROGRAM_CHANNEL_LOCKS parameter — the canonical signal that the
// device exposes a non-climate week schedule. Returns nil for climate
// devices and for devices without a schedule surface.
func findScheduleChannel(dev *device.Device) *device.Channel {
	if dev == nil {
		return nil
	}
	for _, ch := range dev.Channels() {
		if ch.Parameter(hmenum.ParameterWeekProgramChannelLocks) != nil {
			return ch
		}
	}
	return nil
}

// deriveTargetChannels builds the `<actor>_<sub>` target-channel map from the
// device's custom-DP channel groups:
//
//   - actor index = 1-based position in the sorted set of
//     schedule-relevant channel groups
//     ([custom.ScheduleRelevantChannelGroups]),
//   - sub index = 1-based position within the group: primary channel
//     first, then the profile's secondary channels.
//
// Devices without any custom DP yield an empty map, so a CDP-less schedule
// channel (HmIP-MIO16-PCB) gets no schedule switches; only the raw
// WEEK_PROGRAM_CHANNEL_LOCKS sensor remains.
//
// The groups are used rather than a fixed number of *_VIRTUAL_RECEIVER
// channels per actor, because devices differ: ELV-SH-WSM and HmIP-WSM have
// WATER_SWITCH_VIRTUAL_RECEIVER channels, HmIP-MP3P and HmIP-WRC6-230 mix in
// single-channel groups.
func deriveTargetChannels(dev *device.Device) map[string]weekprofile.TargetChannelInfo {
	if dev == nil {
		return nil
	}
	groups := custom.ScheduleRelevantChannelGroups(dev, custom.DefaultRegistry())
	if len(groups) == 0 {
		return nil
	}
	// The bit each channel is addressed with comes from the device's own
	// schedule-relevant channel list, the way the CCU's weekly-program
	// editor derives it (see [weekprofile.TargetBitOrder]). A group member
	// the list does not carry has no bit; publishing its key anyway would
	// register a schedule switch the operator can never write — the REST
	// lock handler's 404 gate passes because the key IS registered, and
	// SetScheduleEnabled then fails with "unknown channel key" — while the
	// broadcast path reported it as changed without ever setting a bit.
	order := weekprofile.TargetBitOrder(dev.Model, typedChannelsOf(dev))
	out := make(map[string]weekprofile.TargetChannelInfo)
	for actorIdx, group := range groups {
		for subIdx, member := range group.Channels {
			key := fmt.Sprintf("%d_%d", actorIdx+1, subIdx+1)
			bit, known := order[member.ChannelNo]
			if !known {
				continue
			}
			chType := "secondary"
			if member.Primary {
				chType = "primary"
			}
			address := hmtypes.ChannelAddress(dev.Address, member.ChannelNo)
			name := fmt.Sprintf("Channel %d", member.ChannelNo)
			synthetic := true
			if ch := dev.Channel(address); ch != nil && ch.Name() != "" {
				name = ch.Name()
				synthetic = false
			}
			out[key] = weekprofile.TargetChannelInfo{
				ChannelNo:      member.ChannelNo,
				ChannelAddress: address,
				Name:           name,
				NameSynthetic:  synthetic,
				ChannelType:    chType,
				Bit:            bit,
				BitKnown:       true,
			}
		}
	}
	return out
}

// typedChannelsOf lists the device's real channels as (number, CHANNEL_TYPE)
// pairs for [weekprofile.TargetBitOrder]; the device-root pseudo-channel is
// left out, it has no CHANNEL_TYPE the editor would accept.
func typedChannelsOf(dev *device.Device) []weekprofile.TypedChannel {
	channels := dev.Channels()
	out := make([]weekprofile.TypedChannel, 0, len(channels))
	for _, ch := range channels {
		if ch.Number == device.ChannelNumberDevice {
			continue
		}
		out = append(out, weekprofile.TypedChannel{No: ch.Number, Type: ch.Type})
	}
	return out
}

// scheduleWriteForwarder exposes [device.Channel]'s installed writer
// through the [weekprofile.ScheduleWriter] interface. The signatures
// match the [device.ChannelWriter]'s SetValue, so the call is a direct
// forward. Naming distinguishes this from the existing
// [channelWriterAdapter] in bound_writer.go, which is the inbound
// adapter (boundWriter+backend → ChannelWriter).
type scheduleWriteForwarder struct {
	ch *device.Channel
}

// SetValue delegates to the channel-attached writer.
func (a *scheduleWriteForwarder) SetValue(
	ctx context.Context,
	channelAddress string,
	parameter hmenum.Parameter,
	value any,
	priority hmenum.CommandPriority,
) error {
	if a == nil || a.ch == nil {
		return errors.New("weekprofile: channel writer not attached")
	}
	w := a.ch.Writer()
	if w == nil {
		return fmt.Errorf("weekprofile: channel %s carries no writer", a.ch.Address)
	}
	return w.SetValue(ctx, channelAddress, parameter, value, priority)
}

// Compile-time satisfaction of the ScheduleWriter contract.
var _ generic.Writer = (*scheduleWriteForwarder)(nil)

// attachNonClimateWeekProfiles walks every device on interfaceID and
// runs [attachNonClimateWeekProfileToDevice]. Idempotent.
func (p *DevicePipeline) attachNonClimateWeekProfiles(interfaceID string) {
	if p.unit == nil {
		return
	}
	for _, d := range p.devicesFor(interfaceID) {
		attachNonClimateWeekProfileToDevice(d, p.unit.Name())
	}
}

// normalizeClimateWeekProfiles moves each climate week profile from the
// channel where slot parameters were seen to the channel on which clients
// look for it:
//
//   - A device that declares no schedule channel (no registered
//     schedule_channel_no, no WEEK_PROFILE channel, e.g. ALPHA-IP-RBG) gets
//     its spurious climate week profile detached.
//   - A device that does declare one has its climate week profile relocated
//     to the canonical schedule channel: the WEEK_PROFILE-suffix channel,
//     else the climate custom-DP channel. Those are the channels
//     openccu-loom-client probes, so a profile that was parked elsewhere
//     (HM-TC-IT on the device root) does not answer 404.
//   - A device with a second, non-climate schedule (HmIP-WGTC) keeps its
//     climate profile on the climate channel that carries the slots.
//
// Idempotent: a profile already on the canonical channel is left untouched.
func (p *DevicePipeline) normalizeClimateWeekProfiles(interfaceID string) {
	if p.unit == nil {
		return
	}
	reg := custom.DefaultRegistry()
	for _, d := range p.devicesFor(interfaceID) {
		// Only act on a CLIMATE week profile the slot-parameter heuristic
		// already attached. Devices with no climate profile (non-climate
		// schedule devices handled by attachNonClimateWeekProfiles) are left
		// untouched — attaching a climate profile here would make that pass
		// skip them and drop their ScheduleChannelSwitches.
		existing := existingClimateWeekProfileChannel(d)
		if existing == nil {
			continue
		}
		if !deviceHasRegisteredScheduleChannel(d, reg) {
			existing.AttachWeekProfile(nil)
			continue
		}
		// A device that also carries WEEK_PROGRAM_CHANNEL_LOCKS has two week
		// programs (HmIP-WGTC: the heating schedule in the MASTER paramset of
		// its climate channel 8, the switch schedule on its SWITCH_WEEK_PROFILE
		// channel 7). The climate profile stays on the channel whose slots
		// carry it; attachNonClimateWeekProfiles adds the switch schedule.
		if findScheduleChannel(d) != nil {
			continue
		}
		canonical := canonicalScheduleChannel(d)
		if canonical != nil && existing.Address != canonical.Address {
			existing.AttachWeekProfile(nil)
			attachWeekProfileToChannel(canonical, p.unit.Name())
		}
	}
}

// existingClimateWeekProfileChannel returns the channel (including the device
// root) that currently carries a climate week profile, or nil.
func existingClimateWeekProfileChannel(dev *device.Device) *device.Channel {
	channels := append([]*device.Channel(nil), dev.Channels()...)
	if root := dev.RootChannel(); root != nil {
		channels = append(channels, root)
	}
	for _, ch := range channels {
		if wp := ch.WeekProfile(); wp != nil && wp.ScheduleType() == weekprofile.ScheduleTypeClimate {
			return ch
		}
	}
	return nil
}

// canonicalScheduleChannel returns the channel a client looks at for a week
// profile: the WEEK_PROFILE-suffix channel if present, else the climate
// custom-DP channel. Returns nil when neither exists.
func canonicalScheduleChannel(dev *device.Device) *device.Channel {
	for _, ch := range dev.Channels() {
		if isWeekProfileChannel(ch.Type) {
			return ch
		}
	}
	for _, ch := range dev.Channels() {
		cdp := ch.CustomDataPoint()
		if cdp == nil {
			continue
		}
		if c, ok := cdp.(device.CategorisedDataPoint); ok && c.Category() == hmenum.DataPointCategoryClimate {
			return ch
		}
	}
	return nil
}

// deviceHasRegisteredScheduleChannel reports whether the device declares a
// schedule channel: a custom profile with a non-nil ScheduleChannelNo or a
// WEEK_PROFILE-suffix channel.
func deviceHasRegisteredScheduleChannel(dev *device.Device, reg *custom.Registry) bool {
	if dev == nil || reg == nil {
		return false
	}
	for _, prof := range reg.GetConfigs(dev.Model) {
		if prof.ScheduleChannelNo != nil {
			return true
		}
	}
	for _, ch := range dev.Channels() {
		if isWeekProfileChannel(ch.Type) {
			return true
		}
	}
	return false
}

// refineAttachedWeekProfiles walks every channel of every device on
// interfaceID that has an attached [weekprofile.ProfileDataPoint] and sets
// its temperature bounds and profile cap from the hydrated descriptors:
//
//   - SET_POINT_TEMPERATURE descriptor MIN/MAX → MinTemp / MaxTemp
//   - ACTIVE_PROFILE descriptor MAX → ProfileCount (HmIP, 1-based: 6 → 6)
//   - WEEK_PROGRAM_POINTER descriptor MAX → ProfileCount (classic RF,
//     0-based: 2 → 3)
//
// Without either pointer the ProfileCount stays at its construction default
// (6).
func (p *DevicePipeline) refineAttachedWeekProfiles(interfaceID string, logger *slog.Logger) {
	if p.unit == nil {
		return
	}
	refined := 0
	for _, d := range p.devicesFor(interfaceID) {
		// Walk both real channels AND the device-root pseudo-channel
		// (classic HM-CC-RT-DN carries its week profile there).
		channels := append([]*device.Channel(nil), d.Channels()...)
		if root := d.RootChannel(); root != nil {
			channels = append(channels, root)
		}
		for _, ch := range channels {
			wp := ch.WeekProfile()
			if wp == nil {
				continue
			}
			meta := deriveWeekProfileMetadata(d, ch)
			wp.ApplyDeviceMetadata(meta)
			subscribeProfilePointer(d, wp)
			// Attach a backend-bound Profile[*schedule.Climate] so callers
			// can Load / Save directly through the DP without going through
			// SchedulesDomain. The channel's Refresher and Writer are wired
			// by the pipeline before this pass runs (in
			// [DevicePipeline.hydrateChannel]).
			bindClimateScheduleIO(ch, wp)
			refined++
		}
	}
	if logger != nil && refined > 0 {
		logger.Debug("pipeline.weekprofile.refined",
			slog.String("interface", interfaceID),
			slog.Int("count", refined))
	}
}

// deriveWeekProfileMetadata pulls the temperature bounds + profile cap from
// the device's hydrated descriptors. A source that is missing leaves its
// field at zero, which [weekprofile.ProfileDataPoint.ApplyDeviceMetadata]
// treats as a no-op for ProfileCount.
//
// It looks at *every* channel of the device, not just the one that carries
// the schedule: SET_POINT_TEMPERATURE sits on the climate channel, and the
// profile pointer may sit on a sibling channel or, for classic RF, on the
// device root.
func deriveWeekProfileMetadata(d *device.Device, _ *device.Channel) weekprofile.DeviceMetadata {
	var meta weekprofile.DeviceMetadata
	for _, ch := range d.Channels() {
		if dp := ch.Parameter(hmenum.ParameterSetPointTemperature); dp != nil {
			pd := dp.ParameterData()
			if pd.Min != nil {
				if v, ok := parseFloat(pd.Min); ok {
					meta.MinTemp = v
				}
			}
			if pd.Max != nil {
				if v, ok := parseFloat(pd.Max); ok {
					meta.MaxTemp = v
				}
			}
		}
	}
	// The profile cap comes from whichever pointer the device declares —
	// ACTIVE_PROFILE (HmIP, 1-based) or WEEK_PROGRAM_POINTER (classic
	// RF, 0-based). [findProfilePointer] searches VALUES and MASTER on
	// every channel plus the device root, because the classic RF family
	// carries the pointer only in the device-level MASTER paramset, so a
	// VALUES-only walk left every such device advertising P1..P6.
	if ptr, ok := findProfilePointer(d); ok {
		meta.ProfileCount = ptr.profileCount()
	}
	return meta
}

// subscribeProfilePointer wires the device's profile pointer, ACTIVE_PROFILE
// (HmIP) or WEEK_PROGRAM_POINTER (classic RF), to
// [weekprofile.ProfileDataPoint.SyncProfilePointerFor], so every update of
// the pointer DP updates the descriptor's CurrentProfile field.
//
// Each call registers another OnAnyUpdate callback, and
// [DevicePipeline.refineAttachedWeekProfiles] calls it on every ingest of the
// interface. A repeated callback sets the same value again.
//
// A device without a pointer is left alone; its CurrentProfile stays unset.
func subscribeProfilePointer(d *device.Device, wp *weekprofile.ProfileDataPoint) {
	if d == nil || wp == nil {
		return
	}
	// ACTIVE_PROFILE wins over WEEK_PROGRAM_POINTER, and the search
	// covers MASTER and the device root — the classic RF family declares
	// its pointer nowhere else, which left CurrentProfile permanently
	// empty on every one of those thermostats.
	ptr, ok := findProfilePointer(d)
	if !ok {
		return
	}
	// Pass the parameter along: ACTIVE_PROFILE is declared 1-based and
	// WEEK_PROGRAM_POINTER 0-based, so the same number means different
	// profiles.
	param := ptr.parameter
	ptr.dataPoint.OnAnyUpdate(func(_, next any) {
		_ = wp.SyncProfilePointerFor(param, next)
	})
	// Seed once with the current value so the descriptor's
	// CurrentProfile reflects the live state right after
	// boot, not just after the next push event.
	if v, observed := ptr.dataPoint.RawValue(); observed {
		_ = wp.SyncProfilePointerFor(param, v)
	}
}

// isWeekProfileSlotParameter reports whether name is one of the
// per-slot parameters of a CCU week-program. The CCU exposes two
// distinct slot schemas:
//
// - Schema A (HmIP, multi-profile): `P<N>_TEMPERATURE_<DAY>_<SLOT>`
// and `P<N>_ENDTIME_<DAY>_<SLOT>` with N ∈ {1..6}. Found on
// HmIP thermostat climate channels (HmIP-eTRV-*, HmIP-BWTH,
// HmIP-WGTC, HmIP-HEATING, HmIP-STHD …).
// - Schema B (classic HM, single-profile): bare
// `TEMPERATURE_<DAY>_<SLOT>` and `ENDTIME_<DAY>_<SLOT>` — no
// profile prefix because these devices only ship a single
// schedule. Found on classic HM-CC-RT-DN(-BoM) at the
// device-root MASTER paramset (verified against the in-process CCU
// simulator paramset descriptions).
//
// The slots of either schema (182 per profile) fold into a single
// [weekprofile.ProfileDataPoint]; we suppress them at hydration time so REST
// / WS / MQTT / UI never see the raw slot DPs. Suppression here is a drop,
// not a visibility mark, so a key this predicate accepts reaches no surface
// and no operator override — which is why Schema A is decided by
// [weekprofile.IsClimateSlotName] rather than by a prefix test in this file.
// That predicate accepts exactly what the week-profile parser can decode, so
// nothing is dropped that the profile editor cannot show.
//
// Schema B is still read in this file: the model has no parser for the
// bare form, so there is nothing yet to delegate to.
//
// Deliberately NOT matched:
//
// - P_NUMBER, PRESS_*, PARTY_* — different prefix shape.
// - P1_X, P1_LEVEL_MONDAY_1 — prefix without a decodable cell body.
// - WEEK_PROGRAM_POINTER, ACTIVE_PROFILE — top-level pointer
// parameters; they MUST remain visible.
// - TEMPERATURE_MINIMUM, TEMPERATURE_MAXIMUM, TEMPERATURE_OFFSET — no
// weekday/slot suffix.
func isWeekProfileSlotParameter(name string) bool {
	// Schema A: P<N>_TEMPERATURE_<DAY>_<SLOT> / P<N>_ENDTIME_<DAY>_<SLOT>.
	if weekprofile.IsClimateSlotName(name) {
		return true
	}
	// Schema B: bare TEMPERATURE_<DAY>_<SLOT> / ENDTIME_<DAY>_<SLOT>.
	return matchesBareScheduleSlot(name)
}

// matchesBareScheduleSlot pins the Schema-B pattern:
// `^(TEMPERATURE|ENDTIME)_(MONDAY|TUESDAY|WEDNESDAY|THURSDAY|FRIDAY|SATURDAY|SUNDAY)_\d+$`.
// Walks the string manually to avoid the regex import cost on a hot
// hydration path that runs for every parameter of every channel.
func matchesBareScheduleSlot(name string) bool {
	rest, ok := stripPrefix(name, "TEMPERATURE_")
	if !ok {
		rest, ok = stripPrefix(name, "ENDTIME_")
	}
	if !ok {
		return false
	}
	day, after, ok := consumeWeekday(rest)
	if !ok {
		return false
	}
	_ = day
	if after == "" || after[0] != '_' {
		return false
	}
	slot := after[1:]
	if slot == "" {
		return false
	}
	for i := range len(slot) {
		if slot[i] < '0' || slot[i] > '9' {
			return false
		}
	}
	return true
}

func stripPrefix(s, prefix string) (rest string, ok bool) {
	if len(s) < len(prefix) {
		return s, false
	}
	if s[:len(prefix)] != prefix {
		return s, false
	}
	return s[len(prefix):], true
}

// consumeWeekday strips a leading weekday name. The set is the schedule
// domain's, not this file's — a hand-written second copy in the same
// package that already derives one is how the two drift apart.
func consumeWeekday(s string) (day, rest string, ok bool) {
	for _, d := range scheduleWeekdays {
		if rest, ok := stripPrefix(s, d); ok {
			return d, rest, true
		}
	}
	return "", s, false
}
