// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package scenario

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"thingfabric.dev/go-fabric/bridge"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	matterendpoint "thingfabric.dev/go-fabric/endpoint"
	"thingfabric.dev/go-fabric/endpoint/memstore"
	"thingfabric.dev/go-fabric/surface"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/matteradapter"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// scenarioTopology bundles a snapshotter + the notifier sources it
// embeds, keyed by their DataPointKey-string so scenario steps can
// fire a specific source. Used by scenarios that need a real cluster
// server registered through the assembler.
type scenarioTopology struct {
	snapshotter bridge.Snapshotter
	sources     map[string]*scenarioFakeNotifier
}

// newScenarioSnapshotter turns a fixed device fleet into the callback
// the bridge holds. The walk is the daemon's own, so the endpoints a
// scenario runs against are described by the same code the daemon uses
// rather than by a harness-local approximation; go-fabric's endpoint
// assembler over the fake store numbers them, as the node's Aggregator
// does in the daemon — the endpoint ids the scenario JSON names (2, 3,
// …) are the ids that assembly allocates.
func newScenarioSnapshotter(snapshots []matteradapter.DeviceSnapshot) (bridge.Snapshotter, *memstore.Store, error) {
	epStore := memstore.New()
	asm := matteradapter.New(matteradapter.Config{IncludeMeasurements: true, Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, slog.New(slog.DiscardHandler))
	inner, err := matterendpoint.New(epStore, matterendpoint.Config{
		Version:   interfaces.MatterProfile(),
		VendorID:  0x1234,
		ProductID: 0x5678,
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, nil, fmt.Errorf("scenario assembler: %w", err)
	}
	return func(ctx context.Context) (*matterendpoint.Topology, error) {
		described, err := asm.DescribeDevices(ctx, snapshots)
		if err != nil {
			return nil, err
		}
		snaps := make([]matterendpoint.Snapshot, 0, len(described))
		for _, d := range described {
			snaps = append(snaps, matterendpoint.Snapshot{Scope: d.Scope, Endpoints: endpointSpecs(d.Endpoints)})
		}
		return inner.Assemble(ctx, snaps)
	}, epStore, nil
}

// scenarioFakeNotifier is a test-only Matter Temperature measurement
// source with a manually-fireable OnMatterValueChanged callback.
type scenarioFakeNotifier struct {
	mu    sync.Mutex
	cbs   []func(context.Context)
	key   hmtypes.DataPointKey
	value float64
}

var (
	_ contract.MeasurementSource      = (*scenarioFakeNotifier)(nil)
	_ contract.FloatMeasurementSource = (*scenarioFakeNotifier)(nil)
	_ contract.ChangeNotifier         = (*scenarioFakeNotifier)(nil)
)

func (n *scenarioFakeNotifier) DataPointKey() hmtypes.DataPointKey { return n.key }
func (n *scenarioFakeNotifier) MatterMeasurementClass() contract.MeasurementClass {
	return contract.MeasurementTemperature
}

func (n *scenarioFakeNotifier) MatterFloatValue(context.Context) (float64, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.value, true
}

func (n *scenarioFakeNotifier) OnMatterValueChanged(cb func(context.Context)) func() {
	if cb == nil {
		return func() {}
	}
	n.mu.Lock()
	n.cbs = append(n.cbs, cb)
	idx := len(n.cbs) - 1
	n.mu.Unlock()
	return func() {
		n.mu.Lock()
		if idx < len(n.cbs) {
			n.cbs[idx] = nil
		}
		n.mu.Unlock()
	}
}

// fire moves the measured value, then dispatches every live subscriber
// callback. Used by the fire_notifier_source step kind to drive the
// production notifier-callback wiring.
//
// The value has to move: since go-fabric v0.2.0 a change notification
// reports only the attributes whose value changed, as matter.js's
// Datasource broadcasts the changed properties alone (go-fabric
// bridge/subscribe.go wireMeasurementNotifier, values.changed()). A real
// source notifies because its value changed; a fire that left 21.0 in
// place would be a notification with nothing to report.
func (n *scenarioFakeNotifier) fire() {
	n.mu.Lock()
	n.value += 0.5
	cbs := append([]func(context.Context){}, n.cbs...)
	n.mu.Unlock()
	for _, cb := range cbs {
		if cb != nil {
			cb(context.Background()) // the fake's own change: no request behind it
		}
	}
}

// topologyRecipes is the registry of named topologies. New recipes
// drop in here without touching the harness wiring.
var topologyRecipes = map[string]func() (*scenarioTopology, error){
	"single_temp_sensor":           buildSingleTempSensorTopology,
	"single_onoff_endpoint_source": buildSingleOnOffEndpointSourceTopology,
	"many_temp_sensors":            buildManyTempSensorsTopology,
	"fabric_scoped_reader":         buildFabricScopedReaderTopology,
	"two_centrals":                 buildTwoCentralsTopology,
}

// buildTwoCentralsTopology lays out two distinct centrals (CCU A and
// CCU B), each carrying one OnOff endpoint source. Used to verify
// cross-CCU isolation: a notifier fire on central A must emit a
// report on A's endpoint only; B's endpoint stays silent.
func buildTwoCentralsTopology() (*scenarioTopology, error) {
	sources := make(map[string]*scenarioFakeNotifier, 2)
	mkCentral := func(centralName, devAddr string, dversInit uint32) *device.Device {
		chAddr := devAddr + ":1"
		src := &scenarioFakeOnOffEndpointSource{
			key: hmtypes.DataPointKey{ChannelAddress: chAddr, Parameter: "STATE"},
		}
		src.dvers.Store(dversInit)
		dev := device.New(device.Config{Address: devAddr, Name: devAddr})
		ch := dev.AddChannel(chAddr, 1, "SWITCH", hmenum.ParamsetKeyValues)
		ch.AttachCalculatedDataPoint(src)
		sources[centralName+"/"+chAddr+"/STATE"] = newOnOffFireAdapter(src)
		return dev
	}
	devA := mkCentral("ccuA", "ONOFFA01", 1)
	devB := mkCentral("ccuB", "ONOFFB01", 1)
	snap, _, err := newScenarioSnapshotter([]matteradapter.DeviceSnapshot{
		{CentralName: "ccuA", Devices: []*device.Device{devA}},
		{CentralName: "ccuB", Devices: []*device.Device{devB}},
	})
	if err != nil {
		return nil, err
	}
	return &scenarioTopology{snapshotter: snap, sources: sources}, nil
}

// scenarioFakeFabricReader is a test-only cluster server whose
// MatterRead answers a fabric-filtered request with the accessing
// fabric of the subject the dispatcher stamped into ctx
// (contract.SubjectOf), as a uint8 attribute value, and every other
// read with a constant sentinel (0xFF). Scenarios then verify the bridge's outbound wire carries
// the FabricIndex specific to the requesting session, locking
// per-fabric projection at scenario level.
type scenarioFakeFabricReader struct {
	key hmtypes.DataPointKey
}

var (
	_ contract.EndpointSource = (*scenarioFakeFabricReader)(nil)
	_ contract.ClusterServer  = (*scenarioFakeFabricReader)(nil)
)

func (n *scenarioFakeFabricReader) DataPointKey() hmtypes.DataPointKey    { return n.key }
func (*scenarioFakeFabricReader) MatterDeviceType() datatype.DeviceTypeID { return 0x010A }
func (n *scenarioFakeFabricReader) MatterClusterServers() []contract.ClusterServer {
	return []contract.ClusterServer{n}
}

func (*scenarioFakeFabricReader) MatterDescribe() contract.ClusterDescription {
	return contract.ClusterDescription{
		ID:         0x0006,
		Attributes: []datatype.AttributeID{0x0000},
		Reportable: []datatype.AttributeID{0x0000},
	}
}

func (*scenarioFakeFabricReader) MatterRead(ctx context.Context, attrID datatype.AttributeID) (any, bool) {
	if attrID != 0x0000 {
		return nil, false
	}
	if fabric, filtered, request := contract.SubjectOf(ctx).FabricView(); request && filtered {
		return uint8(fabric), true
	}
	return uint8(0xFF), true
}

func (*scenarioFakeFabricReader) MatterWrite(_ context.Context, _ datatype.AttributeID, _ any) ([]datatype.AttributeID, error) {
	return nil, nil
}

func (*scenarioFakeFabricReader) MatterInvoke(_ context.Context, _ datatype.CommandID, _ any) (any, error) {
	return nil, nil
}

// buildFabricScopedReaderTopology lays out one bridged endpoint
// whose OnOff cluster server answers with the accessing fabric, so a
// read with FabricFiltered=true and a non-zero FabricIndex can be
// observed to reach the cluster server with the right fabric.
func buildFabricScopedReaderTopology() (*scenarioTopology, error) {
	const (
		devAddr = "FABRIC01"
		chAddr  = "FABRIC01:1"
	)
	src := &scenarioFakeFabricReader{
		key: hmtypes.DataPointKey{ChannelAddress: chAddr, Parameter: "STATE"},
	}
	dev := device.New(device.Config{Address: devAddr, Name: "Fabric-Scoped"})
	ch := dev.AddChannel(chAddr, 1, "SWITCH", hmenum.ParamsetKeyValues)
	ch.AttachCalculatedDataPoint(src)
	snap, _, err := newScenarioSnapshotter([]matteradapter.DeviceSnapshot{
		{CentralName: "ccu1", Devices: []*device.Device{dev}},
	})
	if err != nil {
		return nil, err
	}
	return &scenarioTopology{
		snapshotter: snap,
		// No notifier surface — fabric scenarios drive reads, not echoes.
		sources: map[string]*scenarioFakeNotifier{},
	}, nil
}

// buildManyTempSensorsTopology lays out N=30 bridged Temperature
// sensors on one device. Wildcard subscribes against this topology
// produce hundreds of AttributeReports, overflowing the chunk budget
// many times over — which is what lets a scenario drive more than one
// chunk deterministically and observe the per-chunk handshake.
func buildManyTempSensorsTopology() (*scenarioTopology, error) {
	const n = 30
	dev := device.New(device.Config{Address: "MANYTMP", Name: "Many-Temp"})
	sources := make(map[string]*scenarioFakeNotifier, n)
	for i := range n {
		chAddr := fmt.Sprintf("MANYTMP:%d", i+1)
		src := &scenarioFakeNotifier{
			key:   hmtypes.DataPointKey{ChannelAddress: chAddr, Parameter: "ACTUAL_TEMPERATURE"},
			value: float64(20 + i),
		}
		ch := dev.AddChannel(chAddr, i+1, "WEATHER", hmenum.ParamsetKeyValues)
		ch.AttachCalculatedDataPoint(src)
		sources[chAddr+"/ACTUAL_TEMPERATURE"] = src
	}
	snap, _, err := newScenarioSnapshotter([]matteradapter.DeviceSnapshot{
		{CentralName: "ccu1", Devices: []*device.Device{dev}},
	})
	if err != nil {
		return nil, err
	}
	return &scenarioTopology{snapshotter: snap, sources: sources}, nil
}

// scenarioFakeOnOffEndpointSource is a test-only Custom-DP-style
// endpoint source: it advertises an OnOff cluster and is ALSO a
// ChangeNotifier + ClusterServer + ClusterDataVersion. Mirrors the
// shape a production custom switch presents, so the notifier-cluster
// narrowing path (notifier is the cluster server → narrow to its own
// MatterDescribe().ID) gets exercised at scenario level. Bumps its
// DataVersion on every fire so consecutive fires produce strictly
// increasing wire DataVersion values.
type scenarioFakeOnOffEndpointSource struct {
	key   hmtypes.DataPointKey
	mu    sync.Mutex
	cbs   []func(context.Context)
	on    bool
	dvers atomic.Uint32
}

var (
	_ contract.EndpointSource     = (*scenarioFakeOnOffEndpointSource)(nil)
	_ contract.ClusterServer      = (*scenarioFakeOnOffEndpointSource)(nil)
	_ contract.ChangeNotifier     = (*scenarioFakeOnOffEndpointSource)(nil)
	_ contract.ClusterDataVersion = (*scenarioFakeOnOffEndpointSource)(nil)
)

func (n *scenarioFakeOnOffEndpointSource) DataPointKey() hmtypes.DataPointKey { return n.key }

// MatterDeviceType — OnOffPlugInUnit per matter.js
// packages/node/src/devices/on-off-plug-in-unit.ts.
func (*scenarioFakeOnOffEndpointSource) MatterDeviceType() datatype.DeviceTypeID { return 0x010A }

func (n *scenarioFakeOnOffEndpointSource) MatterClusterServers() []contract.ClusterServer {
	return []contract.ClusterServer{n, &scenarioFakeLevelControlServer{owner: n}}
}

// scenarioFakeLevelControlServer is a sibling cluster server on the
// OnOff endpoint source: implements ClusterServer for LevelControl
// (0x0008). Rejects a nil command-fields payload with a distinct
// error so a dispatch path that loses the TLV struct is attributable
// rather than merely failing.
type scenarioFakeLevelControlServer struct {
	owner *scenarioFakeOnOffEndpointSource
}

var _ contract.ClusterServer = (*scenarioFakeLevelControlServer)(nil)

func (*scenarioFakeLevelControlServer) MatterDescribe() contract.ClusterDescription {
	return contract.ClusterDescription{
		ID:               0x0008,
		Attributes:       []datatype.AttributeID{0x0000, 0xFFFC, 0xFFFD},
		AcceptedCommands: []datatype.CommandID{0x00, 0x04}, // MoveToLevel, MoveToLevelWithOnOff
		Reportable:       []datatype.AttributeID{0x0000},
	}
}

func (l *scenarioFakeLevelControlServer) MatterRead(_ context.Context, attrID datatype.AttributeID) (any, bool) {
	switch attrID {
	case 0x0000:
		l.owner.mu.Lock()
		on := l.owner.on
		l.owner.mu.Unlock()
		if on {
			return uint8(254), true
		}
		return uint8(0), true
	case 0xFFFC:
		return uint32(1), true // OO feature
	case 0xFFFD:
		return uint16(7), true
	}
	return nil, false
}

func (*scenarioFakeLevelControlServer) MatterWrite(_ context.Context, _ datatype.AttributeID, _ any) ([]datatype.AttributeID, error) {
	return nil, nil
}

func (*scenarioFakeLevelControlServer) MatterInvoke(_ context.Context, cmdID datatype.CommandID, fields any) (any, error) {
	if cmdID != 0x00 && cmdID != 0x04 {
		return nil, fmt.Errorf("unknown LevelControl cmd 0x%02X", cmdID)
	}
	if fields == nil {
		// Distinct sentinel so the harness can attribute the bug:
		// the dispatch path lost the command-fields struct before
		// reaching us.
		return nil, errors.New("LevelControl MoveToLevel: command fields are nil (the invoke path dropped the TLV payload)")
	}
	return nil, nil
}

func (*scenarioFakeOnOffEndpointSource) MatterDescribe() contract.ClusterDescription {
	return contract.ClusterDescription{
		ID:               0x0006,
		Attributes:       []datatype.AttributeID{0x0000, 0xFFFC, 0xFFFD},
		AcceptedCommands: []datatype.CommandID{0x00, 0x01, 0x02}, // Off, On, Toggle
		Reportable:       []datatype.AttributeID{0x0000},
	}
}

func (n *scenarioFakeOnOffEndpointSource) MatterRead(_ context.Context, attrID datatype.AttributeID) (any, bool) {
	switch attrID {
	case 0x0000: // OnOff
		n.mu.Lock()
		defer n.mu.Unlock()
		return n.on, true
	case 0xFFFC: // FeatureMap
		return uint32(0), true
	case 0xFFFD: // ClusterRevision
		return uint16(6), true
	}
	return nil, false
}

// MatterWrite applies a controller-driven attribute write. A
// production custom switch translates the write into a CCU SetValue;
// the fake just mutates the boolean and bumps DataVersion so
// subsequent reads / reports observe the new state.
func (n *scenarioFakeOnOffEndpointSource) MatterWrite(_ context.Context, attrID datatype.AttributeID, value any) ([]datatype.AttributeID, error) {
	if attrID != 0x0000 {
		return nil, nil
	}
	on, ok := value.(bool)
	if !ok {
		return nil, nil
	}
	n.mu.Lock()
	changed := n.on != on
	n.on = on
	n.mu.Unlock()
	n.dvers.Add(1)
	if !changed {
		return nil, nil
	}
	return []datatype.AttributeID{attrID}, nil
}

func (*scenarioFakeOnOffEndpointSource) MatterInvoke(_ context.Context, _ datatype.CommandID, _ any) (any, error) {
	return nil, nil
}

func (n *scenarioFakeOnOffEndpointSource) MatterDataVersion() datatype.DataVersion {
	return datatype.DataVersion(n.dvers.Load())
}

func (n *scenarioFakeOnOffEndpointSource) OnMatterValueChanged(cb func(context.Context)) func() {
	if cb == nil {
		return func() {}
	}
	n.mu.Lock()
	n.cbs = append(n.cbs, cb)
	idx := len(n.cbs) - 1
	n.mu.Unlock()
	return func() {
		n.mu.Lock()
		if idx < len(n.cbs) {
			n.cbs[idx] = nil
		}
		n.mu.Unlock()
	}
}

// fire flips the boolean state, bumps the DataVersion, and notifies.
func (n *scenarioFakeOnOffEndpointSource) fire() {
	n.mu.Lock()
	n.on = !n.on
	cbs := append([]func(context.Context){}, n.cbs...)
	n.mu.Unlock()
	n.dvers.Add(1)
	for _, cb := range cbs {
		if cb != nil {
			cb(context.Background()) // the fake's own change: no request behind it
		}
	}
}

// buildSingleOnOffEndpointSourceTopology builds a topology that
// advertises one bridged endpoint with an OnOff-cluster source that
// IS both the notifier and the cluster server.
func buildSingleOnOffEndpointSourceTopology() (*scenarioTopology, error) {
	const (
		devAddr = "ONOFF01"
		chAddr  = "ONOFF01:1"
	)
	src := &scenarioFakeOnOffEndpointSource{
		key: hmtypes.DataPointKey{ChannelAddress: chAddr, Parameter: "STATE"},
	}
	src.dvers.Store(1)
	dev := device.New(device.Config{Address: devAddr, Name: "Fake-OnOff"})
	ch := dev.AddChannel(chAddr, 1, "SWITCH", hmenum.ParamsetKeyValues)
	ch.AttachCalculatedDataPoint(src)

	snap, _, err := newScenarioSnapshotter([]matteradapter.DeviceSnapshot{
		{CentralName: "ccu1", Devices: []*device.Device{dev}},
	})
	if err != nil {
		return nil, err
	}
	return &scenarioTopology{
		snapshotter: snap,
		sources: map[string]*scenarioFakeNotifier{
			// The harness's fire_notifier_source looks up a
			// *scenarioFakeNotifier by key; register a synthetic
			// adapter whose fire() calls the OnOff source's fire
			// rather than widening the sources map to an interface
			// for one recipe.
			chAddr + "/STATE": newOnOffFireAdapter(src),
		},
	}, nil
}

// newOnOffFireAdapter exposes a scenarioFakeOnOffEndpointSource via
// the same fire() entry-point the existing scenarioFakeNotifier uses.
func newOnOffFireAdapter(src *scenarioFakeOnOffEndpointSource) *scenarioFakeNotifier {
	adapter := &scenarioFakeNotifier{
		key:   src.key,
		value: 0,
	}
	adapter.cbs = append(adapter.cbs, func(context.Context) { src.fire() })
	return adapter
}

// resolveTopology returns the scenarioTopology for name, or nil for
// the default empty topology (root + aggregator, no bridged endpoint).
func resolveTopology(name string) (*scenarioTopology, error) {
	if name == "" {
		return nil, nil //nolint:nilnil // the empty topology is deliberately represented by a nil recipe
	}
	build, ok := topologyRecipes[name]
	if !ok {
		return nil, fmt.Errorf("unknown topology %q (have %v)", name, sortedStringKeys(topologyRecipes))
	}
	return build()
}

// buildSingleTempSensorTopology constructs a single-device topology:
// one channel (WEATHER paramset) carrying one Temperature
// measurement source. Assembly produces one bridged endpoint with the
// standard Identify / Descriptor / BridgedDeviceBasicInformation
// scaffolding plus the TemperatureMeasurement cluster.
func buildSingleTempSensorTopology() (*scenarioTopology, error) {
	const (
		devAddr = "TEMPDEV01"
		chAddr  = "TEMPDEV01:1"
	)
	src := &scenarioFakeNotifier{
		key:   hmtypes.DataPointKey{ChannelAddress: chAddr, Parameter: "ACTUAL_TEMPERATURE"},
		value: 21.0,
	}
	dev := device.New(device.Config{Address: devAddr, Name: "Scenario-temp"})
	ch := dev.AddChannel(chAddr, 1, "WEATHER", hmenum.ParamsetKeyValues)
	ch.AttachCalculatedDataPoint(src)

	snap, _, err := newScenarioSnapshotter([]matteradapter.DeviceSnapshot{
		{CentralName: "ccu1", Devices: []*device.Device{dev}},
	})
	if err != nil {
		return nil, err
	}
	return &scenarioTopology{
		snapshotter: snap,
		sources:     map[string]*scenarioFakeNotifier{chAddr + "/ACTUAL_TEMPERATURE": src},
	}, nil
}

// endpointSpecs is the endpoint assembler's input for one described
// scope: each described endpoint's spec.
func endpointSpecs(eps []matteradapter.Endpoint) []matterendpoint.Spec {
	out := make([]matterendpoint.Spec, 0, len(eps))
	for _, e := range eps {
		out = append(out, e.Spec())
	}
	return out
}
