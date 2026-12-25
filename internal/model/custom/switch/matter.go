// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package switchdev

import (
	"context"

	"thingfabric.dev/go-fabric/datatype"
	fabricdevice "thingfabric.dev/go-fabric/device"

	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// matterDispatchPriority is the southbound urgency every Matter-driven
// write carries. The bridge is a controller-facing foreground path — a
// tap in a Matter app must not queue behind a background refresh — so it
// dispatches at High.
//
// Spelled out as a constant rather than left to a variable: the zero
// value of [hmenum.CommandPriority] is Critical, so anything that
// reached these calls defaulted would silently escalate every bridged
// command.
const matterDispatchPriority = hmenum.CommandPriorityHigh

// Compile-time assertions: Switch participates in the Matter source
// surface (ADR 0012) as an OnOffPlugInUnit device whose OnOff cluster is
// a declaration for go-fabric's device kit (ADR 0084).
var (
	_ interfaces.MatterDeviceSource = (*Switch)(nil)
	// Inherited from the embedded *generic.Switch: an external STATE flip
	// (physical button / CCU program) propagates to Apple's Subscribe.
	_ interfaces.MatterChangeNotifier = (*Switch)(nil)
)

// matterDeviceTypeOnOffPlugInUnit is the Device Library type a switching
// actuator advertises; a channel the model classifies as a light is a
// light profile's device, never an upgrade of this one. The type
// mandates the LT feature on OnOff, which the server
// advertises; the cluster's ids, revision and lists come from go-fabric's
// generated definition and are pinned against the matter.js snapshot by
// TestHmLgtSwitchOnOffMatchesMatterJS.
const matterDeviceTypeOnOffPlugInUnit = fabricdevice.OnOffPlugInUnitID

// MatterDeviceType implements [interfaces.MatterDeviceSource].
func (s *Switch) MatterDeviceType() datatype.DeviceTypeID { return matterDeviceTypeOnOffPlugInUnit }

// MatterDevice implements [interfaces.MatterDeviceSource]: an
// OnOffPlugInUnit with the OnOff cluster declared, held per switch and
// rebuilt only when the host's facts change.
// It shadows the embedded generic switch's device on purpose — the
// profile's commands are group-state aware, the bare data point's are
// not. The Groups + ScenesManagement clusters the Device Library makes
// mandatory for OnOffPlugInUnit (0x010A) are stack state: the endpoint
// assembler mounts both from the node's group state (go-fabric
// endpoint/materialize.go mountGroups / mountScenes).
//
// Electrical measurement is deliberately absent. ElectricalPowerMeasurement
// (0x0090) and ElectricalEnergyMeasurement (0x0091) used to be attached here
// from sibling channels, but the Device Library specifies neither for 0x010A
// in any role — its carrier is ElectricalSensor (0x0510), which also makes
// PowerTopology mandatory alongside them. The metering channel now projects
// its own consolidated ElectricalSensor endpoint; see
// matteradapter.ElectricalGroupDPKey.
//
// The Sink is the profile's own [Switch.TurnOn] / [Switch.TurnOff] at
// [matterDispatchPriority] — group-state aware and gated on
// [Switch.IsStateChange] like every other caller — and the STATE data
// point's confirmed-update hook feeds the CCU's state back through
// [generic.SetMatterOnOff], so a wall switch or a CCU program reaches a
// subscribed controller and a confirmed command does not echo into a
// second write.
//
// The server starts from the observed STATE, false while nothing was
// observed: Apple Home's HAP mapper drops the whole OnOffPlugInUnit
// accessory when OnOff is null on the first Subscribe report (verified
// empirically: bridge pair succeeds, sensors visible, the switch absent),
// and the OnOff attribute is mandatory and non-nullable
// (on-off.element.ts:29), so the server never reports null.
func (s *Switch) MatterDevice(ctx context.Context, req interfaces.MatterDeviceRequest) (*fabricdevice.Device, error) {
	return s.matterDevice.Device(ctx, req, generic.MatterDeviceBuild{
		New: func(ctx context.Context, host []fabricdevice.Declaration) (*fabricdevice.Device, error) {
			on, _ := s.IsOn()
			return generic.NewMatterDevice(ctx, s, matterDeviceTypeOnOffPlugInUnit, req.Options,
				append(host, generic.MatterOnOffDeclaration(true, on, func(ctx context.Context, on bool) error {
					if on {
						return s.TurnOn(ctx, matterDispatchPriority)
					}
					return s.TurnOff(ctx, matterDispatchPriority)
				}))...)
		},
		Bind: func() { //nolint:contextcheck // the hooks run on CCU events after the build, not under its ctx (generic.CCUEventContext)
			_ = s.OnConfirmedUpdate(func(_, on bool) { generic.SetMatterOnOff(generic.CCUEventContext(), s.matterDevice.Current(), on) })
		},
		Settle: func(ctx context.Context, d *fabricdevice.Device) {
			if on, observed := s.IsOn(); observed {
				generic.SetMatterOnOff(ctx, d, on)
			}
		},
	})
}
