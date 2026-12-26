// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// DeviceProfile is the name of a custom device profile
// ("IPSwitch", "RfCover", …). The profiles themselves are
// maintained by hand in internal/model/custom (ADR 0063).
type DeviceProfile string

// String returns the wire representation.
func (p DeviceProfile) String() string { return string(p) }

// DeviceProfile constants. The values are the exact strings used as registry
// keys. Not every registered profile has a constant here: a constructor may
// also be registered under a literal name (internal/model/custom/light does).
const (
	// Climate profiles.
	DeviceProfileIPThermostat       DeviceProfile = "IPThermostat"
	DeviceProfileIPThermostatGroup  DeviceProfile = "IPThermostatGroup"
	DeviceProfileRfThermostat       DeviceProfile = "RfThermostat"
	DeviceProfileRfThermostatGroup  DeviceProfile = "RfThermostatGroup"
	DeviceProfileSimpleRfThermostat DeviceProfile = "SimpleRfThermostat"

	// Lock profiles.
	DeviceProfileIPLock       DeviceProfile = "IPLock"
	DeviceProfileIPButtonLock DeviceProfile = "IPButtonLock"
	DeviceProfileRFButtonLock DeviceProfile = "RFButtonLock"
	DeviceProfileRfLock       DeviceProfile = "RfLock"

	// Siren profiles.
	DeviceProfileIPSiren          DeviceProfile = "IPSiren"
	DeviceProfileIPSirenSmoke     DeviceProfile = "IPSirenSmoke"
	DeviceProfileIPSoundPlayer    DeviceProfile = "IPSoundPlayer"
	DeviceProfileIPSoundPlayerLed DeviceProfile = "IPSoundPlayerLed"

	// Switch profiles.
	DeviceProfileIPAccessPermission DeviceProfile = "IPAccessPermission"
	DeviceProfileIPSwitch           DeviceProfile = "IPSwitch"
	DeviceProfileRfSwitch           DeviceProfile = "RfSwitch"

	// Valve profiles.
	DeviceProfileIPIrrigationValve DeviceProfile = "IPIrrigationValve"

	// Text Display profiles.
	DeviceProfileIPTextDisplay DeviceProfile = "IPTextDisplay"
)
