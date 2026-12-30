// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package matteradapter_test

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/custom/siren"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// smokeDetector is a smoke detector whose alarm status nobody has read yet,
// and the data point the CCU reports it on.
func smokeDetector(addr string) (*device.Device, *generic.Sensor[int32]) {
	dev := device.New(device.Config{Address: addr, Name: "Hallway"})
	chAddr := addr + ":1"
	ch := dev.AddChannel(chAddr, 1, "SMOKE_DETECTOR", hmenum.ParamsetKeyValues)
	status := generic.NewSensor[int32](generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: chAddr,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterSmokeDetectorAlarmStatus),
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeEnum,
			Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
			ValueList:  []string{"IDLE_OFF", "PRIMARY_ALARM", "INTRUSION_ALARM", "SECONDARY_ALARM"},
		},
	})
	ch.Put(status)
	ch.SetCustomDataPoint(siren.NewSmokeSiren(siren.SmokeSirenConfig{Channel: ch}))
	return dev, status
}

// TestReconcilerServesAnUnreadSmokeDetectorUnreachable pins the three places
// that decide the reachability of a detector whose status nobody has read:
// the statement before the node binds it, a flip of the physical device to
// reachable, and the first observation, which alone makes it reachable.
func TestReconcilerServesAnUnreadSmokeDetectorUnreachable(t *testing.T) {
	t.Parallel()
	s := newPairedSite(t)
	const addr = "SM0000301"
	dev, status := smokeDetector(addr)
	s.sync(t, dev)
	if s.bridgedInfo(t, addr).Reachable {
		t.Fatal("an unread smoke detector is served reachable, so it reads as \"no smoke\"")
	}

	s.rec.SetReachable(s.ctx, "ccu1", addr, true)
	if s.bridgedInfo(t, addr).Reachable {
		t.Fatal("the physical device's flip to reachable covered the unread status")
	}

	// Index 0, the zero value of the data point: the first report counts
	// although the value does not differ.
	status.OnEvent(0)
	if !s.bridgedInfo(t, addr).Reachable {
		t.Fatal("the first observed status did not make the detector reachable")
	}
	status.OnEvent(1)
	if got := s.reachableEvents(t, addr); len(got) != 1 || !got[0] {
		t.Fatalf("ReachableChanged events = %v, want [true]", got)
	}

	s.rec.SetReachable(s.ctx, "ccu1", addr, false)
	if s.bridgedInfo(t, addr).Reachable {
		t.Fatal("an observed detector whose device went away is served reachable")
	}
	s.rec.SetReachable(s.ctx, "ccu1", addr, true)
	if !s.bridgedInfo(t, addr).Reachable {
		t.Fatal("an observed detector whose device came back is served unreachable")
	}
}

// TestReconcilerKeepsAnUnavailableDetectorUnreachableOnItsFirstStatus pins
// that a first status does not override the physical device's own state.
func TestReconcilerKeepsAnUnavailableDetectorUnreachableOnItsFirstStatus(t *testing.T) {
	t.Parallel()
	s := newPairedSite(t)
	const addr = "SM0000302"
	dev, status := smokeDetector(addr)
	dev.SetForcedAvailability(hmenum.ForcedDeviceAvailabilityForceFalse)
	s.sync(t, dev)
	status.OnEvent(0)
	if s.bridgedInfo(t, addr).Reachable {
		t.Fatal("a status made a detector reachable whose device the model holds unreachable")
	}
}

// TestReconcilerHearsTheFirstStatusAfterAFirmwareRebuild pins that the
// subscription follows the device the node serves: a firmware update replaces
// the unread detector's device, and the status that arrives then reaches the
// new one.
func TestReconcilerHearsTheFirstStatusAfterAFirmwareRebuild(t *testing.T) {
	t.Parallel()
	s := newPairedSite(t)
	const addr = "SM0000303"
	dev, status := smokeDetector(addr)
	dev.Model = "HmIP-SWSD"
	dev.Firmware().Set(device.FirmwareInfo{Current: "1.0.0"})
	s.sync(t, dev)
	dev.Firmware().Set(device.FirmwareInfo{Current: "1.1.0"})
	s.sync(t, dev)
	// An unchanged sync keeps the entry and its subscription.
	s.sync(t, dev)
	st := s.bridgedInfo(t, addr)
	if st.SoftwareVersionString != "1.1.0" {
		t.Fatalf("SoftwareVersionString = %q, want 1.1.0", st.SoftwareVersionString)
	}
	if st.Reachable {
		t.Fatal("the rebuilt unread detector is served reachable")
	}
	status.OnEvent(0)
	if !s.bridgedInfo(t, addr).Reachable {
		t.Fatal("the first status after the rebuild did not reach the served device")
	}
}

// TestReconcilerCloseEndsItsSubscriptions pins that a closed reconciler, the
// one of an erased node, no longer states anything on a device the model
// still reports on.
func TestReconcilerCloseEndsItsSubscriptions(t *testing.T) {
	t.Parallel()
	s := newPairedSite(t)
	const addr = "SM0000304"
	dev, status := smokeDetector(addr)
	s.sync(t, dev)
	s.rec.Close()
	status.OnEvent(0)
	if s.bridgedInfo(t, addr).Reachable {
		t.Fatal("a closed reconciler still states reachability")
	}
}

// TestReconcilerMakesADetectorUnreachableOnAStatusItCannotRead pins the other
// direction: a value outside the VALUE_LIST is no known state, so it does not
// go on reading as "no smoke".
func TestReconcilerMakesADetectorUnreachableOnAStatusItCannotRead(t *testing.T) {
	t.Parallel()
	s := newPairedSite(t)
	const addr = "SM0000305"
	dev, status := smokeDetector(addr)
	s.sync(t, dev)
	status.OnEvent(0)
	status.OnEvent(9)
	if s.bridgedInfo(t, addr).Reachable {
		t.Fatal("a detector with an unreadable status is served reachable")
	}
	status.OnEvent(1)
	if !s.bridgedInfo(t, addr).Reachable {
		t.Fatal("a readable status after an unreadable one did not make the detector reachable")
	}
}
