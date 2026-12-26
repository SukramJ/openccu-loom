// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

import "testing"

func TestDeriveDeviceUpdateStatus(t *testing.T) {
	cases := []struct {
		name            string
		state           DeviceFirmwareState
		updateAvailable bool
		want            DeviceUpdateStatus
	}{
		{
			name:  "PerformingUpdate yields installing",
			state: DeviceFirmwareStatePerformingUpdate,
			want:  DeviceUpdateStatusInstalling,
		},
		{
			name:  "DoUpdatePending yields installing",
			state: DeviceFirmwareStateDoUpdatePending,
			want:  DeviceUpdateStatusInstalling,
		},
		{
			name:            "LiveDeliverFirmwareImage yields installing",
			state:           DeviceFirmwareStateLiveDeliverFirmwareImage,
			updateAvailable: true,
			want:            DeviceUpdateStatusInstalling,
		},
		{
			name:            "UpToDate with updateAvailable=true yields update_available",
			state:           DeviceFirmwareStateUpToDate,
			updateAvailable: true,
			want:            DeviceUpdateStatusUpdateAvailable,
		},
		{
			name:  "ReadyForUpdate without updateAvailable flag yields update_available",
			state: DeviceFirmwareStateReadyForUpdate,
			want:  DeviceUpdateStatusUpdateAvailable,
		},
		{
			name:  "UpToDate without updateAvailable flag yields up_to_date",
			state: DeviceFirmwareStateUpToDate,
			want:  DeviceUpdateStatusUpToDate,
		},
		{
			// NewFirmwareAvailable is NOT in IsFirmwareUpdateReady's set
			// (only ReadyForUpdate and LiveNewFirmwareAvailable are),
			// so without the updateAvailable signal it is up_to_date.
			name:  "NewFirmwareAvailable without updateAvailable flag yields up_to_date",
			state: DeviceFirmwareStateNewFirmwareAvailable,
			want:  DeviceUpdateStatusUpToDate,
		},
	}
	for _, tc := range cases {
		got := DeriveDeviceUpdateStatus(tc.state, tc.updateAvailable)
		if got != tc.want {
			t.Errorf("%s: DeriveDeviceUpdateStatus(%s, %v) = %q, want %q",
				tc.name, tc.state, tc.updateAvailable, got, tc.want)
		}
	}
}

func TestDeviceFirmwareStatePredicates(t *testing.T) {
	inProgress := []DeviceFirmwareState{
		DeviceFirmwareStateLiveDeliverFirmwareImage,
		DeviceFirmwareStateDoUpdatePending,
		DeviceFirmwareStatePerformingUpdate,
	}
	for _, s := range inProgress {
		if !s.IsFirmwareUpdateInProgress() {
			t.Errorf("%s should be InProgress", s)
		}
		// Not "ready": the CCU's install precondition excludes a state whose
		// install is already running. See
		// TestFirmwareUpdateReadyMatchesTheCCUsInstallPrecondition.
		if s.IsFirmwareUpdateReady() {
			t.Errorf("%s must not report as installable while its install runs", s)
		}
	}
	ready := []DeviceFirmwareState{
		DeviceFirmwareStateLiveNewFirmwareAvailable,
		DeviceFirmwareStateReadyForUpdate,
	}
	for _, s := range ready {
		if s.IsFirmwareUpdateInProgress() {
			t.Errorf("%s should NOT be InProgress", s)
		}
		if !s.IsFirmwareUpdateReady() {
			t.Errorf("%s should be Ready", s)
		}
	}
	notReady := []DeviceFirmwareState{
		DeviceFirmwareStateUpToDate,
		DeviceFirmwareStateUnknown,
		DeviceFirmwareStateNewFirmwareAvailable,
	}
	for _, s := range notReady {
		if s.IsFirmwareUpdateInProgress() {
			t.Errorf("%s should NOT be InProgress", s)
		}
		if s.IsFirmwareUpdateReady() {
			t.Errorf("%s should NOT be Ready", s)
		}
	}
}
