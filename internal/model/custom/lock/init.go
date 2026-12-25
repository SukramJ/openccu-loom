// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// init.go registers Constructor functions for every lock
// DeviceProfile in the process-wide custom registry.
//
// Four profiles are covered:
//
// - IPLock → KindIP (LOCK_TARGET_LEVEL write path)
// - RfLock → KindRF (STATE/OPEN write path)
// - IPButtonLock → KindButton (GLOBAL_BUTTON_LOCK write path)
// - RFButtonLock → KindButton (GLOBAL_BUTTON_LOCK write path)
//
// Capabilities:
// - IP locks support open (LOCK_TARGET_LEVEL=OPEN).
// - RF locks support open (OPEN parameter).
// - Button locks have no open capability.

package lock

import (
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

func init() {
	reg := custom.DefaultRegistry()

	reg.MustRegisterConstructor(hmenum.DeviceProfileIPLock, ipLockConstructor)
	reg.MustRegisterConstructor(hmenum.DeviceProfileRfLock, rfLockConstructor)
	reg.MustRegisterConstructor(hmenum.DeviceProfileIPButtonLock, ipButtonLockConstructor)
	reg.MustRegisterConstructor(hmenum.DeviceProfileRFButtonLock, rfButtonLockConstructor)

	// Pre-populate the package-level scalar-arg key table so north-bound
	// adapters can resolve the key before any lock has materialised. The
	// same mapping is re-applied per Source by [Lock.registerServices].
	payload.RegisterGlobalScalarArgKey(serviceLockCommand, argLockCommand)
}

// Predefined capability presets, exported so north-bound adapters and tests
// can reference them by name rather than reconstructing the struct literal.

// IPLockCaps describes a door lock that can also pull its latch.
var IPLockCaps = custom.LockCapabilities{SupportsOpen: true}

// ButtonLockCaps describes a lock of a device's keys, which has nothing to
// open.
var ButtonLockCaps = custom.LockCapabilities{SupportsOpen: false, ButtonLock: true}

// SmartDoorLockCaps describes a smart door lock that supports OPEN. No
// DeviceProfile constructor uses it.
var SmartDoorLockCaps = custom.LockCapabilities{SupportsOpen: true}

// The same presets under the names the Python reference implementation gives
// them.

// IP_LOCK_CAPABILITIES is the Python-parity alias for [IPLockCaps].
var IP_LOCK_CAPABILITIES = IPLockCaps //nolint:revive // Python-exact name required for parity

// BUTTON_LOCK_CAPABILITIES is the Python-parity alias for [ButtonLockCaps].
var BUTTON_LOCK_CAPABILITIES = ButtonLockCaps //nolint:revive // Python-exact name required for parity

// SMART_DOOR_LOCK_CAPABILITIES is the Python-parity alias for [SmartDoorLockCaps].
var SMART_DOOR_LOCK_CAPABILITIES = SmartDoorLockCaps //nolint:revive // Python-exact name required for parity

// ipLockCapabilities describes an IP lock whose OPEN action is
// supported via LOCK_TARGET_LEVEL=OPEN.
var ipLockCapabilities = custom.LockCapabilities{
	SupportsOpen: true,
}

// rfLockCapabilities describes an RF lock whose OPEN action is
// supported via the OPEN parameter.
var rfLockCapabilities = custom.LockCapabilities{
	SupportsOpen: true,
}

// buttonLockCapabilities: button locks have no open capability, and
// the flag that tells a client it is an operating lock, not a door.
var buttonLockCapabilities = custom.LockCapabilities{
	SupportsOpen: false,
	ButtonLock:   true,
}

func ipLockConstructor(channel *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	return New(Config{
		Channel:      channel,
		Writer:       channel.Writer(),
		Capabilities: ipLockCapabilities,
		Kind:         KindIP,
		Group:        group,
	}), nil
}

func rfLockConstructor(channel *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	return New(Config{
		Channel:      channel,
		Writer:       channel.Writer(),
		Capabilities: rfLockCapabilities,
		Kind:         KindRF,
		Group:        group,
	}), nil
}

// hasButtonLockField reports whether the channel carries the button-lock wire
// parameter (GLOBAL_BUTTON_LOCK, BUTTON_LOCK fallback). Models are matched by
// prefix, so a device can match the button-lock profile without having the
// parameter (e.g. HmIP-eTRV-C-2); it gets no lock entity.
func hasButtonLockField(ch *device.Channel, group custom.RebasedChannelGroupConfig) bool {
	if custom.SwitchField(custom.ResolveSlotOr(
		ch, group, hmenum.FieldButtonLock, hmenum.ParameterGlobalButtonLock,
	)) != nil {
		return true
	}
	// BUTTON_LOCK is the older spelling and no profile names it, so it stays
	// a literal second try rather than a schema lookup.
	return custom.SwitchField(ch, hmenum.ParameterButtonLock) != nil
}

func ipButtonLockConstructor(channel *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	if !hasButtonLockField(channel, group) {
		return nil, nil //nolint:nilnil // required field absent — no custom DP
	}
	return New(Config{
		Channel:      channel,
		Writer:       channel.Writer(),
		Capabilities: buttonLockCapabilities,
		Kind:         KindButton,
		Group:        group,
	}), nil
}

func rfButtonLockConstructor(channel *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	if !hasButtonLockField(channel, group) {
		return nil, nil //nolint:nilnil // required field absent — no custom DP
	}
	return New(Config{
		Channel:      channel,
		Writer:       channel.Writer(),
		Capabilities: buttonLockCapabilities,
		Kind:         KindButton,
		Group:        group,
	}), nil
}

// Compile-time assertion: *Lock satisfies [device.AttachableDataPoint].
var _ device.AttachableDataPoint = (*Lock)(nil)
