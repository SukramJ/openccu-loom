// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package siren

import (
	"context"
	"slices"
	"testing"

	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"

	"thingfabric.dev/go-fabric/cluster/onoff"

	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// TestSirenOnOffAdvertisesLighting pins the LT (Lighting) feature on the
// siren's OnOff cluster: OnOffPlugInUnit (0x010A) mandates it (matter.js
// packages/model/src/standard/elements/on-off-plug-in-unit.element.ts:27-30),
// and with it the four LT-gated attributes and three LT-gated commands.
func TestSirenOnOffAdvertisesLighting(t *testing.T) {
	t.Parallel()
	_, srv, _ := matterSiren(t)
	if v, ok := srv.MatterRead(context.Background(), 0xFFFC); !ok || v != uint32(onoffdef.FeatureLighting) {
		t.Errorf("FeatureMap = (%v, %v), want (0x%02X, true)", v, ok, onoffdef.FeatureLighting)
	}
	if v, ok := srv.MatterRead(context.Background(), 0xFFFD); !ok || v != onoffdef.Definition(interfaces.MatterProfile()).Revision {
		t.Errorf("ClusterRevision = (%v, %v), want (%v, true)", v, ok, onoffdef.Definition(interfaces.MatterProfile()).Revision)
	}
	if got, want := srv.MatterDescribe().Attributes, onoff.LightingAttributes(interfaces.MatterProfile()); !slices.Equal(got, want) {
		t.Errorf("MatterAttributes() = %#x, want the LT set %#x", got, want)
	}
	if got, want := srv.MatterDescribe().AcceptedCommands, onoff.LightingCommands(interfaces.MatterProfile()); !slices.Equal(got, want) {
		t.Errorf("MatterAcceptedCommands() = %#x, want the LT set %#x", got, want)
	}
	if n := len(srv.MatterDescribe().GeneratedCommands); n != 0 {
		t.Errorf("MatterGeneratedCommands() lists %d command(s); OnOff commands carry no response payload", n)
	}
}
