// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package central

import (
	"context"

	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/internal/model/group"
)

// The per-central system-management ports. A central's south profile
// installs them; the north-bound maintenance paths call them without
// knowing which system answers. A port may refuse an operation the system
// does not offer, or that its credential does not permit, with a
// *hmerr.FeatureUnavailableError wrapping the error today's callers
// already branch on.

// PowerControl reboots, halts, or restarts the system into a maintenance
// mode.
type PowerControl interface {
	Reboot(ctx context.Context) error
	PowerOff(ctx context.Context) error
	EnterSafeMode(ctx context.Context) error
	EnterRecoveryMode(ctx context.Context) error
}

// PositionWriter writes the astro reference position of the system.
type PositionWriter interface {
	SetPosition(ctx context.Context, longitude, latitude float64) error
}

// SystemFirmwareDownloader has the system fetch its newest firmware and
// stage it for a later install.
type SystemFirmwareDownloader interface {
	DownloadSystemFirmware(ctx context.Context) error
}

// HeatingGroups administers the system's heating groups. Group ids are
// the system's numeric ids.
type HeatingGroups interface {
	List(ctx context.Context) ([]group.Group, error)
	Types(ctx context.Context) ([]group.Type, error)
	SuitableMembers(ctx context.Context, typeID string) (group.SuitableMembers, error)
	Create(ctx context.Context, in group.CreateInput) (group.Group, error)
	Update(ctx context.Context, id int, in group.UpdateInput) error
	Delete(ctx context.Context, id int) error
}

// DeviceFirmwareFiles administers the device firmware files the system
// stores and hands to its devices. A change returns once the file is stored
// or removed; [devicefirmware.Stored] says which interfaces did not take it
// up.
type DeviceFirmwareFiles interface {
	List(ctx context.Context) ([]devicefirmware.File, error)
	Changelog(ctx context.Context, id string) (string, error)
	Upload(ctx context.Context, filename string, data []byte) (devicefirmware.Stored, error)
	Delete(ctx context.Context, id string) (devicefirmware.Stored, error)
	// Offers names the firmware the vendor publishes for the devices here,
	// and Download stores one of them. Both contact the vendor's server.
	Offers(ctx context.Context) ([]devicefirmware.Offer, error)
	Download(ctx context.Context, deviceType string) (devicefirmware.Stored, error)
}

// AccountVerifier checks an account's credentials against the system's
// own user database and reports the account's CCU user level (8 admin,
// 2 user, 1 guest, 0 none) in the same step.
type AccountVerifier interface {
	Verify(ctx context.Context, username, password string) (level int, err error)
}

// SystemServices is the set of management ports of one central. A nil
// member means nothing is installed yet (the central has not come up).
type SystemServices struct {
	Power    PowerControl
	Position PositionWriter
	Firmware SystemFirmwareDownloader
	Groups   HeatingGroups
	// FirmwareFiles manages the device firmware files; Firmware above is
	// the system's own.
	FirmwareFiles DeviceFirmwareFiles
	// Accounts is nil for a system whose account check needs the daemon's
	// live central configuration (a CCU); the auth domain runs that one.
	Accounts AccountVerifier
}

// BackupArchive is a backup as the system produced it. FileName is the
// name the system gave it; empty means the caller derives one.
type BackupArchive struct {
	Data     []byte
	FileName string
}

// SetSystemServices installs the central's management ports.
func (u *Unit) SetSystemServices(s SystemServices) {
	u.services.mu.Lock()
	u.services.system = s
	u.services.mu.Unlock()
}

// SystemServices returns the central's management ports.
func (u *Unit) SystemServices() SystemServices {
	u.services.mu.RLock()
	defer u.services.mu.RUnlock()
	return u.services.system
}
