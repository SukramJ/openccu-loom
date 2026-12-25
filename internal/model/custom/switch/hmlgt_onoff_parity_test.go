// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package switchdev

import (
	"context"
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric/datatype"
	matterparity "thingfabric.dev/go-fabric/parity"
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

// The Switch endpoint advertises the OnOff cluster with the LT feature
// bit set, which fixes what AcceptedCommandList and the attribute list
// must contain: every OnOff command whose conformance is M, LT or
// !OFFONLY, and every attribute whose conformance is M or LT. Pinning
// the ids against matter.js — rather than against a second hand-written
// list — is what makes a transcription slip in the stack's definition
// visible instead of shipping as a silent pair-abort.
func TestHmLgtSwitchOnOffMatchesMatterJS(t *testing.T) {
	t.Parallel()

	el := hmLgtLoadOnOffElement(t)
	_, srv, _ := matterSwitch(t)

	// The FeatureMap the endpoint advertises decides which conformance
	// clauses apply, so read it first.
	fm, ok := srv.MatterRead(context.Background(), 0xFFFC)
	if !ok {
		t.Fatal("Switch does not answer FeatureMap (0xFFFC)")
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
		t.Fatalf("Switch FeatureMap = 0x%02X, want 0x%02X (matter.js LT bit %d, no other feature advertised)",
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
	hmLgtAssertIDSet(t, "Switch OnOff MatterAcceptedCommands", srv.MatterDescribe().AcceptedCommands, wantCmds)

	wantAttrs := map[datatype.AttributeID]string{}
	for _, a := range el.Attributes {
		switch a.Conformance {
		case "M", "LT":
			wantAttrs[a.ID] = a.Name
		}
	}
	hmLgtAssertIDSet(t, "Switch OnOff MatterAttributes", srv.MatterDescribe().Attributes, wantAttrs)

	if rev, _ := srv.MatterRead(context.Background(), 0xFFFD); rev != el.Revision {
		t.Errorf("OnOff ClusterRevision reads %v, matter.js says %d", rev, el.Revision)
	}
	if id := srv.MatterDescribe().ID; id != el.ID {
		t.Errorf("OnOff cluster id 0x%04X, matter.js says 0x%04X", id, el.ID)
	}
}

// hmLgtAssertIDSet compares a projected id list against the ids matter.js
// declares, naming both the missing and the spurious entries.
func hmLgtAssertIDSet[T ~uint32](t *testing.T, what string, got []T, want map[T]string) {
	t.Helper()
	seen := make(map[T]bool, len(got))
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
