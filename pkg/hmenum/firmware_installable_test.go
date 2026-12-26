// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum_test

import (
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestFirmwareUpdateReadyMatchesTheCCUsInstallPrecondition pins the set against
// the states for which the CCU's device-firmware overview offers its Update
// button (../OpenCCU-Base/src/webui/www/config/ic_deviceFirmwareOverview.cgi:162-187).
//
// LIVE_DELIVER_FIRMWARE_IMAGE is a running update there (:189-191), and the
// WebUI's update dialog for an access point waits it out as one
// (ic_ifacecmd.cgi:406-411).
//
// DO_UPDATE_PENDING is the exception: the overview offers the button for it,
// while the device page and the update dialog show it as running
// (ic_deviceparameters.cgi:1374-1377, ic_ifacecmd.cgi:518-520). It counts as
// running here, like PERFORMING_UPDATE.
func TestFirmwareUpdateReadyMatchesTheCCUsInstallPrecondition(t *testing.T) {
	t.Parallel()

	installable := map[hmenum.DeviceFirmwareState]bool{
		hmenum.DeviceFirmwareStateReadyForUpdate:           true,
		hmenum.DeviceFirmwareStateLiveNewFirmwareAvailable: true,

		hmenum.DeviceFirmwareStateLiveDeliverFirmwareImage:     false,
		hmenum.DeviceFirmwareStateDoUpdatePending:              false,
		hmenum.DeviceFirmwareStatePerformingUpdate:             false,
		hmenum.DeviceFirmwareStateNewFirmwareAvailable:         false,
		hmenum.DeviceFirmwareStateDeliverFirmwareImage:         false,
		hmenum.DeviceFirmwareStateUpToDate:                     false,
		hmenum.DeviceFirmwareStateLiveUpToDate:                 false,
		hmenum.DeviceFirmwareStateUnknown:                      false,
		hmenum.DeviceFirmwareStateBackgroundUpdateNotSupported: false,
	}
	for state, want := range installable {
		if got := state.IsFirmwareUpdateReady(); got != want {
			t.Errorf("%s: IsFirmwareUpdateReady = %v, want %v", state, got, want)
		}
	}

	// The in-flight states keep their own predicate.
	for _, s := range []hmenum.DeviceFirmwareState{
		hmenum.DeviceFirmwareStateDoUpdatePending,
		hmenum.DeviceFirmwareStatePerformingUpdate,
		hmenum.DeviceFirmwareStateLiveDeliverFirmwareImage,
	} {
		if !s.IsFirmwareUpdateInProgress() {
			t.Errorf("%s must report as in progress", s)
		}
	}
}
