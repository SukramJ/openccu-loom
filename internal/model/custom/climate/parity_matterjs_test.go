// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package climate

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	spec "thingfabric.dev/go-fabric/cluster/spec"
	tuidef "thingfabric.dev/go-fabric/cluster/spec/thermostatuserinterfaceconfiguration"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/im"

	thermostatspec "thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/cluster/thermo"
	matterparity "thingfabric.dev/go-fabric/parity"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// TestParityMatterJS_ClimateClusterRevisions pins every cluster revision
// implemented by the climate package against matter.js HEAD so a stale
// revision does not pass review unnoticed.

type matterClusterEntry struct {
	ID       datatype.ClusterID `json:"id"`
	Name     string             `json:"name"`
	Revision uint16             `json:"revision"`
}

type matterSchema struct {
	Clusters []matterClusterEntry `json:"clusters"`
}

func loadMatterSchemaT(t *testing.T) *matterSchema {
	t.Helper()

	var s matterSchema
	if err := json.Unmarshal(matterparity.SchemaJSON(), &s); err != nil {
		t.Fatalf("unmarshal embedded matter-schema-snapshot.json: %v", err)
	}

	return &s
}

func clusterByID(s *matterSchema, id datatype.ClusterID) (matterClusterEntry, bool) {
	for _, c := range s.Clusters {
		if c.ID == id {
			return c, true
		}
	}

	return matterClusterEntry{}, false
}

func TestParityMatterJS_ClimateClusterRevisions(t *testing.T) {
	t.Parallel()

	schema := loadMatterSchemaT(t)
	cases := []struct {
		id           datatype.ClusterID
		name         string
		codeRevision uint16
	}{
		{thermostatspec.ClusterID, "Thermostat", servedClusterRevision(t, thermostatspec.ClusterID)},
		{tuidef.ClusterID, "ThermostatUserInterfaceConfiguration", servedClusterRevision(t, tuidef.ClusterID)},
	}

	for _, c := range cases {
		js, ok := clusterByID(schema, c.id)
		if !ok {
			t.Errorf("matter.js schema has no cluster 0x%04X (%s)", c.id, c.name)

			continue
		}

		t.Run(js.Name, func(t *testing.T) {
			t.Parallel()

			if c.codeRevision != js.Revision {
				t.Errorf("code revision %d != matter.js %d for %s (0x%04X)",
					c.codeRevision, js.Revision, js.Name, js.ID)
			}
		})
	}
}

// TestParityMatterJS_ThermostatFeatureMapBits locks the FeatureMap bit
// positions for HEAT, COOL and AUTO against matter.js HEAD. The
// constraint field in the schema carries the bit index as a string.
func TestParityMatterJS_ThermostatFeatureMapBits(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		bit     thermostatspec.Feature
		wantBit int
	}{
		{"HEAT", thermostatspec.FeatureHeating, 0},
		{"COOL", thermostatspec.FeatureCooling, 1},
		{"AUTO", thermostatspec.FeatureAutoMode, 5},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			got := int(c.bit)
			want := 1 << c.wantBit
			if got != want {
				t.Errorf("FeatureMap bit %s = 0x%X, want 0x%X (bit %d)",
					c.name, got, want, c.wantBit)
			}
		})
	}
}

// TestParityMatterJS_ThermostatMandatoryAttributeIDs verifies that every
// unconditionally-mandatory attribute (conformance "M") of Thermostat
// (0x0201) is present in MatterDescribe().Attributes and handled in MatterRead().
// The heat-only default profile advertises HEAT alone (COOL follows
// SupportsCool; AUTO is never advertised — see featureMap), so
// COOL/AUTO-conditional attrs are excluded; this is documented in
// notes/parity/by_design.md.
func TestParityMatterJS_ThermostatMandatoryAttributeIDs(t *testing.T) {
	t.Parallel()

	mandatoryAttrs := []struct {
		id   datatype.AttributeID
		name string
	}{
		{0x0000, "LocalTemperature"},
		{0x001B, "ControlSequenceOfOperation"},
		{0x001C, "SystemMode"},
	}

	r := newRig(t, "HmIP-BWTH:1", KindIP, &stubWriter{}, custom.ClimateCapabilities{})
	server := findCluster(t, r.climate, thermostatspec.ClusterID)

	attrList := server.MatterDescribe().Attributes
	attrSet := make(map[datatype.AttributeID]bool, len(attrList))

	for _, id := range attrList {
		attrSet[id] = true
	}

	for _, a := range mandatoryAttrs {
		t.Run(a.name, func(t *testing.T) {
			t.Parallel()

			if !attrSet[a.id] {
				t.Errorf("mandatory attribute %s (0x%04X) missing from MatterDescribe().Attributes", a.name, a.id)
			}

			_, ok := server.MatterRead(context.Background(), a.id)
			if !ok {
				t.Errorf("mandatory attribute %s (0x%04X) not handled in MatterRead()", a.name, a.id)
			}
		})
	}
}

// TestParityMatterJS_SystemModeAutoRequiresAutoFeature aligns the
// climate Thermostat projection with the standalone
// [thermo.ThermostatServer] on the AUTO conformance chain from matter.js
// packages/model/src/standard/elements/thermostat-cluster.element.ts:
//   - SystemModeEnum Auto(1) has conformance "AUTO" (:566), so no
//     server may surface or accept Auto without the AUTO feature bit;
//   - MinSetpointDeadBand (0x0019) has conformance "AUTO" (:101-105),
//     so AUTO must not be advertised without a deadband attribute and true
//     dual setpoints.
//
// The standalone server enforces the weaker half (it clears AUTO unless
// HEAT+COOL are both configured and does serve MinSetpointDeadBand);
// the climate projection enforces the stronger half (never AUTO,
// because HM devices are single-setpoint and the projection implements
// no MinSetpointDeadBand). Both must agree that a heat-only
// configuration never carries AUTO and never yields SystemMode=Auto.
func TestParityMatterJS_SystemModeAutoRequiresAutoFeature(t *testing.T) {
	t.Parallel()

	t.Run("standalone server clears AUTO without HEAT+COOL", func(t *testing.T) {
		t.Parallel()

		cfg := thermo.DefaultThermostatConfig(interfaces.MatterProfile())
		cfg.Features = thermostatspec.FeatureHeating | thermostatspec.FeatureAutoMode
		srv, err := thermo.NewThermostat(cfg)
		if err != nil {
			t.Fatalf("NewThermostat: %v", err)
		}

		fm, ok := srv.MatterRead(context.Background(), spec.AttrFeatureMap)
		if !ok {
			t.Fatal("FeatureMap read reports not-present")
		}
		if fm.(uint32)&uint32(thermostatspec.FeatureAutoMode) != 0 {
			t.Errorf("FeatureMap = 0x%08X keeps AUTO without COOL", fm)
		}
		v, ok := srv.MatterRead(context.Background(), 0x001C)
		if !ok || v.(uint8) == 1 {
			t.Errorf("SystemMode = (%v, %v): Auto(1) without the AUTO feature violates SystemModeEnum conformance", v, ok)
		}
	})

	t.Run("climate projection never advertises AUTO or serves SystemMode=Auto", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name string
			caps custom.ClimateCapabilities
		}{
			{"heat-only", custom.ClimateCapabilities{}},
			{"heat+cool", custom.ClimateCapabilities{SupportsCool: true}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := newRig(t, "HmIP-BWTH:1", KindIP, &stubWriter{}, tc.caps)
				r.climate.mu.Lock()
				r.climate.mode = ModeAuto
				r.climate.hasMode = true
				r.climate.mu.Unlock()

				r.climate.syncMatterMode()
				srv := findCluster(t, r.climate, thermostatspec.ClusterID)
				if fm, _ := srv.MatterRead(context.Background(), spec.AttrFeatureMap); fm.(uint32)&uint32(thermostatspec.FeatureAutoMode) != 0 {
					t.Errorf("FeatureMap = 0x%08X advertises AUTO without dual setpoints + MinSetpointDeadBand", fm)
				}
				v, ok := srv.MatterRead(context.Background(), thermostatspec.AttrSystemMode)
				if !ok || v.(uint8) == matterSysModeAuto {
					t.Errorf("SystemMode = (%v, %v): Auto(1) without the AUTO feature violates SystemModeEnum conformance", v, ok)
				}
				if _, ok := srv.MatterRead(context.Background(), thermostatspec.AttrThermostatRunningMode); ok {
					t.Error("ThermostatRunningMode served without the AUTO feature (conformance \"TEVT & AUTO, [AUTO]\")")
				}
			})
		}
	})
}

// TestParityMatterJS_ThermostatUIMandatoryAttributeIDs verifies that both
// mandatory attributes of ThermostatUserInterfaceConfiguration (0x0204) —
// TemperatureDisplayMode (0x0000) and KeypadLockout (0x0001) — are
// present in MatterDescribe().Attributes and handled in MatterRead().
func TestParityMatterJS_ThermostatUIMandatoryAttributeIDs(t *testing.T) {
	t.Parallel()

	mandatoryAttrs := []struct {
		id   datatype.AttributeID
		name string
	}{
		{0x0000, "TemperatureDisplayMode"},
		{0x0001, "KeypadLockout"},
	}

	r := newRig(t, "HmIP-BWTH:1", KindIP, &stubWriter{}, custom.ClimateCapabilities{})
	server := findCluster(t, r.climate, tuidef.ClusterID)

	attrList := server.MatterDescribe().Attributes
	attrSet := make(map[datatype.AttributeID]bool, len(attrList))

	for _, id := range attrList {
		attrSet[id] = true
	}

	for _, a := range mandatoryAttrs {
		t.Run(a.name, func(t *testing.T) {
			t.Parallel()

			if !attrSet[a.id] {
				t.Errorf("mandatory attribute %s (0x%04X) missing from MatterDescribe().Attributes", a.name, a.id)
			}

			_, ok := server.MatterRead(context.Background(), a.id)
			if !ok {
				t.Errorf("mandatory attribute %s (0x%04X) not handled in MatterRead()", a.name, a.id)
			}
		})
	}
}

// TestParityMatterJS_ThermostatCommandList pins the Thermostat command
// surface against matter.js HEAD
// packages/model/src/standard/elements/thermostat-cluster.element.ts:317-363:
// SetpointRaiseLower (0x00) is conformance "M"; every other command is
// gated on MSCH / PRES / TSUGGEST, which this projection does not
// advertise.
//
// The dispatcher answers AcceptedCommandList (0xFFF9) from the server's
// description (MatterDescribe), and a command the description leaves out
// answers UNSUPPORTED_COMMAND, so a controller deriving write capability
// from the command lists sees exactly the thermostat it can command.
func TestParityMatterJS_ThermostatCommandList(t *testing.T) {
	t.Parallel()

	// From thermostat-cluster.element.ts:319.
	const jsCmdSetpointRaiseLower datatype.CommandID = 0x0

	r := newRig(t, "HmIP-BWTH:1", KindIP, &stubWriter{}, custom.ClimateCapabilities{})
	server := findCluster(t, r.climate, thermostatspec.ClusterID)

	desc := server.MatterDescribe()
	accepted := desc.AcceptedCommands
	if len(accepted) != 1 || accepted[0] != jsCmdSetpointRaiseLower {
		t.Errorf("MatterDescribe().AcceptedCommands = %v, want [0x%02X] (SetpointRaiseLower)", accepted, jsCmdSetpointRaiseLower)
	}
	if got := desc.GeneratedCommands; len(got) != 0 {
		t.Errorf("MatterDescribe().GeneratedCommands = %v, want empty", got)
	}
	// Advertised must equal implemented: a command the server does not
	// handle answers UNSUPPORTED_COMMAND; the advertised one, given no
	// fields, answers the field error instead.
	_, err := server.MatterInvoke(context.Background(), jsCmdSetpointRaiseLower, nil)
	var sc im.StatusCodeError
	if errors.As(err, &sc) && sc.MatterStatusCode() == contract.StatusUnsupportedCommand {
		t.Errorf("SetpointRaiseLower is advertised but MatterInvoke rejects it as unsupported: %v", err)
	}
}

// servedClusterRevision reads ClusterRevision from the server a Climate
// serves for id, so the revision pin covers the served value.
func servedClusterRevision(t *testing.T, id datatype.ClusterID) uint16 {
	t.Helper()
	r := newRig(t, "HmIP-BWTH:1", KindIP, &stubWriter{}, custom.ClimateCapabilities{})
	v, ok := findCluster(t, r.climate, id).MatterRead(context.Background(), spec.AttrClusterRevision)
	rev, isU16 := v.(uint16)
	if !ok || !isU16 {
		t.Fatalf("cluster 0x%04X ClusterRevision = (%v, %v), want a uint16", id, v, ok)
	}
	return rev
}
