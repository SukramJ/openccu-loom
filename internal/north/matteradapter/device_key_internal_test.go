// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package matteradapter

import (
	"testing"

	matterendpoint "github.com/SukramJ/openccu-loom/internal/store/matterendpoint"
)

// TestBridgedDeviceKeyGroupsOneCCUDevice: every endpoint of one CCU device
// shares its device key, whatever channel or data point it serves, so
// go-fabric raises a device's ConfigurationVersion on all its channels. The
// same address on another central is another device: virtual and CUxD
// addresses repeat between CCUs.
func TestBridgedDeviceKeyGroupsOneCCUDevice(t *testing.T) {
	ch1 := matterendpoint.SourceKey{CentralName: "ccu1", DeviceAddress: "INT0000001", ChannelNo: 1, DPKind: matterendpoint.DPKindCustom, DPKey: "STATE"}
	ch2 := matterendpoint.SourceKey{CentralName: "ccu1", DeviceAddress: "INT0000001", ChannelNo: 2, DPKind: matterendpoint.DPKindCustom, DPKey: "LEVEL"}
	other := matterendpoint.SourceKey{CentralName: "ccu2", DeviceAddress: "INT0000001", ChannelNo: 1, DPKind: matterendpoint.DPKindCustom, DPKey: "STATE"}
	neighbour := matterendpoint.SourceKey{CentralName: "ccu1", DeviceAddress: "INT0000002", ChannelNo: 1, DPKind: matterendpoint.DPKindCustom, DPKey: "STATE"}

	if k := bridgedDeviceKey(ch1); k.IsZero() {
		t.Fatal("bridgedDeviceKey returned the zero key: every endpoint would be a device of its own")
	}
	if bridgedDeviceKey(ch1) != bridgedDeviceKey(ch2) {
		t.Error("two channels of one CCU device have different device keys")
	}
	if bridgedDeviceKey(ch1) == bridgedDeviceKey(other) {
		t.Error("the same address on two centrals shares a device key")
	}
	if bridgedDeviceKey(ch1) == bridgedDeviceKey(neighbour) {
		t.Error("two CCU devices share a device key")
	}
}
