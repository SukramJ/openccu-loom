// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// TestFirmwareRefreshReachesWebSocketClients drives the path a firmware
// change takes in a running daemon: the description refresh applies the
// CCU's firmware fields to the model, and the started event bridge turns the
// change into a `device.firmware_changed` frame on the device's lifecycle
// topic. A change of the update state and the offered version alone must
// reach the client too, since the update entity shows both. A refresh that
// changes nothing sends no frame, the negative control.
func TestFirmwareRefreshReachesWebSocketClients(t *testing.T) {
	t.Parallel()

	c, err := central.New(central.Config{Name: "ccu-fw-ws"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("register: %v", err)
	}
	c.MarkSouthboundReady()
	dev := device.New(device.Config{
		InterfaceID: "HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
		Address:     "0009ABCD",
		Model:       "HmIP-PSM",
		Firmware:    device.FirmwareInfo{Current: "1.4.10", Available: "1.4.10", Updatable: true, UpdateState: hmenum.DeviceFirmwareStateUpToDate},
	})
	c.ModelRegistry.Put(dev)

	hub := ws.NewHub()
	eb := NewEventBridge(reg, hub, nil)
	eb.Start(context.Background())
	t.Cleanup(eb.Stop)

	frames := func() []ws.Event {
		eb.Flush()
		var out []ws.Event
		for _, e := range hub.Replay(0, nil).Events {
			if e.Type == string(hmevent.EventTypeDeviceFirmwareChanged) {
				out = append(out, e)
			}
		}
		return out
	}

	// The same record again: nothing moved, no frame.
	c.DescRegistry.Put(wireHmIPRF, hmproto.DeviceDescription{
		Address: "0009ABCD", Type: "HmIP-PSM",
		Firmware: "1.4.10", AvailableFirmware: "1.4.10", FirmwareUpdateState: "UP_TO_DATE",
	})
	applyFirmwareFromDescriptions(c)
	if got := frames(); len(got) != 0 {
		t.Fatalf("%d firmware frame(s) for a refresh that changed nothing: %+v", len(got), got)
	}

	// The CCU offers a newer version: state and available version move.
	c.DescRegistry.Put(wireHmIPRF, hmproto.DeviceDescription{
		Address: "0009ABCD", Type: "HmIP-PSM",
		Firmware: "1.4.10", AvailableFirmware: "1.6.0", FirmwareUpdateState: "READY_FOR_UPDATE",
	})
	applyFirmwareFromDescriptions(c)
	got := frames()
	if len(got) != 1 {
		t.Fatalf("%d firmware frame(s) after the CCU offered 1.6.0, want 1", len(got))
	}
	e := got[0]
	if e.Topic != ws.DeviceLifecycleTopic("0009ABCD") {
		t.Errorf("topic = %q, want the device's lifecycle topic", e.Topic)
	}
	p, ok := e.Payload.(ws.DeviceFirmwareChangedPayload)
	if !ok {
		t.Fatalf("payload = %T, want ws.DeviceFirmwareChangedPayload", e.Payload)
	}
	wantPrev := device.FirmwareInfo{Current: "1.4.10", Available: "1.4.10", Updatable: true, UpdateState: hmenum.DeviceFirmwareStateUpToDate}
	wantCur := device.FirmwareInfo{Current: "1.4.10", Available: "1.6.0", Updatable: true, UpdateState: hmenum.DeviceFirmwareStateReadyForUpdate}
	if p.Central != "ccu-fw-ws" || p.InterfaceID != "HmIP-RF" || p.DeviceAddress != "0009ABCD" ||
		p.Previous != wantPrev || p.Current != wantCur {
		t.Errorf("payload = %+v, want ccu-fw-ws/HmIP-RF/0009ABCD %+v → %+v", p, wantPrev, wantCur)
	}

	// The update installs: the installed version moves.
	c.DescRegistry.Put(wireHmIPRF, hmproto.DeviceDescription{
		Address: "0009ABCD", Type: "HmIP-PSM",
		Firmware: "1.6.0", AvailableFirmware: "1.6.0", FirmwareUpdateState: "UP_TO_DATE",
	})
	applyFirmwareFromDescriptions(c)
	if got := frames(); len(got) != 2 {
		t.Fatalf("%d firmware frame(s) after the update installed, want 2", len(got))
	} else if p, _ := got[1].Payload.(ws.DeviceFirmwareChangedPayload); p.Current.Current != "1.6.0" || p.Previous.Current != "1.4.10" {
		t.Errorf("second payload = %+v, want installed 1.4.10 → 1.6.0", p)
	}
}
