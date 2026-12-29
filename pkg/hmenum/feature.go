// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// Feature names one capability a central may or may not offer right now,
// depending on the system behind it and — on a token-authenticated system —
// the scopes its credential carries. The values are public wire strings:
// `/system/ccu` reports them, and a refused request names the one it hit.
type Feature string

// Feature values, grouped by the surface they gate.
const (
	FeatureHubSysvars              Feature = "hub.sysvars"
	FeatureHubSysvarsPush          Feature = "hub.sysvars.push"
	FeatureHubSysvarsChangeTime    Feature = "hub.sysvars.change_time"
	FeatureHubPrograms             Feature = "hub.programs"
	FeatureHubAlarmMessages        Feature = "hub.alarm_messages"
	FeatureHubInbox                Feature = "hub.inbox"
	FeatureHubServiceMessages      Feature = "hub.service_messages"
	FeatureHubServiceMessagesAck   Feature = "hub.service_messages.ack"
	FeatureHubServiceMessagesMute  Feature = "hub.service_messages.suppress"
	FeatureHubSystemUpdate         Feature = "hub.system_update"
	FeatureHubSystemUpdateInstall  Feature = "hub.system_update.install"
	FeatureSystemBackupCreate      Feature = "system.backup.create"
	FeatureSystemBackupRestore     Feature = "system.backup.restore"
	FeatureSystemReboot            Feature = "system.reboot"
	FeatureSystemPowerOff          Feature = "system.poweroff"
	FeatureSystemRecoveryMode      Feature = "system.recovery_mode"
	FeatureSystemSafeMode          Feature = "system.safe_mode"
	FeatureSystemPosition          Feature = "system.position"
	FeatureSystemAuthDelegation    Feature = "system.auth_delegation"
	FeatureDeviceControl           Feature = "device.control"
	FeatureDeviceConfigure         Feature = "device.configure"
	FeatureDeviceAdmin             Feature = "device.admin"
	FeatureDeviceFirmwareUpdate    Feature = "device.firmware_update"
	FeatureDeviceFirmwareFiles     Feature = "device.firmware_files"
	FeatureDeviceCommunicationTest Feature = "device.communication_test"
	FeatureDeviceRename            Feature = "device.rename"
	FeatureTaxonomyRead            Feature = "taxonomy.read"
	FeatureTaxonomyAssign          Feature = "taxonomy.assign"
	FeatureTaxonomyEdit            Feature = "taxonomy.edit"
	FeatureTaxonomyTree            Feature = "taxonomy.tree"
	FeatureHeatingGroupsRead       Feature = "heating_groups.read"
	FeatureHeatingGroupsWrite      Feature = "heating_groups.write"
	FeatureInstallMode             Feature = "install_mode"
	FeatureInstallModeLocal        Feature = "install_mode.local"
	FeatureRadioDutyCycle          Feature = "radio.duty_cycle"
	FeatureConnectivity            Feature = "connectivity"
)

// AllFeatures lists every [Feature] in a stable order. A profile's feature
// table must state each one, so an added key cannot silently default.
func AllFeatures() []Feature {
	return []Feature{
		FeatureHubSysvars, FeatureHubSysvarsPush, FeatureHubSysvarsChangeTime, FeatureHubPrograms, FeatureHubAlarmMessages, FeatureHubInbox,
		FeatureHubServiceMessages, FeatureHubServiceMessagesAck, FeatureHubServiceMessagesMute,
		FeatureHubSystemUpdate, FeatureHubSystemUpdateInstall,
		FeatureSystemBackupCreate, FeatureSystemBackupRestore,
		FeatureSystemReboot, FeatureSystemPowerOff, FeatureSystemRecoveryMode,
		FeatureSystemSafeMode, FeatureSystemPosition, FeatureSystemAuthDelegation,
		FeatureDeviceControl, FeatureDeviceConfigure, FeatureDeviceAdmin,
		FeatureDeviceFirmwareUpdate, FeatureDeviceFirmwareFiles, FeatureDeviceCommunicationTest, FeatureDeviceRename,
		FeatureTaxonomyRead, FeatureTaxonomyAssign, FeatureTaxonomyEdit, FeatureTaxonomyTree,
		FeatureHeatingGroupsRead, FeatureHeatingGroupsWrite,
		FeatureInstallMode, FeatureInstallModeLocal,
		FeatureRadioDutyCycle, FeatureConnectivity,
	}
}

// String returns the wire representation.
func (f Feature) String() string { return string(f) }

// FeatureReason says why a [Feature] is not available.
type FeatureReason string

// FeatureReason values.
const (
	// FeatureReasonNotSupported: the system behind the central has no such
	// capability at all.
	FeatureReasonNotSupported FeatureReason = "not_supported_by_system"
	// FeatureReasonMissingScope: the system has it, but the credential the
	// daemon holds lacks the scope that grants it.
	FeatureReasonMissingScope FeatureReason = "missing_scope"
	// FeatureReasonNotReady: the central has not finished its first
	// bring-up, so nothing is known yet.
	FeatureReasonNotReady FeatureReason = "not_ready"
	// FeatureReasonAddonNotRunning: an add-on on the system provides the
	// feature and is installed, but does not run right now.
	FeatureReasonAddonNotRunning FeatureReason = "addon_not_running"
	// FeatureReasonNotConfigured: the system could offer the feature, but
	// the daemon's configuration leaves it off (an opt-in that is not set).
	FeatureReasonNotConfigured FeatureReason = "not_configured"
	// FeatureReasonProbeFailed: the feature is switched on, but the probe
	// the daemon runs found the system without it.
	FeatureReasonProbeFailed FeatureReason = "probe_failed"
)

// String returns the wire representation.
func (r FeatureReason) String() string { return string(r) }

// FeatureDelivery says how a feature's data reaches the daemon.
type FeatureDelivery string

// FeatureDelivery values. The shipped feature catalog uses push, poll
// and on_demand; hybrid is the daemon's own, reported for a polled feature
// whose changes are also pushed.
const (
	// FeatureDeliveryPush: the system pushes every change.
	FeatureDeliveryPush FeatureDelivery = "push"
	// FeatureDeliveryPoll: the daemon reads the data on a schedule.
	FeatureDeliveryPoll FeatureDelivery = "poll"
	// FeatureDeliveryHybrid: pushed changes between scheduled reads.
	FeatureDeliveryHybrid FeatureDelivery = "hybrid"
	// FeatureDeliveryOnDemand: an action or read the caller starts.
	FeatureDeliveryOnDemand FeatureDelivery = "on_demand"
)

// String returns the wire representation.
func (d FeatureDelivery) String() string { return string(d) }

// SystemVariant is the column of the feature catalog a central belongs
// to: the system type narrowed by the product and the environment it runs
// in. The values are the catalog's variant keys.
type SystemVariant string

// SystemVariant values a central of this daemon can be.
const (
	// SystemVariantCCU: a stock CCU2/CCU3 or debmatic.
	SystemVariantCCU SystemVariant = "ccu"
	// SystemVariantOpenCCU: OpenCCU firmware.
	SystemVariantOpenCCU SystemVariant = "openccu"
	// SystemVariantOpenCCUHaApp: OpenCCU running as a Home Assistant app.
	SystemVariantOpenCCUHaApp SystemVariant = "openccu_ha_app"
	// SystemVariantOpenCCULite: openccu-lite.
	SystemVariantOpenCCULite SystemVariant = "openccu_lite"
)

// String returns the wire representation.
func (v SystemVariant) String() string { return string(v) }
