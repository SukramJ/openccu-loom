// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package light

import (
	"context"
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/datatype"

	matterparity "thingfabric.dev/go-fabric/parity"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
)

// hmLgtOnOffCluster is the matter.js OnOff element as the snapshot
// carries it. Only the fields this guard reads are decoded — and every
// one of them is read from the snapshot, never derived from position:
// the feature bit comes from the element's own `bit`, not from the order
// of the features array.
type hmLgtOnOffCluster struct {
	ID         datatype.ClusterID `json:"id"`
	Name       string             `json:"name"`
	Revision   uint16             `json:"revision"`
	Attributes []struct {
		ID          datatype.AttributeID `json:"id"`
		Name        string               `json:"name"`
		Conformance string               `json:"conformance"`
	} `json:"attributes"`
	Commands []struct {
		ID          datatype.CommandID `json:"id"`
		Name        string             `json:"name"`
		Direction   string             `json:"direction"`
		Conformance string             `json:"conformance"`
	} `json:"commands"`
	Features []struct {
		Name string `json:"name"`
		Bit  uint32 `json:"bit"`
	} `json:"features"`
}

// hmLgtLoadOnOffElement returns the OnOff cluster (0x0006) from the
// embedded matter.js schema snapshot.
func hmLgtLoadOnOffElement(t *testing.T) hmLgtOnOffCluster {
	t.Helper()
	var s struct {
		Clusters []hmLgtOnOffCluster `json:"clusters"`
	}
	if err := json.Unmarshal(matterparity.SchemaJSON(), &s); err != nil {
		t.Fatalf("unmarshal matter-schema-snapshot.json: %v", err)
	}
	for _, c := range s.Clusters {
		if c.ID == 0x0006 {
			return c
		}
	}
	t.Fatal("matter.js snapshot carries no OnOff cluster (0x0006)")

	return hmLgtOnOffCluster{}
}

// The light endpoints advertise the OnOff cluster with the LT feature
// bit set, which fixes what AcceptedCommandList and the attribute list
// must contain: every OnOff command whose conformance is M, LT or
// !OFFONLY, and every attribute whose conformance is M or LT. Pinning
// the ids against matter.js — rather than against a second hand-written
// list — is what makes a transcription slip in the constant block
// visible instead of shipping as a silent pair-abort. The lists are read
// from the server the light actually serves.
func TestHmLgtLightOnOffMatchesMatterJS(t *testing.T) {
	t.Parallel()

	el := hmLgtLoadOnOffElement(t)
	l, _ := newLightRig(t, "HmIP-BDT:4", &stubWriter{}, custom.LightCapabilities{Dimmable: true})
	s := onOffServer(t, l)

	// The FeatureMap the endpoint advertises decides which conformance
	// clauses apply, so read it first.
	fm, ok := s.MatterRead(context.Background(), spec.AttrFeatureMap)
	if !ok {
		t.Fatal("the light OnOff server does not answer FeatureMap (0xFFFC)")
	}
	featureMap, isU32 := fm.(uint32)
	if !isU32 {
		t.Fatalf("FeatureMap read %T, want uint32", fm)
	}
	var ltBit uint32
	var haveLT bool
	for _, f := range el.Features {
		if f.Name == "LT" {
			ltBit, haveLT = f.Bit, true
		}
	}
	if !haveLT {
		t.Fatal("matter.js OnOff element declares no LT feature")
	}
	if featureMap != 1<<ltBit {
		t.Fatalf("light OnOff FeatureMap = 0x%02X, want 0x%02X (matter.js LT bit %d, no other feature advertised)",
			featureMap, uint32(1)<<ltBit, ltBit)
	}

	wantCmds := map[datatype.CommandID]string{}
	for _, c := range el.Commands {
		if c.Direction != "request" {
			continue
		}
		switch c.Conformance {
		case "M", "LT", "!OFFONLY":
			wantCmds[c.ID] = c.Name
		}
	}
	hmLgtAssertIDSet(t, "light OnOff MatterAcceptedCommands", s.MatterDescribe().AcceptedCommands, wantCmds)

	wantAttrs := map[datatype.AttributeID]string{}
	for _, a := range el.Attributes {
		switch a.Conformance {
		case "M", "LT":
			wantAttrs[a.ID] = a.Name
		}
	}
	hmLgtAssertIDSet(t, "light OnOff MatterAttributes", s.MatterDescribe().Attributes, wantAttrs)

	rev, ok := s.MatterRead(context.Background(), spec.AttrClusterRevision)
	if !ok || rev != el.Revision {
		t.Errorf("light OnOff ClusterRevision = (%v, %v), matter.js says %d", rev, ok, el.Revision)
	}
}

// hmLgtAssertIDSet compares a projected id list against the ids matter.js
// declares, naming both the missing and the spurious entries.
func hmLgtAssertIDSet[ID datatype.AttributeID | datatype.CommandID](t *testing.T, what string, got []ID, want map[ID]string) {
	t.Helper()
	seen := make(map[ID]bool, len(got))
	for _, id := range got {
		seen[id] = true
		if _, expected := want[id]; !expected {
			t.Errorf("%s advertises 0x%04X, which matter.js does not require for this FeatureMap", what, id)
		}
	}
	for id, name := range want {
		if !seen[id] {
			t.Errorf("%s omits 0x%04X (%s), which matter.js makes mandatory for this FeatureMap", what, id, name)
		}
	}
}
