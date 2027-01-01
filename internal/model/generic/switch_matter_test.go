// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package generic

import (
	"context"
	"errors"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/cluster/onoff"
	onoffspec "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	fabricdevice "thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/surface"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

func TestSwitchMatter_EligibleOnlyForState(t *testing.T) {
	t.Parallel()
	if !matterGenericSwitchEligible(hmenum.ParameterState) {
		t.Error("STATE should be eligible")
	}
	if matterGenericSwitchEligible(hmenum.ParameterOnTime) {
		t.Error("ON_TIME should not be eligible")
	}
}

func TestSwitchMatter_MatterDeviceType(t *testing.T) {
	t.Parallel()
	s := NewSwitch(baseCfg(hmenum.ParameterState, hmenum.ParameterTypeBool,
		hmenum.OperationsRead|hmenum.OperationsWrite))
	if got := s.MatterDeviceType(); got != fabricdevice.OnOffPlugInUnitID {
		t.Errorf("MatterDeviceType: got 0x%04X, want 0x%04X", got, fabricdevice.OnOffPlugInUnitID)
	}
}

// matterOnOffServer is what these tests read from the switch's OnOff
// server: the cluster surface, its data version and its lists.
type matterOnOffServer interface {
	contract.ClusterServer
	contract.ClusterDataVersion
}

// matterSwitchDevice returns the device a switch projects.
func matterSwitchDevice(t *testing.T, s *Switch) *fabricdevice.Device {
	t.Helper()
	d, err := s.MatterDevice(context.Background(), interfaces.MatterDeviceRequest{Options: fabricdevice.Options{Surface: surface.Policies{Version: interfaces.MatterVersion}, StableKey: fabricdevice.StringKey("switch"), Name: "switch"}})
	if err != nil {
		t.Fatalf("MatterDevice: %v", err)
	}
	if d == nil {
		t.Fatal("MatterDevice: a STATE switch must project a device")
	}
	return d
}

// matterOnOffOf returns the OnOff server of d.
func matterOnOffOf(t *testing.T, d *fabricdevice.Device) matterOnOffServer {
	t.Helper()
	srv, ok := d.Server(onoffspec.ClusterID).(matterOnOffServer)
	if !ok {
		t.Fatalf("OnOff server is %T, want a server with data version and lists", d.Server(onoffspec.ClusterID))
	}
	return srv
}

// matterSwitch builds a writable STATE switch and returns it with its
// OnOff server and the stub writer behind the Sink.
func matterSwitch(t *testing.T) (*Switch, matterOnOffServer, *stubWriter) {
	t.Helper()
	s := NewSwitch(baseCfg(hmenum.ParameterState, hmenum.ParameterTypeBool,
		hmenum.OperationsRead|hmenum.OperationsWrite|hmenum.OperationsEvent))
	w := &stubWriter{}
	s.Writer = w
	return s, matterOnOffOf(t, matterSwitchDevice(t, s)), w
}

func TestSwitchMatter_MatterDevice_ServesOnOff(t *testing.T) {
	t.Parallel()
	_, srv, _ := matterSwitch(t)
	if srv.MatterDescribe().ID != onoffspec.ClusterID {
		t.Fatalf("cluster id = 0x%04X, want OnOff 0x%04X", srv.MatterDescribe().ID, onoffspec.ClusterID)
	}
}

func TestSwitchMatter_MatterDevice_BuiltOncePerSwitch(t *testing.T) {
	t.Parallel()
	s := NewSwitch(baseCfg(hmenum.ParameterState, hmenum.ParameterTypeBool, hmenum.OperationsRead|hmenum.OperationsWrite))
	d := matterSwitchDevice(t, s)
	if again := matterSwitchDevice(t, s); again != d {
		t.Fatalf("a second MatterDevice call returned a different device (%p vs %p); the bridge keeps the servers it serves across reassemblies, so it must be the same one", again, d)
	}
}

func TestSwitchMatter_MatterDevice_NonState_ReturnsNil(t *testing.T) {
	t.Parallel()
	s := NewSwitch(baseCfg(hmenum.ParameterOnTime, hmenum.ParameterTypeBool,
		hmenum.OperationsRead|hmenum.OperationsWrite))
	if d, err := s.MatterDevice(context.Background(), interfaces.MatterDeviceRequest{}); d != nil || err != nil {
		t.Errorf("MatterDevice with ON_TIME: want (nil, nil), got (%v, %v)", d, err)
	}
}

func TestSwitchMatter_MatterDevice_Nil(t *testing.T) {
	t.Parallel()
	var s *Switch
	if d, err := s.MatterDevice(context.Background(), interfaces.MatterDeviceRequest{}); d != nil || err != nil {
		t.Errorf("nil switch: MatterDevice must return (nil, nil), got (%v, %v)", d, err)
	}
}

func TestSwitchMatter_OnOffStartsFalseWhileUnobserved(t *testing.T) {
	t.Parallel()
	_, srv, _ := matterSwitch(t)
	if v, ok := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); !ok || v != false {
		t.Errorf("unobserved: want (false, true), got (%v, %v)", v, ok)
	}
}

func TestSwitchMatter_OnOffStartsFromTheObservedState(t *testing.T) {
	t.Parallel()
	s := NewSwitch(baseCfg(hmenum.ParameterState, hmenum.ParameterTypeBool, hmenum.OperationsRead|hmenum.OperationsEvent))
	s.OnEvent(true)
	srv := matterOnOffOf(t, matterSwitchDevice(t, s))
	if v, ok := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); !ok || v != true {
		t.Errorf("observed true before the server was built: want (true, true), got (%v, %v)", v, ok)
	}
}

func TestSwitchMatter_ConfirmedStateReachesTheServerWithoutAWrite(t *testing.T) {
	t.Parallel()
	s, srv, w := matterSwitch(t)
	before := srv.MatterDataVersion()
	// A CCU echo (wall switch, program): the confirmed-update hook stores
	// it through Server.Set — no Sink call, so no CCU write.
	s.OnEvent(true)
	if v, _ := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); v != true {
		t.Fatalf("OnOff after confirmed STATE=true: got %v, want true", v)
	}
	if n := len(w.calls); n != 0 {
		t.Fatalf("a confirmed CCU update must not write back: %d write(s)", n)
	}
	if after := srv.MatterDataVersion(); after == before {
		t.Errorf("data version did not advance on a confirmed change (%d)", after)
	}
}

func TestSwitchMatter_FeatureMapAdvertisesLighting(t *testing.T) {
	t.Parallel()
	_, srv, _ := matterSwitch(t)
	v, ok := srv.MatterRead(context.Background(), 0xFFFC)
	if !ok || v != uint32(onoffspec.FeatureLighting) {
		t.Errorf("FeatureMap: want (0x%02X, true), got (%v, %v)", onoffspec.FeatureLighting, v, ok)
	}
	if v, ok := srv.MatterRead(context.Background(), 0xFFFD); !ok || v != onoffspec.Definition(interfaces.MatterProfile()).Revision {
		t.Errorf("ClusterRevision: want (%v, true), got (%v, %v)", onoffspec.Definition(interfaces.MatterProfile()).Revision, v, ok)
	}
}

func TestSwitchMatter_OnOffAttributeIsNotWritable(t *testing.T) {
	t.Parallel()
	_, srv, w := matterSwitch(t)
	if _, err := srv.MatterWrite(context.Background(), onoffspec.AttrOnOff, true); err == nil {
		t.Fatal("OnOff carries access R V (matter.js on-off.element.ts); a write must be refused")
	}
	if len(w.calls) != 0 {
		t.Fatalf("a refused attribute write must not reach the CCU: %d write(s)", len(w.calls))
	}
}

func TestSwitchMatter_LTWritesAcceptDecodedUint64(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cases := []struct {
		name  string
		attr  datatype.AttributeID
		write any
		want  any
	}{
		{"OnTime", onoffspec.AttrOnTime, uint64(42), uint16(42)},
		{"OffWaitTime", onoffspec.AttrOffWaitTime, uint64(7), uint16(7)},
		{"StartUpOnOff", onoffspec.AttrStartUpOnOff, uint64(1), uint8(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, srv, _ := matterSwitch(t)
			if _, err := srv.MatterWrite(ctx, tc.attr, tc.write); err != nil {
				t.Fatalf("write %s: %v", tc.name, err)
			}
			if v, _ := srv.MatterRead(context.Background(), tc.attr); v != tc.want {
				t.Errorf("%s after write: got %v (%T), want %v", tc.name, v, v, tc.want)
			}
		})
	}
}

func TestSwitchMatter_CommandsReachTheCCUThroughTheSink(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := []struct {
		name string
		cmd  datatype.CommandID
		want bool
	}{
		{"On", onoffspec.CmdOn, true},
		{"Off", onoffspec.CmdOff, false},
		{"OffWithEffect", onoffspec.CmdOffWithEffect, false},
		{"OnWithRecallGlobalScene", onoffspec.CmdOnWithRecallGlobalScene, true},
		{"Toggle from unobserved", onoffspec.CmdToggle, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, srv, w := matterSwitch(t)
			if _, err := srv.MatterInvoke(ctx, tc.cmd, nil); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			if len(w.calls) != 1 {
				t.Fatalf("%s: %d CCU write(s), want exactly one", tc.name, len(w.calls))
			}
			c := w.calls[0]
			if c.param != hmenum.ParameterState || c.value != tc.want || c.priority != matterDispatchPriority {
				t.Errorf("%s wrote %+v, want STATE=%v at priority %v", tc.name, c, tc.want, matterDispatchPriority)
			}
			if v, _ := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); v != tc.want {
				t.Errorf("%s: OnOff = %v after the accepted command, want %v", tc.name, v, tc.want)
			}
		})
	}
}

func TestSwitchMatter_ToggleFromOnWritesOff(t *testing.T) {
	t.Parallel()
	s, srv, w := matterSwitch(t)
	s.OnEvent(true)
	if _, err := srv.MatterInvoke(context.Background(), onoffspec.CmdToggle, nil); err != nil {
		t.Fatalf("Toggle: %v", err)
	}
	if len(w.calls) != 1 || w.calls[0].value != false {
		t.Fatalf("Toggle from on must write STATE=false once, got %+v", w.calls)
	}
}

func TestSwitchMatter_RefusedWriteKeepsTheAttribute(t *testing.T) {
	t.Parallel()
	_, srv, w := matterSwitch(t)
	w.err = errors.New("radio busy")
	if _, err := srv.MatterInvoke(context.Background(), onoffspec.CmdOn, nil); err == nil {
		t.Fatal("a failed CCU write must answer the command with an error")
	}
	if v, _ := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); v != false {
		t.Errorf("OnOff after a refused On: got %v, want the CCU's value false", v)
	}
}

func TestSwitchMatter_OnWithTimedOffSwitchesOffAfterOnTime(t *testing.T) {
	t.Parallel()
	_, srv, w := matterSwitch(t)
	// OnTime is in tenths of a second; the stack ticks every 100 ms
	// (OnOffServer.ts:102) and its off reaches the Sink.
	if _, err := srv.MatterInvoke(context.Background(), onoffspec.CmdOnWithTimedOff, onoffspec.OnWithTimedOffRequest{OnTime: 2}); err != nil {
		t.Fatalf("OnWithTimedOff: %v", err)
	}
	if v, _ := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); v != true {
		t.Fatalf("OnOff right after OnWithTimedOff: got %v, want true", v)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		n := len(w.calls)
		w.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.calls) != 2 || w.calls[0].value != true || w.calls[1].value != false {
		t.Fatalf("timed on must write STATE=true then STATE=false, got %+v", w.calls)
	}
	// The attribute is stored once the Sink returned: wait for it as for
	// the write, so a loaded runner does not read it in between.
	for time.Now().Before(deadline) {
		if v, _ := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); v == false {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if v, _ := srv.MatterRead(context.Background(), onoffspec.AttrOnOff); v != false {
		t.Errorf("OnOff after the countdown: got %v, want false", v)
	}
}

func TestSwitchMatter_UnknownCommandIsRejected(t *testing.T) {
	t.Parallel()
	_, srv, _ := matterSwitch(t)
	if _, err := srv.MatterInvoke(context.Background(), 0xFF, nil); err == nil {
		t.Fatal("unknown command: expected error")
	}
}

func TestSwitchMatter_AdvertisedListsAreTheLightingSet(t *testing.T) {
	t.Parallel()
	_, srv, _ := matterSwitch(t)
	if got, want := srv.MatterDescribe().Attributes, onoff.LightingAttributes(interfaces.MatterProfile()); !equalIDs(got, want) {
		t.Errorf("MatterAttributes() = %#x, want the LT set %#x", got, want)
	}
	if got, want := srv.MatterDescribe().AcceptedCommands, onoff.LightingCommands(interfaces.MatterProfile()); !equalIDs(got, want) {
		t.Errorf("MatterAcceptedCommands() = %#x, want the LT set %#x", got, want)
	}
	if len(srv.MatterDescribe().GeneratedCommands) != 0 {
		t.Error("OnOff commands carry no response payload")
	}
}
