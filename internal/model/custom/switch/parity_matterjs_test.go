// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

package switchdev

import (
	"context"
	"encoding/json"
	"testing"

	"thingfabric.dev/go-fabric/datatype"
	matterparity "thingfabric.dev/go-fabric/parity"
)

// TestParityMatterJS_SwitchClusterRevisions pins every cluster revision
// implemented by the switch package against matter.js HEAD so a stale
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

// TestParityMatterJS_SwitchOnOffNoSpuriousOptions asserts that the
// switch's OnOff server does NOT advertise OnOff.Options (0x000F).
// Options is a historical Zigbee-Cluster-Library attribute that Matter
// dropped: matter.js HEAD on-off.element.ts and chip HEAD's
// zzz_generated/.../OnOff/AttributeIds.h both omit it from the OnOff
// cluster. Re-introducing it would be a SPURIOUS-ATTR drift that
// Apple's strict schema check on iOS 18.4+ can flag.
func TestParityMatterJS_SwitchOnOffNoSpuriousOptions(t *testing.T) {
	t.Parallel()
	const spuriousOptionsID datatype.AttributeID = 0x000F
	_, srv, _ := matterSwitch(t)
	for _, id := range srv.MatterDescribe().Attributes {
		if id == spuriousOptionsID {
			t.Errorf("Switch OnOff MatterAttributes() advertises spurious OnOff.Options (0x000F)")
		}
	}
	if _, ok := srv.MatterRead(context.Background(), spuriousOptionsID); ok {
		t.Errorf("Switch OnOff MatterRead(0x000F) must return ok=false — attribute not in spec")
	}
}

func TestParityMatterJS_SwitchClusterRevisions(t *testing.T) {
	t.Parallel()

	schema := loadMatterSchemaT(t)
	srv := matterOnOffServerOf(t, newTestSwitch(t, "VCU0000001:1", "", &stubWriter{}))
	rev, _ := srv.MatterRead(context.Background(), 0xFFFD)
	onOffRevision, _ := rev.(uint16)
	cases := []struct {
		id           datatype.ClusterID
		name         string
		codeRevision uint16
	}{
		{srv.MatterDescribe().ID, "OnOff", onOffRevision},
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
