// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package lock

import (
	"context"

	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/datatype"
	fabricdevice "thingfabric.dev/go-fabric/device"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// Compile-time assertions: Lock participates in the Matter source surface
// (ADR 0012) as a DoorLock (0x000A) device, is the StateSource the
// DoorLock declaration names, and notifies the bridge of physical state
// changes, which advance the cluster's DataVersion there.
var (
	_ interfaces.MatterDeviceSource   = (*Lock)(nil)
	_ doorlockdef.StateSource         = matterLockSource{}
	_ interfaces.MatterChangeNotifier = (*Lock)(nil)
)

// matterDeviceTypeDoorLock is the Matter Device Type ID for Door Lock.
const matterDeviceTypeDoorLock = fabricdevice.DoorLockID

// matterDispatchPriority is the southbound urgency every Matter-driven
// write and invoke carries. The bridge is a controller-facing
// foreground path — a tap in a Matter app must not queue behind a
// background refresh — so it dispatches at High, and the cluster
// contract no longer negotiates it per call.
//
// Spelled out as a constant rather than left to a variable: the zero
// value of [hmenum.CommandPriority] is Critical, so anything that
// reached these calls defaulted would silently escalate every bridged
// command.
const matterDispatchPriority = hmenum.CommandPriorityHigh

// MatterDeviceType implements [interfaces.MatterDeviceSource].
func (l *Lock) MatterDeviceType() datatype.DeviceTypeID { return matterDeviceTypeDoorLock }

// OnMatterValueChanged implements [interfaces.MatterChangeNotifier]. A Lock
// reads its DoorLock.LockState from one of several kind-specific wire DPs
// (IP LOCK_STATE + DIRECTION, RF/Button boolean STATE, plus the jam flag —
// ERROR_JAMMED, or the RF lock's ERROR, see [Lock.IsJammed]); fan every one
// into the callback so a lock/unlock or jam that happened at the device —
// not through Apple — dirty-marks the DoorLock cluster, advances its
// DataVersion in the bridge and reaches Apple's Subscribe. Each DP's
// OnMatterValueChanged guards a nil receiver, so the kind's absent DPs
// contribute a no-op unsubscribe.
func (l *Lock) OnMatterValueChanged(cb func(context.Context)) func() {
	if l == nil || cb == nil {
		return func() {}
	}
	return custom.CombineUnsubs(
		l.stateDp.OnMatterValueChanged(cb),
		l.directionDp.OnMatterValueChanged(cb),
		l.jammedDp.OnMatterValueChanged(cb),
		l.boolStateDp.OnMatterValueChanged(cb),
		l.rfErrorDp.OnMatterValueChanged(cb),
	)
}

// MatterDevice implements [interfaces.MatterDeviceSource]: a DoorLock
// with the DoorLock cluster (0x0101) declared on this Lock as its
// StateSource, held per lock and rebuilt only when the host's facts
// change. The server reads LockState from the lock at every read and
// hands it the three commands. Unbolting is selected for every kind,
// because an empty selection would mean the device type's own. A lock
// without the open capability answers UnboltDoor with [Lock.Open]'s error.
func (l *Lock) MatterDevice(ctx context.Context, req interfaces.MatterDeviceRequest) (*fabricdevice.Device, error) {
	return l.matterDevice.Device(ctx, req, generic.MatterDeviceBuild{
		New: func(ctx context.Context, host []fabricdevice.Declaration) (*fabricdevice.Device, error) {
			return generic.NewMatterDevice(ctx, l, matterDeviceTypeDoorLock, req.Options,
				append(host, doorlockdef.Declare{StateSource: matterLockSource{l}, Features: doorlockdef.FeatureUnbolting})...)
		},
	})
}

// matterLockSource is the [doorlockdef.StateSource] of a Lock: the
// cluster reads the lock state with the read's context, which the model's
// accessors do not take, and the three commands are the Lock's own.
type matterLockSource struct{ *Lock }

// IsJammed implements [doorlockdef.StateSource] with [Lock.IsJammed].
func (s matterLockSource) IsJammed(context.Context) bool { return s.Lock.IsJammed() }

// IsLocked implements [doorlockdef.StateSource] with [Lock.IsLocked].
func (s matterLockSource) IsLocked(context.Context) (locked, observed bool) {
	return s.Lock.IsLocked()
}

// LockDoor implements [doorlockdef.StateSource]: LockDoor, and an
// auto-relock, become [Lock.Lock] at [matterDispatchPriority] — the
// cluster contract carries no priority, so the urgency of a bridged lock
// operation is decided here.
func (l *Lock) LockDoor(ctx context.Context) error {
	return l.Lock(ctx, matterDispatchPriority)
}

// UnlockDoor implements [doorlockdef.StateSource]: UnlockDoor and
// UnlockWithTimeout become [Lock.Unlock] at [matterDispatchPriority].
func (l *Lock) UnlockDoor(ctx context.Context) error {
	return l.Unlock(ctx, matterDispatchPriority)
}

// UnboltDoor implements [doorlockdef.StateSource]: UnboltDoor becomes
// [Lock.Open] at [matterDispatchPriority].
func (l *Lock) UnboltDoor(ctx context.Context) error {
	return l.Open(ctx, matterDispatchPriority)
}
