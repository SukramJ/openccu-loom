// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// init.go registers Constructor functions for every switch
// DeviceProfile in the process-wide custom registry.
//
// Three profiles are covered:
//
//   - IPSwitch → [Switch] (HmIP family: HmIP-PS, HmIP-BS2, HmIP-DRSI4, …)
//   - IPAccessPermission → [AccessPermission] (the access-permission channels
//     of HmIP-DLD and HmIP-FWI)
//   - RfSwitch → [Switch] (classic RF switches; see below)
//
// IPSwitch and RfSwitch share one data point type because the wire
// parameters (STATE, ON_TIME) are the same on HmIP and classic RF switches.
//
// *Switch satisfies [device.AttachableDataPoint] via its embedded
// *generic.Switch (which carries DataPointKey() backed by
// STATE / VALUES).
//
// # RfSwitch has a schema and a constructor, but no device
//
// The catalogue holds an RfSwitch schema (profile_configs.go), yet
// profiles.go registers no device type for it. A classic BidCos-RF switch
// (HM-LC-Sw1-Pl, HM-LC-Sw1-FM, HM-LC-Sw2-FM, HM-LC-Sw4-DR, …) therefore gets
// no custom data point: its STATE surfaces as a plain generic switch. The
// contract test over the catalogue lists the schema as unused on purpose
// (tests/contract/device_profile_catalogue_test.go).
//
// The constructor is registered all the same, so a registration added to
// profiles.go for a switch that does need composition works without a change
// here. Until then nothing calls it.

package switchdev

import (
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

func init() {
	reg := custom.DefaultRegistry()

	reg.MustRegisterConstructor(hmenum.DeviceProfileIPSwitch, ipSwitchConstructor)
	reg.MustRegisterConstructor(hmenum.DeviceProfileRfSwitch, rfSwitchConstructor)
	reg.MustRegisterConstructor(hmenum.DeviceProfileIPAccessPermission, ipAccessPermissionConstructor)

	// Pre-populate the package-level scalar-arg key table so north-bound
	// adapters can resolve the key before any device has materialised. The
	// same mapping is re-applied per Source by
	// [AccessPermission.registerServices].
	payload.RegisterGlobalScalarArgKey(serviceAccessPermission, argAccessPermission)
}

// ipAccessPermissionConstructor materialises the per-user access-permission
// switch on an ACCESS_RECEIVER channel (HmIP-DLD / HmIP-FWI). Returns nil
// when the channel carries neither the read-only STATE nor the un-ignored
// write-only ACCESS_AUTHORIZATION control, so the materializer skips it.
func ipAccessPermissionConstructor(ch *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	ap := NewAccessPermission(ch, group)
	if ap == nil {
		return nil, nil //nolint:nilnil // required field absent — no custom DP, reference parity
	}
	return ap, nil
}

func ipSwitchConstructor(ch *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	sw := New(ch, group)
	if sw == nil {
		return nil, nil
	}
	applyGroupState(sw, ch, group)
	return sw, nil
}

func rfSwitchConstructor(ch *device.Channel, group custom.RebasedChannelGroupConfig) (device.AttachableDataPoint, error) {
	sw := New(ch, group)
	if sw == nil {
		return nil, nil
	}
	applyGroupState(sw, ch, group)
	return sw, nil
}

// applyGroupState resolves the profile's [hmenum.FieldGroupState] mapping
// (when present) to the absolute channel + parameter and binds the
// corresponding STATE data point onto the switch via [Switch.SetGroupState].
//
// The companion parameter's wire shape differs by model — read-only
// ([*generic.BinarySensor]) on most, writable ([*generic.Switch]) on a
// few — so both are tried before giving up on that channel.
func applyGroupState(sw *Switch, ch *device.Channel, rebased custom.RebasedChannelGroupConfig) {
	if sw == nil || ch == nil || ch.Device() == nil {
		return
	}
	// One resolver for the group field: it reads the group-wide block before
	// the per-channel ones, which this profile did not do (see
	// custom.ResolveGroupFieldSlot).
	param, groupCh, ok := custom.ResolveGroupFieldSlot(ch, rebased, hmenum.FieldGroupState)
	if !ok {
		return
	}
	switch dp := groupCh.Parameter(param).(type) {
	case *generic.Switch:
		sw.SetGroupState(dp)
	case *generic.BinarySensor:
		sw.SetGroupState(dp)
	}
}

// Compile-time assertions: *Switch and *AccessPermission satisfy
// [device.AttachableDataPoint].
var (
	_ device.AttachableDataPoint = (*Switch)(nil)
	_ device.AttachableDataPoint = (*AccessPermission)(nil)
)
