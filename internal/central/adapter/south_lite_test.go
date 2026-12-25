// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

func startTestFake(t *testing.T, opts litefake.Options) *litefake.Fake {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	f, err := litefake.Start(ctx, opts)
	if err != nil {
		t.Fatalf("litefake.Start: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// liteCentralFor is a lite central config pointing at the fake.
func liteCentralFor(t *testing.T, f *litefake.Fake, token string) *config.CentralConfig {
	t.Helper()
	u, err := url.Parse(f.URL())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	host, portStr, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(portStr)
	return &config.CentralConfig{
		Name: "box", Host: host, JSONRPCPort: port, SystemType: hmenum.SystemTypeOpenCCULite,
		APIToken: token, Interfaces: []config.InterfaceSpec{{Name: "HmIP-RF"}, {Name: "BidCos-RF"}},
	}
}

// TestLiteHubPlaneNotOfflineFromCheckrega pins that a lite central's hub
// plane liveness comes from the box's health read. The box answers the
// CCU's readiness CGI with its web UI (200, HTML), which the CCU probe
// classifies as "ReGa not serving" — routed through that probe, every lite
// hub plane would be published offline.
func TestLiteHubPlaneNotOfflineFromCheckrega(t *testing.T) {
	t.Parallel()
	f := startTestFake(t, litefake.Options{})
	cc := liteCentralFor(t, f, litefake.DefaultToken)

	probe := southLivenessFor(cc, nil)
	if probe == nil {
		t.Fatal("a lite central has no liveness probe")
	}
	if got := probe.Probe(context.Background()); got != regaProbeServing {
		t.Errorf("lite liveness = %v, want serving", got)
	}

	// Negative control: the CCU probe against the same box calls it down.
	ccu := *cc
	ccu.SystemType = hmenum.SystemTypeCCU
	ccuProbe := newCCUProfile(&ccu).Liveness()
	if got := ccuProbe.Probe(context.Background()); got != regaProbeNotServing {
		t.Errorf("CCU probe against the box = %v, want not serving (the box serves HTML for checkrega.cgi)", got)
	}
}

func TestLiteFeatureTableCoversEveryKey(t *testing.T) {
	t.Parallel()
	for _, k := range hmenum.AllFeatures() {
		if _, ok := liteFeatureTable[k]; !ok {
			t.Errorf("liteFeatureTable has no row for %s", k)
		}
	}
	if len(liteFeatureTable) != len(hmenum.AllFeatures()) {
		t.Errorf("liteFeatureTable has %d rows for %d features", len(liteFeatureTable), len(hmenum.AllFeatures()))
	}
	every := map[string]bool{
		"*": true, "rpc:admin": true, "meta:write": true, "system:write": true, "power": true, "backup": true,
		"rpc:read": true, "rpc:operate": true, "rpc:configure": true, "meta:read": true, "system:read": true,
	}
	all := liteFeatures(every, logicAbsent)
	for _, k := range []hmenum.Feature{hmenum.FeatureHubSysvars, hmenum.FeatureHubPrograms, hmenum.FeatureDeviceCommunicationTest} {
		if all.Available(k) {
			t.Errorf("%s available on openccu-lite with every scope and no Logic add-on running", k)
		}
	}
	if !all.Available(hmenum.FeatureTaxonomyTree) {
		t.Error("taxonomy.tree must be available on openccu-lite with meta:write")
	}

	// The Logic add-on brings system variables and programs, under the
	// device-control scope (ADR 0097, point 6); the com-test stays ReGa's.
	withLogic := liteFeatures(every, logicRunning)
	for _, k := range []hmenum.Feature{hmenum.FeatureHubSysvars, hmenum.FeatureHubPrograms} {
		if !withLogic.Available(k) {
			t.Errorf("%s not available with the Logic add-on running and every scope", k)
		}
	}
	if withLogic.Available(hmenum.FeatureDeviceCommunicationTest) || withLogic.Available(hmenum.FeatureHubAlarmMessages) {
		t.Error("the Logic add-on must not grant the com-test or alarm messages")
	}
	readOnly := liteFeatures(map[string]bool{"rpc:read": true}, logicRunning)
	if st := readOnly.State(hmenum.FeatureHubSysvars); st.Available || st.Reason != hmenum.FeatureReasonMissingScope || st.Scope != "rpc:operate" {
		t.Errorf("sysvars with rpc:read only = %+v, want missing scope rpc:operate", st)
	}

	// An installed add-on that does not run names itself; a missing scope
	// still wins, since a running add-on would not cure it.
	down := liteFeatures(every, logicDown)
	if st := down.State(hmenum.FeatureHubPrograms); st.Available || st.Reason != hmenum.FeatureReasonAddonNotRunning || st.Addon != "Logic" {
		t.Errorf("programs with the Logic add-on down = %+v, want addon_not_running Logic", st)
	}
	if st := all.State(hmenum.FeatureHubPrograms); st.Reason != hmenum.FeatureReasonNotSupported || st.Addon != "" {
		t.Errorf("programs without the Logic add-on = %+v, want not_supported_by_system", st)
	}
	readOnlyDown := liteFeatures(map[string]bool{"rpc:read": true}, logicDown)
	if st := readOnlyDown.State(hmenum.FeatureHubSysvars); st.Reason != hmenum.FeatureReasonMissingScope {
		t.Errorf("sysvars with rpc:read only and the add-on down = %+v, want missing scope", st)
	}
}

// paramsetOps records the VALUES reads the seeder makes.
type paramsetOps struct {
	fakeOperations
	reads  []string
	values map[string]map[string]any
}

func (p *paramsetOps) GetParamset(_ context.Context, address string, _ hmenum.ParamsetKey) (map[string]any, error) {
	p.reads = append(p.reads, address)
	return p.values[address], nil
}

// TestLiteValueSeederFillsOnlyWhatTheStateStoreLacks pins the seed's
// second step: a channel is read from its VALUES paramset only when it has
// a readable, non-edge-trigger parameter the state store did not deliver,
// and a value the store did deliver is never overwritten by the read.
func TestLiteValueSeederFillsOnlyWhatTheStateStoreLacks(t *testing.T) {
	t.Parallel()
	_, unit := registryWithUnit(t, "box")
	wireID := WireInterfaceID("box", hmenum.InterfaceHmIPRF)
	dev := device.New(device.Config{InterfaceID: wireID, Interface: hmenum.InterfaceHmIPRF, Address: "DEV1", Model: "HmIP-X"})
	dev.AddChannel("DEV1:1", 1, "X", hmenum.ParamsetKeyValues)
	dev.AddChannel("DEV1:2", 2, "X", hmenum.ParamsetKeyValues)
	dev.AddChannel("DEV1:3", 3, "X", hmenum.ParamsetKeyValues)
	unit.ModelRegistry.Put(dev)
	rw := hmenum.OperationsRead | hmenum.OperationsEvent
	reg := hmtypes.ParseWireInterfaceID(wireID)
	// :1 is covered by the store; :2 has a readable parameter the store
	// lacks; :3 has only an edge trigger and a write-only parameter.
	unit.ParamsetReg.Add(reg, "DEV1:1", hmenum.ParamsetKeyValues, hmproto.Paramset{"STATE": {Type: hmenum.ParameterTypeBool, Operations: rw}}, "X")
	unit.ParamsetReg.Add(reg, "DEV1:2", hmenum.ParamsetKeyValues, hmproto.Paramset{
		"STATE":  {Type: hmenum.ParameterTypeBool, Operations: rw},
		"ENERGY": {Type: hmenum.ParameterTypeFloat, Operations: rw},
	}, "X")
	unit.ParamsetReg.Add(reg, "DEV1:3", hmenum.ParamsetKeyValues, hmproto.Paramset{
		"PRESS_SHORT": {Type: hmenum.ParameterTypeAction, Operations: hmenum.OperationsRead | hmenum.OperationsEvent},
		"ON_TIME":     {Type: hmenum.ParameterTypeFloat, Operations: hmenum.OperationsWrite},
	}, "X")

	ops := &paramsetOps{values: map[string]map[string]any{"DEV1:2": {"STATE": false, "ENERGY": 12.5}}}
	set := &liteBackendSet{}
	set.put(hmenum.InterfaceHmIPRF, ops)
	s := &liteValueSeeder{unit: unit, centralName: "box", backends: set, logger: slog.New(slog.DiscardHandler)}
	out := map[string]map[string]any{
		"DEV1:1": {"STATE": true},
		"DEV1:2": {"STATE": true},
	}
	s.fillFromParamsets(context.Background(), hmenum.InterfaceHmIPRF, out)

	if !slices.Equal(ops.reads, []string{"DEV1:2"}) {
		t.Fatalf("VALUES reads = %v, want only DEV1:2", ops.reads)
	}
	if out["DEV1:2"]["STATE"] != true {
		t.Errorf("the paramset read overwrote the state store's STATE: %v", out["DEV1:2"])
	}
	if out["DEV1:2"]["ENERGY"] != 12.5 {
		t.Errorf("ENERGY = %v, want 12.5 from the paramset read", out["DEV1:2"]["ENERGY"])
	}
}

// TestLiteBringUpLoadsMetadataBeforeReturning pins the order the device
// pipeline depends on: the hub bring-up returns with the metadata mirror
// already loaded, so the devices ingested next carry their names from the
// start. A mirror that loaded only in the background would publish every
// device twice — first under its default name, then renamed.
func TestLiteBringUpLoadsMetadataBeforeReturning(t *testing.T) {
	t.Parallel()
	f := startTestFake(t, litefake.Options{Meta: litefake.DefaultMeta()})
	cc := liteCentralFor(t, f, litefake.DefaultToken)
	p, err := newLiteProfile(cc, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("newLiteProfile: %v", err)
	}
	unit, err := central.New(central.Config{Name: cc.Name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	session, err := p.BringUpHub(context.Background(), HubBringUpInput{CC: cc, Unit: unit})
	if err != nil {
		t.Fatalf("BringUpHub: %v", err)
	}
	t.Cleanup(session.Close)
	if got := unit.DeviceDetails.GetName("VCU0000321"); got != "Stehlampe" {
		t.Errorf("name when BringUpHub returned = %q, want Stehlampe", got)
	}
	if got := unit.DeviceDetails.GetChannelRooms("VCU0000321:1"); !slices.Equal(got, []string{"Wohnzimmer"}) {
		t.Errorf("channel rooms when BringUpHub returned = %v, want [Wohnzimmer]", got)
	}
}

// TestLiteValueSeederSparesTheBidCosRadio pins what a full seed may ask a
// BidCos-RF device for. A VALUES read of a value channel there is a
// status request on the air, and one that goes unanswered — the device is
// away, or sleeps and cannot be asked — is the most expensive read there
// is. So the seed reads the value channels of an always-listening device
// that is reachable, and of a device whose receive mode it does not know;
// it leaves a device the box reports unreachable and a device that only
// wakes up alone, and their values arrive with the device's next event.
// Channel 0 costs no frame and is read for all of them. On HmIP-RF the
// interface process answers from its own store, and every channel is
// read.
func TestLiteValueSeederSparesTheBidCosRadio(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		iface hmenum.Interface
		want  []string
	}{
		{hmenum.InterfaceBidCosRF, []string{"AWAY:0", "LISTENS:0", "LISTENS:1", "SLEEPS:0", "UNKNOWN:0", "UNKNOWN:1"}},
		{hmenum.InterfaceHmIPRF, []string{"AWAY:0", "AWAY:1", "LISTENS:0", "LISTENS:1", "SLEEPS:0", "SLEEPS:1", "UNKNOWN:0", "UNKNOWN:1"}},
	} {
		t.Run(string(tc.iface), func(t *testing.T) {
			t.Parallel()
			_, unit := registryWithUnit(t, "box")
			wireID := WireInterfaceID("box", tc.iface)
			reg := hmtypes.ParseWireInterfaceID(wireID)
			rw := hmenum.OperationsRead | hmenum.OperationsEvent
			for addr, rx := range map[string]hmenum.RxMode{
				"LISTENS": hmenum.RxModeAlways,
				"AWAY":    hmenum.RxModeAlways,
				"SLEEPS":  hmenum.RxModeConfig | hmenum.RxModeWakeup,
				"UNKNOWN": hmenum.RxModeUndefined,
			} {
				dev := device.New(device.Config{InterfaceID: wireID, Interface: tc.iface, Address: addr, Model: "X", RxMode: rx})
				for no, suffix := range []string{":0", ":1"} {
					dev.AddChannel(addr+suffix, no, "X", hmenum.ParamsetKeyValues)
					unit.ParamsetReg.Add(reg, addr+suffix, hmenum.ParamsetKeyValues,
						hmproto.Paramset{"LEVEL": {Type: hmenum.ParameterTypeFloat, Operations: rw}}, "X")
				}
				unit.ModelRegistry.Put(dev)
			}
			ops := &paramsetOps{values: map[string]map[string]any{}}
			set := &liteBackendSet{}
			set.put(tc.iface, ops)
			s := &liteValueSeeder{unit: unit, centralName: "box", backends: set, logger: slog.New(slog.DiscardHandler)}
			// What the state store delivered: who is unreachable, nothing else.
			out := map[string]map[string]any{
				"AWAY:0":    {"UNREACH": true},
				"LISTENS:0": {"UNREACH": false},
				"SLEEPS:0":  {"UNREACH": false},
			}
			s.fillFromParamsets(context.Background(), tc.iface, out)
			slices.Sort(ops.reads)
			if !slices.Equal(ops.reads, tc.want) {
				t.Errorf("VALUES reads on %s = %v,\nwant %v", tc.iface, ops.reads, tc.want)
			}
		})
	}
}
