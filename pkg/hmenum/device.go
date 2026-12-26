// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// DeviceFirmwareState enumerates the states a CCU reports for a device's
// firmware lifecycle.
type DeviceFirmwareState string

// DeviceFirmwareState values.
const (
	DeviceFirmwareStateUnknown                      DeviceFirmwareState = "UNKNOWN"
	DeviceFirmwareStateUpToDate                     DeviceFirmwareState = "UP_TO_DATE"
	DeviceFirmwareStateLiveUpToDate                 DeviceFirmwareState = "LIVE_UP_TO_DATE"
	DeviceFirmwareStateNewFirmwareAvailable         DeviceFirmwareState = "NEW_FIRMWARE_AVAILABLE"
	DeviceFirmwareStateLiveNewFirmwareAvailable     DeviceFirmwareState = "LIVE_NEW_FIRMWARE_AVAILABLE"
	DeviceFirmwareStateDeliverFirmwareImage         DeviceFirmwareState = "DELIVER_FIRMWARE_IMAGE"
	DeviceFirmwareStateLiveDeliverFirmwareImage     DeviceFirmwareState = "LIVE_DELIVER_FIRMWARE_IMAGE"
	DeviceFirmwareStateReadyForUpdate               DeviceFirmwareState = "READY_FOR_UPDATE"
	DeviceFirmwareStateDoUpdatePending              DeviceFirmwareState = "DO_UPDATE_PENDING"
	DeviceFirmwareStatePerformingUpdate             DeviceFirmwareState = "PERFORMING_UPDATE"
	DeviceFirmwareStateBackgroundUpdateNotSupported DeviceFirmwareState = "BACKGROUND_UPDATE_NOT_SUPPORTED"
)

// String returns the wire representation.
func (s DeviceFirmwareState) String() string { return string(s) }

// IsFirmwareUpdateInProgress reports whether the state represents an
// HmIP-RF firmware update that is actively running.
//
// LIVE_DELIVER_FIRMWARE_IMAGE is the running update of an access point: the
// CCU's device-firmware overview shows it as being carried out
// (../OpenCCU-Base/src/webui/www/config/ic_deviceFirmwareOverview.cgi:189-191)
// and its update dialog waits for that state to end
// (../OpenCCU-Base/src/webui/www/config/ic_ifacecmd.cgi:406-411).
//
// For DO_UPDATE_PENDING the CCU's pages disagree. The device page and the update
// dialog show it as running (ic_deviceparameters.cgi:1374-1377,
// ic_ifacecmd.cgi:518-520), the overview offers the Update button
// (ic_deviceFirmwareOverview.cgi:162-166). It counts as running here.
func (s DeviceFirmwareState) IsFirmwareUpdateInProgress() bool {
	return s == DeviceFirmwareStateDoUpdatePending ||
		s == DeviceFirmwareStatePerformingUpdate ||
		s == DeviceFirmwareStateLiveDeliverFirmwareImage
}

// IsFirmwareUpdateReady reports whether an update can be started now.
//
// READY_FOR_UPDATE and LIVE_NEW_FIRMWARE_AVAILABLE are states for which the
// CCU's device-firmware overview offers its Update button
// (../OpenCCU-Base/src/webui/www/config/ic_deviceFirmwareOverview.cgi:162-187);
// the LIVE_ states are those of an access point. The states of a running install
// are not in the set, see [DeviceFirmwareState.IsFirmwareUpdateInProgress].
func (s DeviceFirmwareState) IsFirmwareUpdateReady() bool {
	return s == DeviceFirmwareStateReadyForUpdate ||
		s == DeviceFirmwareStateLiveNewFirmwareAvailable
}

// DeviceUpdateStatus is the daemon-derived, client-facing firmware-update
// verdict. It collapses the raw [DeviceFirmwareState] phases (and the
// update-available signal) into the three states an update entity needs, so a
// wire client renders the entity without carrying the CCU phase-classification
// sets itself.
type DeviceUpdateStatus string

// DeviceUpdateStatus values.
const (
	// DeviceUpdateStatusUpToDate means no installable update is pending.
	DeviceUpdateStatusUpToDate DeviceUpdateStatus = "up_to_date"
	// DeviceUpdateStatusUpdateAvailable means a newer firmware is ready to
	// install but no install is running.
	DeviceUpdateStatusUpdateAvailable DeviceUpdateStatus = "update_available"
	// DeviceUpdateStatusInstalling means a firmware install is in flight.
	DeviceUpdateStatusInstalling DeviceUpdateStatus = "installing"
)

// String returns the wire representation.
func (s DeviceUpdateStatus) String() string { return string(s) }

// DeriveDeviceUpdateStatus collapses the raw firmware phase + update-available
// signal into the client-facing [DeviceUpdateStatus]. An in-flight install
// wins over availability; otherwise an available/ready update reports
// update_available; everything else is up_to_date.
func DeriveDeviceUpdateStatus(state DeviceFirmwareState, updateAvailable bool) DeviceUpdateStatus {
	switch {
	case state.IsFirmwareUpdateInProgress():
		return DeviceUpdateStatusInstalling
	case updateAvailable || state.IsFirmwareUpdateReady():
		return DeviceUpdateStatusUpdateAvailable
	default:
		return DeviceUpdateStatusUpToDate
	}
}

// ForcedDeviceAvailability overrides a device's auto-detected availability
// for testing or operator intervention.
type ForcedDeviceAvailability string

// ForcedDeviceAvailability values.
const (
	ForcedDeviceAvailabilityForceFalse ForcedDeviceAvailability = "forced_not_available"
	ForcedDeviceAvailabilityForceTrue  ForcedDeviceAvailability = "forced_available"
	ForcedDeviceAvailabilityNotSet     ForcedDeviceAvailability = "not_set"
)

// String returns the wire representation.
func (a ForcedDeviceAvailability) String() string { return string(a) }

// CommandRxMode names the rx modes commands may specify.
type CommandRxMode string

// CommandRxMode values.
const (
	// CommandRxModeUnset is the zero value: no rx_mode argument is appended
	// to the wire call. Backends must omit the argument when this is passed.
	CommandRxModeUnset      CommandRxMode = ""
	CommandRxModeBurst      CommandRxMode = "BURST"
	CommandRxModeWakeup     CommandRxMode = "WAKEUP"
	CommandRxModeLazyConfig CommandRxMode = "LAZY_CONFIG"
)

// String returns the wire representation.
func (m CommandRxMode) String() string { return string(m) }

// DescriptionMarker tags device descriptions that originate from a
// specific integration or filtering system.
type DescriptionMarker string

// DescriptionMarker values.
const (
	DescriptionMarkerHAHM     DescriptionMarker = "HAHM"
	DescriptionMarkerHX       DescriptionMarker = "HX"
	DescriptionMarkerInternal DescriptionMarker = "INTERNAL"
	DescriptionMarkerMQTT     DescriptionMarker = "MQTT"
)

// String returns the wire representation.
func (m DescriptionMarker) String() string { return string(m) }

// ProfileKey names fields within a device profile definition.
type ProfileKey string

// ProfileKey values.
const (
	ProfileKeyAdditionalDPs            ProfileKey = "additional_dps"
	ProfileKeyAllowUndefinedGenericDPs ProfileKey = "allow_undefined_generic_dps"
	ProfileKeyDefaultDPs               ProfileKey = "default_dps"
	ProfileKeyDeviceDefinitions        ProfileKey = "device_definitions"
	ProfileKeyDeviceGroup              ProfileKey = "device_group"
	ProfileKeyFields                   ProfileKey = "fields"
	ProfileKeyIncludeDefaultDPs        ProfileKey = "include_default_dps"
	ProfileKeyPrimaryChannel           ProfileKey = "primary_channel"
	ProfileKeySecondaryChannels        ProfileKey = "secondary_channels"
	ProfileKeyStateChannel             ProfileKey = "state_channel"
)

// String returns the wire representation.
func (k ProfileKey) String() string { return string(k) }

// ChannelOffset names semantic channel offsets used by profile
// definitions.
type ChannelOffset int

// ChannelOffset values.
const (
	ChannelOffsetState  ChannelOffset = -1
	ChannelOffsetSensor ChannelOffset = -2
	ChannelOffsetConfig ChannelOffset = -5
)

// SourceOfDeviceCreation says where a device record in the registry came
// from.
type SourceOfDeviceCreation string

// SourceOfDeviceCreation values.
const (
	SourceOfDeviceCreationCache   SourceOfDeviceCreation = "CACHE"
	SourceOfDeviceCreationInit    SourceOfDeviceCreation = "INIT"
	SourceOfDeviceCreationManual  SourceOfDeviceCreation = "MANUAL"
	SourceOfDeviceCreationNew     SourceOfDeviceCreation = "NEW"
	SourceOfDeviceCreationRefresh SourceOfDeviceCreation = "REFRESH"
)

// String returns the wire representation.
func (s SourceOfDeviceCreation) String() string { return string(s) }

// DeviceLifecycleSubtype discriminates the sub-types carried by a
// DeviceLifecycleEvent. The daemon publishes AVAILABILITY_CHANGED only: the
// publisher of DELAYED (EventCoordinator.EmitDevicesDelayedEvent) has no
// caller, and the other three have no publisher.
type DeviceLifecycleSubtype string

// DeviceLifecycleSubtype values.
const (
	// DeviceLifecycleSubtypeCreated names the discovery of a new
	// device, which DeviceCreatedEvent announces.
	DeviceLifecycleSubtypeCreated DeviceLifecycleSubtype = "CREATED"

	// DeviceLifecycleSubtypeDelayed names a device whose creation has
	// started and is not finished, for example because the operator has yet
	// to accept it.
	DeviceLifecycleSubtypeDelayed DeviceLifecycleSubtype = "DELAYED"

	// DeviceLifecycleSubtypeUpdated names a change of an existing
	// device's metadata (firmware, name, …).
	DeviceLifecycleSubtypeUpdated DeviceLifecycleSubtype = "UPDATED"

	// DeviceLifecycleSubtypeRemoved names the removal of a device,
	// which DeviceRemovedEvent announces.
	DeviceLifecycleSubtypeRemoved DeviceLifecycleSubtype = "REMOVED"

	// DeviceLifecycleSubtypeAvailabilityChanged fires when a device's
	// reachability flips.
	DeviceLifecycleSubtypeAvailabilityChanged DeviceLifecycleSubtype = "AVAILABILITY_CHANGED"
)

// String returns the wire representation.
func (s DeviceLifecycleSubtype) String() string { return string(s) }

// AvailabilityCause says what moved a device's effective availability: the
// device's own report or the interface it lives on. A consumer that has to
// say why a device became unreachable — the diagnosis of a flapping Matter
// endpoint above all — tells a device the CCU no longer reaches apart from
// a CCU the daemon no longer reaches.
type AvailabilityCause string

// AvailabilityCause values.
const (
	// AvailabilityCauseDevice is the device's own reachability report: a
	// value of one of its reachability parameters (UNREACH, STICKY_UNREACH,
	// CONFIG_PENDING) from the CCU.
	AvailabilityCauseDevice AvailabilityCause = "device"
	// AvailabilityCauseDeviceData is a value from a device the daemon held
	// unreachable: the device produced data, so it is reachable again.
	AvailabilityCauseDeviceData AvailabilityCause = "device-data"
	// AvailabilityCauseInterface is the connection state of the interface
	// the device lives on: lost forces every device on it unreachable,
	// regained hands each back to its own report.
	AvailabilityCauseInterface AvailabilityCause = "interface"
)

// String returns the wire representation.
func (c AvailabilityCause) String() string { return string(c) }
