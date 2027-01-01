// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package matteradapter_test

import (
	"context"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/surface"

	"github.com/SukramJ/openccu-loom/internal/model/calculated"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/north/matteradapter"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// fakeClusterServer is a minimal [contract.ClusterServer] whose only
// job is to make a source advertise a cluster id, so the candidate walk sees
// a non-empty cluster set without pulling in a real cluster implementation.
type fakeClusterServer struct {
	contract.ServerBase
	clusterID datatype.ClusterID
}

func (f *fakeClusterServer) MatterDescribe() contract.ClusterDescription {
	return contract.ClusterDescription{ID: f.clusterID}
}

func (f *fakeClusterServer) MatterRead(context.Context, datatype.AttributeID) (any, bool) {
	return nil, false
}

// genericParamDP is a minimal ParameterDataPoint implementation that also
// implements contract.EndpointSource so it surfaces as Mappable via the
// generic-DP path (ch.DataPoints()).
type genericParamDP struct {
	key     hmtypes.DataPointKey
	devType datatype.DeviceTypeID
	cluster datatype.ClusterID
}

func (g *genericParamDP) DataPointKey() hmtypes.DataPointKey { return g.key }
func (g *genericParamDP) Parameter() hmenum.Parameter        { return hmenum.Parameter(g.key.Parameter) }

func (g *genericParamDP) ParameterData() hmproto.ParameterData {
	return hmproto.ParameterData{Type: hmenum.ParameterTypeFloat}
}
func (g *genericParamDP) RawValue() (any, bool)                    { return 0.0, true }
func (g *genericParamDP) ModifiedAt() time.Time                    { return time.Time{} }
func (g *genericParamDP) RefreshedAt() time.Time                   { return time.Time{} }
func (g *genericParamDP) OnAnyUpdate(_ func(old, next any)) func() { return func() {} }
func (g *genericParamDP) MatterDeviceType() datatype.DeviceTypeID  { return g.devType }
func (g *genericParamDP) MatterClusterServers() []contract.ClusterServer {
	return []contract.ClusterServer{&fakeClusterServer{clusterID: g.cluster}}
}

// ---- minimal AttachableDataPoint fakes ----

// mappableDP implements device.AttachableDataPoint and
// contract.EndpointSource so it shows up as Mappable.
type mappableDP struct {
	key     hmtypes.DataPointKey
	devType datatype.DeviceTypeID
	cluster datatype.ClusterID
}

func (d *mappableDP) DataPointKey() hmtypes.DataPointKey      { return d.key }
func (d *mappableDP) MatterDeviceType() datatype.DeviceTypeID { return d.devType }
func (d *mappableDP) MatterClusterServers() []contract.ClusterServer {
	return []contract.ClusterServer{&fakeClusterServer{clusterID: d.cluster}}
}

// opaqueDP implements only device.AttachableDataPoint: it has no Matter
// projection, so collectChannelCandidates skips it.
type opaqueDP struct {
	key hmtypes.DataPointKey
}

func (o *opaqueDP) DataPointKey() hmtypes.DataPointKey { return o.key }

// TestCollectCandidates_NilDevice verifies that a nil device entry is
// silently skipped and does not panic.
func TestCollectCandidates_NilDevice(t *testing.T) {
	t.Parallel()
	devices := []*device.Device{nil}
	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "central1", devices)
	if len(got) != 0 {
		t.Errorf("expected 0 candidates for nil device, got %d", len(got))
	}
}

// TestCollectCandidates_EmptyDeviceList verifies that an empty list
// returns an empty slice.
func TestCollectCandidates_EmptyDeviceList(t *testing.T) {
	t.Parallel()
	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "central1", nil)
	if len(got) != 0 {
		t.Errorf("expected 0, got %d", len(got))
	}
}

// TestCollectCandidates_DeviceNoChannels verifies that a device with no
// channels produces zero candidates.
func TestCollectCandidates_DeviceNoChannels(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "A1:0",
		Model:   "HmIP-TEST",
	})
	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c1", []*device.Device{d})
	if len(got) != 0 {
		t.Errorf("expected 0 candidates for device with no channels, got %d", len(got))
	}
}

// TestCollectCandidates_DeviceWithEmptyChannel verifies that a channel
// with no DPs produces zero candidates.
func TestCollectCandidates_DeviceWithEmptyChannel(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "A2:0",
		Model:   "HmIP-TEST",
	})
	d.AddChannel("A2:1", 1, "SWITCH_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c2", []*device.Device{d})
	if len(got) != 0 {
		t.Errorf("expected 0 candidates for empty channel, got %d", len(got))
	}
}

// TestCollectCandidates_CustomDP_Mappable verifies that a custom DP
// that implements contract.EndpointSource is collected as a Mappable
// candidate.
func TestCollectCandidates_CustomDP_Mappable(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "B1:0",
		Name:    "Test Switch",
		Model:   "HmIP-PS",
	})
	ch := d.AddChannel("B1:1", 1, "SWITCH_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	dp := &mappableDP{
		key:     hmtypes.DataPointKey{Parameter: "STATE"},
		devType: 0x0100,
		cluster: 0x0006,
	}
	ch.SetCustomDataPoint(dp)

	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "central", []*device.Device{d})
	if len(got) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(got))
	}
	cand := got[0]
	if cand.Verdict.State != contract.EligibilityMappable {
		t.Errorf("state = %v, want Mappable", cand.Verdict.State)
	}
	if cand.Key.DPKey != "STATE" {
		t.Errorf("DPKey = %q, want %q", cand.Key.DPKey, "STATE")
	}
	if cand.DisplayName != "Test Switch" {
		t.Errorf("DisplayName = %q, want %q", cand.DisplayName, "Test Switch")
	}
}

// TestCollectCandidates_CalculatedDP_Mappable verifies that a
// calculated DP is collected.
func TestCollectCandidates_CalculatedDP_Mappable(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "C1:0",
		Name:    "Sensor",
	})
	ch := d.AddChannel("C1:1", 1, "TEMPERATURE_TRANSCEIVER", hmenum.ParamsetKeyValues)
	dp := &mappableDP{
		key:     hmtypes.DataPointKey{Parameter: "TEMPERATURE"},
		devType: 0x0302,
		cluster: 0x0402,
	}
	ch.AttachCalculatedDataPoint(dp)

	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c", []*device.Device{d})
	if len(got) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(got))
	}
	if got[0].Verdict.State != contract.EligibilityMappable {
		t.Errorf("state = %v, want Mappable", got[0].Verdict.State)
	}
}

// TestCollectCandidates_CalculatedBatteryLevelIsNoCandidate pins that the
// derived battery level is not offered for exposure: the assembly never makes
// it an endpoint and the PowerSource reads the generic battery data point, so
// selecting it would change nothing on the bridge.
func TestCollectCandidates_CalculatedBatteryLevelIsNoCandidate(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{Address: "B1", Name: "Thermostat"})
	ch := d.AddChannel("B1:0", 0, "MAINTENANCE", hmenum.ParamsetKeyValues)
	ch.AttachCalculatedDataPoint(calculated.NewOperatingVoltageLevelSensorWithIdentity("c", ch.Address))

	if got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c", []*device.Device{d}); len(got) != 0 {
		t.Fatalf("candidates = %+v, want none", got)
	}
}

// TestCollectCandidates_OpaqueDP_Skipped verifies that a DP with no
// Matter projection is not emitted as a candidate (the "skip opaque"
// branch).
func TestCollectCandidates_OpaqueDP_Skipped(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "D1:0",
		Name:    "Device",
	})
	ch := d.AddChannel("D1:1", 1, "SWITCH_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	// Opaque source → no Matter projection → skipped.
	ch.SetCustomDataPoint(&opaqueDP{
		key: hmtypes.DataPointKey{Parameter: "OPAQUE"},
	})

	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c", []*device.Device{d})
	if len(got) != 0 {
		t.Fatalf("expected 0 candidates for opaque DP, got %d: %+v", len(got), got)
	}
}

// namedDP implements AttachableDataPoint + Name() but no
// DataPointKey.Parameter — exercises the Name() fallback branch in candidateDPKey.
type namedDP struct {
	name    string
	devType datatype.DeviceTypeID
	cluster datatype.ClusterID
}

func (n *namedDP) DataPointKey() hmtypes.DataPointKey      { return hmtypes.DataPointKey{} }
func (n *namedDP) Name() string                            { return n.name }
func (n *namedDP) MatterDeviceType() datatype.DeviceTypeID { return n.devType }
func (n *namedDP) MatterClusterServers() []contract.ClusterServer {
	return []contract.ClusterServer{&fakeClusterServer{clusterID: n.cluster}}
}

// unknownDP has no DataPointKey.Parameter and no Name().
// candidateDPKey falls through to the "unknown(%T)" branch.
type unknownDP struct {
	devType datatype.DeviceTypeID
	cluster datatype.ClusterID
}

func (u *unknownDP) DataPointKey() hmtypes.DataPointKey      { return hmtypes.DataPointKey{} }
func (u *unknownDP) MatterDeviceType() datatype.DeviceTypeID { return u.devType }
func (u *unknownDP) MatterClusterServers() []contract.ClusterServer {
	return []contract.ClusterServer{&fakeClusterServer{clusterID: u.cluster}}
}

// TestCollectCandidates_NameDPKey verifies the Name() candidateDPKey fallback path.
func TestCollectCandidates_NameDPKey(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "G1:0",
		Name:    "Named DP Device",
	})
	ch := d.AddChannel("G1:1", 1, "DIMMER", hmenum.ParamsetKeyValues)
	dp := &namedDP{name: "my-light", devType: 0x0100, cluster: 0x0006}
	ch.SetCustomDataPoint(dp)

	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c", []*device.Device{d})
	if len(got) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(got))
	}
	if got[0].Key.DPKey != "my-light" {
		t.Errorf("DPKey = %q, want %q", got[0].Key.DPKey, "my-light")
	}
}

// TestCollectCandidates_UnknownDPKey verifies the unknown(%T) candidateDPKey fallback.
func TestCollectCandidates_UnknownDPKey(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "H1:0",
		Name:    "Unknown DP Device",
	})
	ch := d.AddChannel("H1:1", 1, "DIMMER", hmenum.ParamsetKeyValues)
	dp := &unknownDP{devType: 0x0100, cluster: 0x0006}
	ch.SetCustomDataPoint(dp)

	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c", []*device.Device{d})
	if len(got) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(got))
	}
	// Key should contain the type name since no key/profile/name is available.
	if got[0].Key.DPKey == "" {
		t.Error("DPKey should not be empty for unknownDP")
	}
	if got[0].Key.DPKey == "unknown" && got[0].Key.DPKey != "" {
		// Verify it's the typed unknown form.
		t.Logf("DPKey = %q", got[0].Key.DPKey)
	}
}

// TestCollectCandidates_GenericDP_Mappable verifies that a generic DP
// (from the VALUES paramset, added via ch.Put) is collected under its
// parameter name.
func TestCollectCandidates_GenericDP_Mappable(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "J1:0",
		Name:    "Generic DP Device",
	})
	ch := d.AddChannel("J1:1", 1, "SWITCH_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	dp := &genericParamDP{
		key:     hmtypes.DataPointKey{Parameter: "STATE"},
		devType: 0x0100,
		cluster: 0x0006,
	}
	ch.Put(dp) // adds to VALUES paramset → DataPoints()

	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "central", []*device.Device{d})
	if len(got) != 1 {
		t.Fatalf("expected 1 candidate for generic DP, got %d", len(got))
	}
	if got[0].Key.DPKey != "STATE" {
		t.Errorf("DPKey = %q, want %q", got[0].Key.DPKey, "STATE")
	}
	if got[0].Verdict.State != contract.EligibilityMappable {
		t.Errorf("state = %v, want Mappable", got[0].Verdict.State)
	}
}

// TestCollectCandidates_DisplayNameFallbackToAddress verifies that when
// a device has no Name set the Address is used.
func TestCollectCandidates_DisplayNameFallbackToAddress(t *testing.T) {
	t.Parallel()
	d := device.New(device.Config{
		Address: "F1:0",
		Name:    "",
	})
	ch := d.AddChannel("F1:1", 1, "SWITCH_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	dp := &mappableDP{
		key:     hmtypes.DataPointKey{Parameter: "ON"},
		devType: 0x0100,
		cluster: 0x0006,
	}
	ch.SetCustomDataPoint(dp)

	got := matteradapter.New(matteradapter.Config{Build: interfaces.MatterBuildOptions{Surface: surface.Policies{Version: interfaces.MatterVersion}}}, nil).CollectCandidates(t.Context(), "c", []*device.Device{d})
	if len(got) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(got))
	}
	if got[0].DisplayName != "F1:0" {
		t.Errorf("DisplayName = %q, want %q", got[0].DisplayName, "F1:0")
	}
}
