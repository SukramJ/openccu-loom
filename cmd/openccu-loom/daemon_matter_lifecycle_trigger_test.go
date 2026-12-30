// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestSubscribeMatterDeviceLifecycleTrigger_ReadyUnitFiresOnCreateAndRemove
// verifies the happy path: once the central has completed its southbound
// bring-up, both a DeviceCreatedEvent and a DeviceRemovedEvent invoke the
// trigger.
func TestSubscribeMatterDeviceLifecycleTrigger_ReadyUnitFiresOnCreateAndRemove(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-a")
	unit, _ := reg.Get("ccu-a")
	unit.MarkSouthboundReady()

	fired := 0
	unsubs := subscribeMatterDeviceLifecycleTrigger(unit, func() { fired++ }, nil)
	t.Cleanup(func() {
		for _, unsub := range unsubs {
			unsub()
		}
	})

	unit.EventBus.Publish(hmevent.DeviceCreatedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
	})
	if fired != 1 {
		t.Fatalf("fired = %d after DeviceCreatedEvent, want 1", fired)
	}

	unit.EventBus.Publish(hmevent.DeviceRemovedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
	})
	if fired != 2 {
		t.Fatalf("fired = %d after DeviceRemovedEvent, want 2", fired)
	}
}

// TestSubscribeMatterDeviceLifecycleTrigger_NotReadyUnitSkipsTrigger pins the
// boot-ingest exclusion: a central still waiting on its southbound bring-up
// must not fire the trigger for its device events — the ready trigger
// already covers that initial batch with a single reassemble.
func TestSubscribeMatterDeviceLifecycleTrigger_NotReadyUnitSkipsTrigger(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-a")
	unit, _ := reg.Get("ccu-a")

	fired := 0
	unsubs := subscribeMatterDeviceLifecycleTrigger(unit, func() { fired++ }, nil)
	t.Cleanup(func() {
		for _, unsub := range unsubs {
			unsub()
		}
	})

	unit.EventBus.Publish(hmevent.DeviceCreatedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
	})
	unit.EventBus.Publish(hmevent.DeviceRemovedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
	})
	if fired != 0 {
		t.Fatalf("fired = %d for a not-yet-ready central, want 0", fired)
	}
}

// TestSubscribeMatterDeviceLifecycleTrigger_UnsubscribeStopsFiring verifies
// teardown: the function returns one unsubscribe closer per subscribed event
// type, and calling all of them stops any further trigger invocation.
func TestSubscribeMatterDeviceLifecycleTrigger_UnsubscribeStopsFiring(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-a")
	unit, _ := reg.Get("ccu-a")
	unit.MarkSouthboundReady()

	fired := 0
	unsubs := subscribeMatterDeviceLifecycleTrigger(unit, func() { fired++ }, nil)
	if len(unsubs) != 6 {
		t.Fatalf("unsubs = %d, want 6 (DeviceCreated + DeviceRemoved + DeviceMetadataChanged + DeviceReleased + DeviceFirmwareChanged + DataPointValueChanged)", len(unsubs))
	}

	for _, unsub := range unsubs {
		unsub()
	}

	unit.EventBus.Publish(hmevent.DeviceCreatedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
	})
	unit.EventBus.Publish(hmevent.DeviceRemovedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
	})
	if fired != 0 {
		t.Fatalf("fired = %d after unsubscribe, want 0", fired)
	}
}

// TestSubscribeMatterDeviceLifecycleTrigger_NilInputsReturnNil covers both
// nil-safety branches: a nil unit and a nil trigger each return a nil slice
// without subscribing anything or panicking.
func TestSubscribeMatterDeviceLifecycleTrigger_NilInputsReturnNil(t *testing.T) {
	t.Parallel()

	if unsubs := subscribeMatterDeviceLifecycleTrigger(nil, func() {}, nil); unsubs != nil {
		t.Errorf("unsubs = %v for nil unit, want nil", unsubs)
	}

	reg := buildTestRegistry(t, "ccu-a")
	unit, _ := reg.Get("ccu-a")
	if unsubs := subscribeMatterDeviceLifecycleTrigger(unit, nil, nil); unsubs != nil {
		t.Errorf("unsubs = %v for nil trigger, want nil", unsubs)
	}
}

// TestSubscribeMatterDeviceLifecycleTrigger_FiresOnRename pins the rename arm.
//
// A rename changes no device's existence, so it is easy to read as "not a
// topology change" — but a Matter accessory's NodeLabel is built from the
// device's name, so without this subscription a device renamed in the CCU
// WebUI keeps its old label in Apple Home and Google Home until the daemon
// restarts. MQTT and the WebSocket both react to the same event; Matter was
// the plane left behind.
func TestSubscribeMatterDeviceLifecycleTrigger_FiresOnRename(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-a")
	unit, _ := reg.Get("ccu-a")
	unit.MarkSouthboundReady()

	fired := 0
	unsubs := subscribeMatterDeviceLifecycleTrigger(unit, func() { fired++ }, nil)
	t.Cleanup(func() {
		for _, unsub := range unsubs {
			unsub()
		}
	})

	unit.EventBus.Publish(hmevent.DeviceMetadataChangedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
		InterfaceID: "HmIP-RF",
		Address:     "0001ABCD",
	})
	if fired != 1 {
		t.Errorf("fired = %d after a rename, want 1 — a renamed device keeps its old "+
			"NodeLabel in every Matter controller until the daemon restarts", fired)
	}
}

// TestSubscribeMatterDeviceLifecycleTrigger_FiresOnFirmwareChange pins the
// firmware arm. A bridged device states its installed firmware as its
// SoftwareVersionString; without the reassembly a device updated through the
// CCU keeps serving the old version to every Matter controller until the
// daemon restarts.
func TestSubscribeMatterDeviceLifecycleTrigger_FiresOnFirmwareChange(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-a")
	unit, _ := reg.Get("ccu-a")
	unit.MarkSouthboundReady()

	fired := 0
	unsubs := subscribeMatterDeviceLifecycleTrigger(unit, func() { fired++ }, nil)
	t.Cleanup(func() {
		for _, unsub := range unsubs {
			unsub()
		}
	})

	unit.EventBus.Publish(hmevent.DeviceFirmwareChangedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
		InterfaceID: "HmIP-RF",
		Address:     "0001ABCD",
		Previous:    hmevent.FirmwareRecord{Current: "1.0.2"},
		Current:     hmevent.FirmwareRecord{Current: "1.2.4"},
	})
	if fired != 1 {
		t.Errorf("fired = %d after a firmware change, want 1 — the bridged device keeps "+
			"serving its old SoftwareVersionString until the daemon restarts", fired)
	}

	// A change of the available version or the update state alone states
	// nothing new on a bridged device and must cost no reassembly.
	unit.EventBus.Publish(hmevent.DeviceFirmwareChangedEvent{
		Base:        hmevent.NewBase(),
		CentralName: "ccu-a",
		InterfaceID: "HmIP-RF",
		Address:     "0001ABCD",
		Previous:    hmevent.FirmwareRecord{Current: "1.2.4", UpdateState: hmenum.DeviceFirmwareStateUpToDate},
		Current:     hmevent.FirmwareRecord{Current: "1.2.4", Available: "1.4.0", UpdateState: hmenum.DeviceFirmwareStateNewFirmwareAvailable},
	})
	if fired != 1 {
		t.Errorf("fired = %d after an update-state change alone, want still 1", fired)
	}
}

// TestSubscribeMatterDeviceLifecycleTrigger_FiresOnOperationMode pins the
// operation-mode arm: a blind actuator switched to roller shutter on the CCU
// serves no tilt axis any more, which only a rebuilt device says. Every other
// value change costs no reassembly.
func TestSubscribeMatterDeviceLifecycleTrigger_FiresOnOperationMode(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-a")
	unit, _ := reg.Get("ccu-a")
	unit.MarkSouthboundReady()

	fired := 0
	unsubs := subscribeMatterDeviceLifecycleTrigger(unit, func() { fired++ }, nil)
	t.Cleanup(func() {
		for _, unsub := range unsubs {
			unsub()
		}
	})

	for _, parameter := range []hmenum.Parameter{hmenum.ParameterLevel, hmenum.ParameterChannelOperationMode} {
		unit.EventBus.Publish(hmevent.DataPointValueChangedEvent{
			Base: hmevent.NewBase(),
			Key: hmtypes.DataPointKey{
				InterfaceID: "HmIP-RF", ChannelAddress: "0001ABCD:1",
				ParamsetKey: hmenum.ParamsetKeyMaster, Parameter: string(parameter),
			},
		})
	}
	if fired != 1 {
		t.Errorf("fired = %d after a LEVEL and a CHANNEL_OPERATION_MODE change, want 1", fired)
	}
}
