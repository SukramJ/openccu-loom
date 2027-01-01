// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package siren

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"thingfabric.dev/go-fabric/datatype"

	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	smokecoalarmdef "thingfabric.dev/go-fabric/cluster/spec/smokecoalarm"

	"thingfabric.dev/go-fabric/cluster/alarm"

	matterparity "thingfabric.dev/go-fabric/parity"

	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// TestParityMatterJS_SirenClusterRevisions pins every cluster revision
// implemented by the siren package against matter.js HEAD so a stale
// revision does not pass review unnoticed.

type matterClusterEntry struct {
	ID         datatype.ClusterID   `json:"id"`
	Name       string               `json:"name"`
	Revision   uint16               `json:"revision"`
	Features   []matterFeatureEntry `json:"features"`
	Attributes []matterElementEntry `json:"attributes"`
	Commands   []matterElementEntry `json:"commands"`
}

type matterFeatureEntry struct {
	Name string `json:"name"`
	Bit  int    `json:"bit"`
}

// matterElementEntry is an attribute or a command of the snapshot: its ID
// is the polymorphic element id of the model, so it stays raw.
type matterElementEntry struct {
	ID          uint32 `json:"id"`
	Name        string `json:"name"`
	Conformance string `json:"conformance"`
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

// TestParityMatterJS_SmokeCOMandatoryAttributes asserts that
// the SmokeCOAlarm server's MatterDescribe().Attributes covers every mandatory attribute per
// matter.js HEAD (packages/model/src/standard/elements/
// smoke-co-alarm-cluster.element.ts), including HardwareFaultAlert
// (0x0006) and EndOfServiceAlert (0x0007).
//
// SmokeState (conformance "SMOKE") is mandatory here because this
// projection advertises the SMOKE feature; CoState is not — see
// TestParityMatterJS_SmokeCOStateIsGatedOnTheCOFeature.
// smokeAlarmServer returns the SmokeCOAlarm server a fresh SmokeSiren assembles.
func smokeAlarmServer(t *testing.T) *alarm.Server {
	t.Helper()
	s, _, _ := newSmokeSirenRig(t)
	srv, ok := matterServers(t, s)[0].(*alarm.Server)
	if !ok {
		t.Fatalf("SmokeSiren assembles %T, want *alarm.Server", matterServers(t, s)[0])
	}
	return srv
}

func TestParityMatterJS_SmokeCOMandatoryAttributes(t *testing.T) {
	t.Parallel()
	srv := smokeAlarmServer(t)
	attrs := make(map[datatype.AttributeID]bool, len(srv.MatterDescribe().Attributes))
	for _, id := range srv.MatterDescribe().Attributes {
		attrs[id] = true
	}
	mandatory := []struct {
		id   datatype.AttributeID
		name string
	}{
		{smokecoalarmdef.AttrExpressedState, "ExpressedState"},
		{smokecoalarmdef.AttrSmokeState, "SmokeState"},
		{smokecoalarmdef.AttrBatteryAlert, "BatteryAlert"},
		{smokecoalarmdef.AttrHardwareFaultAlert, "HardwareFaultAlert"},
		{smokecoalarmdef.AttrEndOfServiceAlert, "EndOfServiceAlert"},
		{smokecoalarmdef.AttrTestInProgress, "TestInProgress"},
	}
	for _, m := range mandatory {
		if !attrs[m.id] {
			t.Errorf("SmokeCOAlarm MatterAttributes() missing mandatory %s", m.name)
		}
		_, ok := srv.MatterRead(context.Background(), m.id)
		if !ok {
			t.Errorf("SmokeCOAlarm MatterRead(0x%04X) returned ok=false for mandatory %s", m.id, m.name)
		}
	}
}

// TestParityMatterJS_SmokeCOStateIsGatedOnTheCOFeature pins CoState
// (0x0002) against its matter.js conformance, "CO": the attribute exists
// only while the FeatureMap carries the CO bit. Serving it beside a
// FeatureMap of SMOKE alone put a non-conformant attribute in
// AttributeList on every commissioner read, and offered controllers a
// carbon-monoxide reading from a device with no CO sensor.
func TestParityMatterJS_SmokeCOStateIsGatedOnTheCOFeature(t *testing.T) {
	t.Parallel()
	srv := smokeAlarmServer(t)
	fm, ok := srv.MatterRead(context.Background(), 0xFFFC)
	if !ok {
		t.Fatal("SmokeCOAlarm MatterRead(FeatureMap) returned ok=false")
	}
	if fm.(uint32)&uint32(smokecoalarmdef.FeatureCoAlarm) != 0 {
		t.Fatalf("FeatureMap=%v unexpectedly advertises CO; the rest of this test assumes smoke-only", fm)
	}
	for _, id := range srv.MatterDescribe().Attributes {
		if id == smokecoalarmdef.AttrCoState {
			t.Error("MatterAttributes() lists CoState (0x0002) while the FeatureMap omits CO")
		}
	}
	if _, ok := srv.MatterRead(context.Background(), smokecoalarmdef.AttrCoState); ok {
		t.Error("MatterRead(0x0002) must return ok=false while the FeatureMap omits CO")
	}
}

// TestParityMatterJS_SmokeExpressedStateUsesItsOwnEnum pins ExpressedState
// (0x0000) against ExpressedStateEnum rather than AlarmStateEnum. The two
// enums share a value space by accident only: AlarmStateEnum's Critical is
// 2, which in ExpressedStateEnum means CoAlarm — so a real smoke alarm
// used to surface as a carbon-monoxide alarm.
func TestParityMatterJS_SmokeExpressedStateUsesItsOwnEnum(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status SmokeAlarmStatus
		want   smokecoalarmdef.ExpressedStateEnum
	}{
		{SmokeStatusIdleOff, smokecoalarmdef.ExpressedStateNormal},
		{SmokeStatusSecondaryAlarm, smokecoalarmdef.ExpressedStateSmokeAlarm},
		{SmokeStatusPrimaryAlarm, smokecoalarmdef.ExpressedStateSmokeAlarm},
		// INTRUSION_ALARM is Normal, not SmokeAlarm: the detector is being
		// used as a sounder for a burglar alarm and its smoke sensor has
		// detected nothing. See TestIntrusionIsNotReportedAsSmoke.
		{SmokeStatusIntrusion, smokecoalarmdef.ExpressedStateNormal},
	}
	for _, c := range cases {
		got, ok := alarmServerFor(t, c.status).MatterRead(context.Background(), smokecoalarmdef.AttrExpressedState)
		if !ok || got != uint8(c.want) {
			t.Errorf("ExpressedState(%v) = (%v, %v), want (%d, true)", c.status, got, ok, c.want)
		}
	}
}

// TestParityMatterJS_SirenOnOffNoSpuriousOptions locks the absence of
// OnOff.Options (0x000F) on the siren's OnOff server. Options is a
// Zigbee-Cluster-Library holdover the Matter spec dropped from OnOff;
// matter.js HEAD on-off.element.ts and chip HEAD both omit it.
func TestParityMatterJS_SirenOnOffNoSpuriousOptions(t *testing.T) {
	t.Parallel()
	const spuriousOptionsID datatype.AttributeID = 0x000F
	_, srv, _ := matterSiren(t)
	if slices.Contains(srv.MatterDescribe().Attributes, spuriousOptionsID) {
		t.Errorf("siren OnOff MatterAttributes() advertises spurious OnOff.Options (0x000F)")
	}
	if _, ok := srv.MatterRead(context.Background(), spuriousOptionsID); ok {
		t.Errorf("siren OnOff MatterRead(0x000F) must return ok=false — Options is not in the OnOff schema")
	}
}

// TestParityMatterJS_OnOffAdvertisedSets pins the AttributeList and
// AcceptedCommandList of both OnOff servers this package serves — the
// siren's (OnOffPlugInUnit, LT mandatory) and the sound player's (Speaker,
// no feature) — against the elements the matter.js snapshot's conformance
// terms admit for the FeatureMap each server actually reports.
//
// The FeatureMap is read from the server rather than assumed, and every
// conformance term the snapshot carries is either evaluated or fails the
// test: skipping an unknown term would let the check pass unchecked.
func TestParityMatterJS_OnOffAdvertisedSets(t *testing.T) {
	t.Parallel()
	c, ok := clusterByID(loadMatterSchemaT(t), onoffdef.ClusterID)
	if !ok {
		t.Fatalf("matter.js schema has no cluster 0x%04X", onoffdef.ClusterID)
	}
	sp, _, _, _ := newSpeakerRig(t)
	speaker, _ := speakerServers(t, sp)
	_, siren, _ := matterSiren(t)
	cases := []struct {
		name   string
		srv    matterOnOffServer
		wantFM uint32
	}{
		{"Siren", siren, uint32(onoffdef.FeatureLighting)},
		{"SoundPlayer", speaker, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, ok := tc.srv.MatterRead(context.Background(), 0xFFFC)
			if !ok {
				t.Fatal("server does not answer FeatureMap; the advertised set cannot be derived")
			}
			featureMap, ok := raw.(uint32)
			if !ok {
				t.Fatalf("FeatureMap read returned %T, want uint32", raw)
			}
			if featureMap != tc.wantFM {
				t.Errorf("FeatureMap = 0x%02X, want 0x%02X", featureMap, tc.wantFM)
			}
			enabled := map[string]bool{}
			for _, f := range c.Features {
				enabled[f.Name] = featureMap&(uint32(1)<<uint(f.Bit)) != 0
			}
			admits := func(term string) (bool, error) {
				switch term {
				case "M":
					return true, nil
				case "LT":
					return enabled["LT"], nil
				case "!OFFONLY":
					return !enabled["OFFONLY"], nil
				case "":
					// A global element (FeatureMap, ClusterRevision); the
					// dispatcher merges those in, the server does not list them.
					return false, nil
				default:
					return false, fmt.Errorf("unhandled conformance term %q", term)
				}
			}
			expect := func(els []matterElementEntry) []uint32 {
				out := []uint32{}
				for _, el := range els {
					in, err := admits(el.Conformance)
					if err != nil {
						t.Fatalf("%s: %v — extend the evaluator rather than letting the element pass unchecked", el.Name, err)
					}
					if in {
						out = append(out, el.ID)
					}
				}
				slices.Sort(out)
				return out
			}
			if got, want := sortedRaw(tc.srv.MatterDescribe().Attributes), expect(c.Attributes); !slices.Equal(got, want) {
				t.Errorf("MatterAttributes() = %#x, matter.js conformance admits %#x for FeatureMap 0x%02X", got, want, featureMap)
			}
			if got, want := sortedRaw(tc.srv.MatterDescribe().AcceptedCommands), expect(c.Commands); !slices.Equal(got, want) {
				t.Errorf("MatterAcceptedCommands() = %#x, matter.js conformance admits %#x for FeatureMap 0x%02X", got, want, featureMap)
			}
		})
	}
}

func TestParityMatterJS_SirenClusterRevisions(t *testing.T) {
	t.Parallel()

	schema := loadMatterSchemaT(t)
	cases := []struct {
		id           datatype.ClusterID
		name         string
		codeRevision uint16
	}{
		{onoffdef.ClusterID, "OnOff", onoffdef.Definition(interfaces.MatterProfile()).Revision},
		{smokecoalarmdef.ClusterID, "SmokeCoAlarm", smokecoalarmdef.Definition(interfaces.MatterProfile()).Revision},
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

// sortedRaw is ids as the raw element ids of the snapshot, sorted, for a
// comparison with [matterElementEntry.ID].
func sortedRaw[ID datatype.AttributeID | datatype.CommandID](ids []ID) []uint32 {
	out := make([]uint32, 0, len(ids))
	for _, id := range ids {
		out = append(out, uint32(id))
	}
	slices.Sort(out)
	return out
}
