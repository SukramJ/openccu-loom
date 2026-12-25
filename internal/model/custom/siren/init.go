// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// init.go registers Constructor functions for every siren
// DeviceProfile in the process-wide custom registry.
//
// Three profiles are covered here:
//
//   - IPSiren → [Siren] (HmIP-ASIR; acoustic + optical + duration)
//   - IPSirenSmoke → [SmokeSiren] (HmIP-SWSD; smoke-command only, no config)
//   - IPSoundPlayer → [SoundPlayer] (HmIP-MP3P channel 2; soundfile + volume)
//
// IPSoundPlayerLed (HmIP-MP3P channel 6) is registered in the light package
// because it is categorised as DataPointCategoryLight — it controls the device's
// RGB LED strip, not the acoustic siren.

package siren

import (
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

func init() {
	reg := custom.DefaultRegistry()

	reg.MustRegisterConstructor(hmenum.DeviceProfileIPSiren, ipSirenConstructor)
	reg.MustRegisterConstructor(hmenum.DeviceProfileIPSirenSmoke, ipSirenSmokeConstructor)
	reg.MustRegisterConstructor(hmenum.DeviceProfileIPSoundPlayer, ipSoundPlayerConstructor)
	// IPSoundPlayerLed is registered in the light package (category=light).
}

// Named capability sets for the three siren kinds. The constructors below do
// not read them: ipSirenConstructor passes ipSirenCapabilities, and
// [NewSoundPlayer] sets its own.

// BasicSirenCaps is the standard IP siren capability set: acoustic alarm,
// optical alarm, and configurable duration.
var BasicSirenCaps = custom.SirenCapabilities{
	SupportsAcoustic: true,
	SupportsOptical:  true,
	SupportsDuration: true,
}

// SmokeSensorSirenCaps is the smoke-sensor siren capability set: acoustic
// alarm only (no optical, no duration).
var SmokeSensorSirenCaps = custom.SirenCapabilities{
	SupportsAcoustic: true,
}

// SoundPlayerCaps is the sound-player capability set: duration + soundfiles
// (no acoustic tone selector, no optical).
var SoundPlayerCaps = custom.SirenCapabilities{
	SupportsDuration:   true,
	SupportsSoundfiles: true,
}

// Upper-case aliases of the three sets above.

// BASIC_SIREN_CAPABILITIES is an alias for [BasicSirenCaps].
var BASIC_SIREN_CAPABILITIES = BasicSirenCaps //nolint:revive // upper-case alias, exported under this name

// SMOKE_SENSOR_SIREN_CAPABILITIES is an alias for [SmokeSensorSirenCaps].
var SMOKE_SENSOR_SIREN_CAPABILITIES = SmokeSensorSirenCaps //nolint:revive // upper-case alias, exported under this name

// SOUND_PLAYER_CAPABILITIES is an alias for [SoundPlayerCaps].
var SOUND_PLAYER_CAPABILITIES = SoundPlayerCaps //nolint:revive // upper-case alias, exported under this name

// ipSirenCapabilities describes acoustic alarm, optical alarm, and
// configurable duration support.
var ipSirenCapabilities = custom.SirenCapabilities{
	SupportsAcoustic: true,
	SupportsOptical:  true,
	SupportsDuration: true,
}

func ipSirenConstructor(channel *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	return New(Config{
		Channel:      channel,
		Writer:       channel.Writer(),
		Capabilities: ipSirenCapabilities,
		Group:        group,
	}), nil
}

func ipSirenSmokeConstructor(channel *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	return NewSmokeSiren(SmokeSirenConfig{
		Channel: channel,
		Writer:  channel.Writer(),
		Group:   group,
	}), nil
}

func ipSoundPlayerConstructor(channel *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	return NewSoundPlayer(SoundPlayerConfig{
		Channel: channel,
		Writer:  channel.Writer(),
		Group:   group,
	}), nil
}

// Compile-time assertions: concrete siren types satisfy [device.AttachableDataPoint].
var (
	_ device.AttachableDataPoint = (*Siren)(nil)
	_ device.AttachableDataPoint = (*SmokeSiren)(nil)
	_ device.AttachableDataPoint = (*SoundPlayer)(nil)
)
