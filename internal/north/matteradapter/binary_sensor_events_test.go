// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package matteradapter_test

import (
	"testing"
	"time"

	booleanstatedef "thingfabric.dev/go-fabric/cluster/spec/booleanstate"
	occupancydef "thingfabric.dev/go-fabric/cluster/spec/occupancysensing"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestBinarySensorEventsOncePerChange pins what a controller sees of a
// Contact, Leak or Occupancy reading over the wire: one StateChange or
// OccupancyChanged event per change of the reading, none for a reading
// that repeats the held value. go-fabric's held servers emit the event on
// a change of the attribute they hold, and the bridge no longer emits it
// itself; a second emitter on either side shows here as two events for
// one change, a lost one as none.
func TestBinarySensorEventsOncePerChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		addr        string
		channelType string
		param       hmenum.Parameter
		cluster     datatype.ClusterID
		event       datatype.EventID
	}{
		{"contact", "BS0000201", "SHUTTER_CONTACT", hmenum.ParameterState, booleanstatedef.ClusterID, booleanstatedef.EventStateChange},
		{"leak", "BS0000202", "WATER_DETECTION", hmenum.ParameterMoistureDetected, booleanstatedef.ClusterID, booleanstatedef.EventStateChange},
		{"occupancy", "BS0000203", "MOTION_DETECTOR", hmenum.ParameterMotion, occupancydef.ClusterID, occupancydef.EventOccupancyChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newPairedSite(t)
			dev := device.New(device.Config{Address: tc.addr, Name: tc.name})
			ch := dev.AddChannel(tc.addr+":1", 1, tc.channelType, hmenum.ParamsetKeyValues)
			sensor := generic.NewBinarySensor(generic.Spec{
				Key: hmtypes.DataPointKey{
					InterfaceID:    "iface",
					ChannelAddress: ch.Address,
					ParamsetKey:    hmenum.ParamsetKeyValues,
					Parameter:      string(tc.param),
				},
				Descriptor: hmproto.ParameterData{
					Type:       hmenum.ParameterTypeBool,
					Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
				},
			})
			ch.Put(sensor)
			sensor.OnEvent(false)
			s.sync(t, dev)

			path := client.EventPath{
				Endpoint: s.endpointOf(t, tc.addr), HasEndpoint: true,
				Cluster: tc.cluster, HasCluster: true,
				Event: tc.event, HasEvent: true,
			}
			count := func() int {
				t.Helper()
				events, err := fabrictest.Events(s.ctx, s.pair, path)
				if err != nil {
					t.Fatalf("read events: %v", err)
				}
				return len(events)
			}
			base := count()

			want, prev := base, false
			for i, v := range []bool{true, true, false, false, true} {
				changed := v != prev
				prev = v
				sensor.OnEvent(v)
				if changed {
					want++
				}
				deadline := time.Now().Add(5 * time.Second)
				for count() < want && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				if got := count(); got != want {
					t.Fatalf("after reading %d (%v, change=%v): %d events, want %d — one per change of the reading", i, v, changed, got-base, want-base)
				}
			}
		})
	}
}
