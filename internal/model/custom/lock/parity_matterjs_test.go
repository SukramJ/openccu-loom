// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package lock

import (
	"context"
	"encoding/json"
	"testing"

	doorlockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	"thingfabric.dev/go-fabric/datatype"

	matterparity "thingfabric.dev/go-fabric/parity"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
)

// TestParityMatterJS_LockClusterRevisions pins every cluster revision
// implemented by the lock package against matter.js HEAD so a stale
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

// TestParityMatterJS_DoorLockMandatoryAttributes asserts that the
// DoorLock server of the Lock's device covers
// OperatingMode (0x0025) and SupportedOperatingModes (0x0026),
// both spec-mandatory.
func TestParityMatterJS_DoorLockMandatoryAttributes(t *testing.T) {
	t.Parallel()
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{})
	servers := matterServers(r.lock)
	if len(servers) == 0 {
		t.Fatal("the lock's device carries no server")
	}
	attrs := make(map[datatype.AttributeID]bool)
	for _, id := range servers[0].MatterDescribe().Attributes {
		attrs[id] = true
	}
	mandatory := []struct {
		id   datatype.AttributeID
		name string
	}{
		{doorlockdef.AttrLockState, "LockState (0x0000)"},
		{doorlockdef.AttrLockType, "LockType (0x0001)"},
		{doorlockdef.AttrActuatorEnabled, "ActuatorEnabled (0x0002)"},
		{doorlockdef.AttrOperatingMode, "OperatingMode (0x0025)"},
		{doorlockdef.AttrSupportedOperatingModes, "SupportedOperatingModes (0x0026)"},
	}
	for _, m := range mandatory {
		if !attrs[m.id] {
			t.Errorf("DoorLock MatterAttributes() missing mandatory %s", m.name)
		}
		_, ok := servers[0].MatterRead(context.Background(), m.id)
		if !ok {
			t.Errorf("DoorLock MatterRead(0x%04X) returned ok=false for mandatory %s", m.id, m.name)
		}
	}
}

func TestParityMatterJS_LockClusterRevisions(t *testing.T) {
	t.Parallel()

	schema := loadMatterSchemaT(t)
	r := newRig(t, "HmIP-DLD:1", KindIP, &stubWriter{}, custom.LockCapabilities{})
	servers := matterServers(r.lock)
	if len(servers) == 0 {
		t.Fatal("the lock's device carries no server")
	}

	clusterID := servers[0].MatterDescribe().ID
	revAny, revOK := servers[0].MatterRead(context.Background(), 0xFFFD)
	if !revOK {
		t.Fatal("DoorLockServer.MatterRead(context.Background(), ClusterRevision) returned ok=false")
	}
	rev, _ := revAny.(uint16)

	js, ok := clusterByID(schema, clusterID)
	if !ok {
		t.Errorf("matter.js schema has no cluster 0x%04X (DoorLock)", clusterID)
		return
	}

	t.Run(js.Name, func(t *testing.T) {
		t.Parallel()

		if rev != js.Revision {
			t.Errorf("code revision %d != matter.js %d for %s (0x%04X)",
				rev, js.Revision, js.Name, clusterID)
		}
	})
}
