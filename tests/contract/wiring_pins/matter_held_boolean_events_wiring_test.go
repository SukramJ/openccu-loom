// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"context"
	"testing"
	"time"

	matterbridge "thingfabric.dev/go-fabric/bridge"
	"thingfabric.dev/go-fabric/bridge/bridgetest"
	bsdef "thingfabric.dev/go-fabric/cluster/spec/booleanstate"
	occdef "thingfabric.dev/go-fabric/cluster/spec/occupancysensing"
	"thingfabric.dev/go-fabric/datatype"
	matterendpoint "thingfabric.dev/go-fabric/endpoint"
	"thingfabric.dev/go-fabric/mdns"
	"thingfabric.dev/go-fabric/surface"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/north/matteradapter"
	loomendpoint "github.com/SukramJ/openccu-loom/internal/store/matterendpoint"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// TestABinaryReadingChangeReachesTheMatterEventLogOnce pins that a contact,
// leak or motion reading's change reaches a commissioner as exactly one
// event: BooleanState StateChange for Contact and Leak, OccupancySensing
// OccupancyChanged for Occupancy.
//
// Nothing in the daemon emits those events. The bridge materialises the
// held servers (go-fabric's measurement.HeldBooleanState and the held
// Occupancy server), which emit on a change of the value they hold, and
// the daemon only feeds the value through its measurement source. A
// second emitter on either side would double every event, a missing one
// would drop them all; neither breaks a build or a read of the attribute.
// So the pin runs the real chain: model DPs, the real store, the real
// constructor and Start path, value updates through the DP.
func TestABinaryReadingChangeReachesTheMatterEventLogOnce(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		channelType string
		parameter   hmenum.Parameter
		cluster     datatype.ClusterID
		event       datatype.EventID
	}{
		{"contact", "SHUTTER_CONTACT", hmenum.ParameterState, bsdef.ClusterID, bsdef.EventStateChange},
		{"leak", "WATER_DETECTION_TRANSMITTER", hmenum.ParameterMoistureDetected, bsdef.ClusterID, bsdef.EventStateChange},
		{"occupancy", "MOTION_DETECTOR", hmenum.ParameterMotion, occdef.ClusterID, occdef.EventOccupancyChanged},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const addr = "BIN0001"
			dev := device.New(device.Config{Address: addr, Name: "Sensor"})
			ch := dev.AddChannel(addr+":1", 1, tc.channelType, hmenum.ParamsetKeyValues)
			dp := generic.NewBinarySensor(generic.Spec{
				Key: hmtypes.DataPointKey{
					InterfaceID:    "iface",
					ChannelAddress: ch.Address,
					ParamsetKey:    hmenum.ParamsetKeyValues,
					Parameter:      string(tc.parameter),
				},
				Descriptor: hmproto.ParameterData{
					Type:       hmenum.ParameterTypeBool,
					Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
				},
			})
			ch.Put(dp)
			dp.OnEvent(false) // the reading the CCU reported before the bridge came up

			bridge := startBinaryReadingBridge(t, dev)
			ep := onlyBridgedEndpoint(t, bridge)
			count := func() int { return len(bridge.EventLog().Query(ep, tc.cluster, tc.event, 0)) }
			if got := count(); got != 0 {
				t.Fatalf("events on endpoint %d before any change = %d, want 0", ep, got)
			}

			for i, step := range []struct {
				value bool
				want  int
			}{
				{true, 1},  // a change: one event
				{true, 1},  // the same value again: none
				{false, 2}, // a change back: one more
			} {
				dp.OnEvent(step.value)
				if got := count(); got != step.want {
					t.Fatalf("after update %d (value %v) the event log holds %d events of cluster 0x%04X event 0x%02X on endpoint %d, want %d — "+
						"a change of the reading must reach a commissioner exactly once",
						i+1, step.value, got, tc.cluster, tc.event, ep, step.want)
				}
			}
		})
	}
}

// startBinaryReadingBridge builds and starts a bridge over dev through the
// composition the root performs (cmd/openccu-loom/daemon_matter.go): the
// daemon's assembler describes the device, the endpoint assembler turns
// that into the topology the bridge serves.
func startBinaryReadingBridge(t *testing.T, dev *device.Device) *matterbridge.Bridge {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	db, err := sqlite.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	assembler := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil)
	inner, err := matterendpoint.New(loomendpoint.New(db), matterendpoint.Config{Version: interfaces.MatterProfile(), VendorID: 0x1234, ProductID: 0x5678}, nil)
	if err != nil {
		t.Fatalf("endpoint.New: %v", err)
	}
	snapshotter := func(ctx context.Context) (*matterendpoint.Topology, error) {
		described, err := assembler.DescribeDevices(ctx, []matteradapter.DeviceSnapshot{{CentralName: "ccu1", Devices: []*device.Device{dev}}})
		if err != nil {
			return nil, err
		}
		snaps := make([]matterendpoint.Snapshot, 0, len(described))
		for _, d := range described {
			snaps = append(snaps, matterendpoint.Snapshot{Scope: d.Scope, Endpoints: endpointSpecs(d.Endpoints)})
		}
		return inner.Assemble(ctx, snaps)
	}
	bridge, err := matterbridge.New(snapshotter, mdns.NewNoop(), matterbridge.Config{Version: interfaces.MatterProfile(), Listen: ":0"}, nil)
	if err != nil {
		t.Fatalf("matterbridge.New: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		_ = bridge.Stop(stopCtx)
	})
	if _, err := bridgetest.AttachRequiredPortsUnenforcedACL(bridge); err != nil {
		t.Fatalf("attach required ports: %v", err)
	}
	if err := bridge.Start(ctx); err != nil {
		t.Fatalf("bridge.Start: %v", err)
	}
	return bridge
}

// onlyBridgedEndpoint returns the one bridged endpoint of the topology:
// the test bridges one device with one reading.
func onlyBridgedEndpoint(t *testing.T, bridge *matterbridge.Bridge) datatype.EndpointNumber {
	t.Helper()
	topo := bridge.Topology()
	if topo == nil {
		t.Fatal("bridge has no topology after Start")
	}
	bridged := topo.Bridged()
	if len(bridged) != 1 {
		t.Fatalf("bridged endpoints = %d, want exactly one for one device with one reading", len(bridged))
	}
	return bridged[0].ID
}
