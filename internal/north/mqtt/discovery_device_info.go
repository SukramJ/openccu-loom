// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"
)

// modelDeviceFromInfo lifts the device descriptor this daemon harvests
// through [deviceDescriptor] into the shared model's [hamodel.Device], so the
// render pipeline emits the device block instead of a builder stamping one on
// afterwards.
//
// The identifiers keep an EMPTY namespace, which the shared model renders
// verbatim. That is what lets the published `openccu-loom_<serial>`,
// `openccu-loom_<serial>-<group>` and `openccu-loom_central_<central>`
// spellings survive: Home Assistant keys its device registry on those
// strings and has no migration path for them.
func modelDeviceFromInfo(info *hadiscovery.DeviceInfo) *hamodel.Device {
	if info == nil {
		return nil
	}
	return hadiscovery.DeviceFromInfo(*info)
}
