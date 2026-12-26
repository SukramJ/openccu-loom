// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmproto_test

import (
	"encoding/json"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// logicDescription is the shape of an imported LOGIC-VARIABLE device on
// openccu-lite's Logic interface: the CCU's fields plus the add-on's
// provenance keys.
const logicDescription = `{
	"ADDRESS": "var-k3j9",
	"TYPE": "LOGIC-VARIABLE",
	"CHILDREN": ["var-k3j9:1"],
	"PARAMSETS": ["MASTER"],
	"VERSION": 1,
	"LOGIC_REGA_ID": 1234,
	"LOGIC_REGA_SERIAL": "3014F711A0001F5A4993C6D1",
	"LOGIC_DESCRIPTION": "Heizperiode"
}`

// TestDeviceDescriptionKeepsUnmodelledKeys pins that a key no field models
// lands in Extra on decode and is written back on encode, so the Logic
// add-on's provenance survives the device store.
func TestDeviceDescriptionKeepsUnmodelledKeys(t *testing.T) {
	var d hmproto.DeviceDescription
	if err := json.Unmarshal([]byte(logicDescription), &d); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if d.Address != "var-k3j9" || d.Type != "LOGIC-VARIABLE" || len(d.Children) != 1 {
		t.Fatalf("modelled fields lost: %+v", d)
	}
	want := map[string]string{
		"LOGIC_REGA_ID":     `1234`,
		"LOGIC_REGA_SERIAL": `"3014F711A0001F5A4993C6D1"`,
		"LOGIC_DESCRIPTION": `"Heizperiode"`,
	}
	if len(d.Extra) != len(want) {
		t.Fatalf("Extra = %v, want exactly the three LOGIC_* keys", d.Extra)
	}
	for k, v := range want {
		if got := string(d.Extra[k]); got != v {
			t.Errorf("Extra[%s] = %s, want %s", k, got, v)
		}
	}

	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var back hmproto.DeviceDescription
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	for k, v := range want {
		if got := string(back.Extra[k]); got != v {
			t.Errorf("after round trip Extra[%s] = %s, want %s (encoded %s)", k, got, v, raw)
		}
	}
	if back.Address != d.Address || back.Version == nil || *back.Version != *d.Version {
		t.Errorf("modelled fields changed on round trip: %+v", back)
	}
}

// TestDeviceDescriptionExtraNeverShadowsAField pins that an Extra entry
// named like a modelled field does not overwrite that field on encode, and
// that a description without unmodelled keys decodes with a nil Extra.
func TestDeviceDescriptionExtraNeverShadowsAField(t *testing.T) {
	d := hmproto.DeviceDescription{
		Address: "ABC0000001",
		Extra:   map[string]json.RawMessage{"address": json.RawMessage(`"WRONG"`)},
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var back hmproto.DeviceDescription
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if back.Address != "ABC0000001" {
		t.Fatalf("Address = %q, want the field's value (encoded %s)", back.Address, raw)
	}
	if back.Extra != nil {
		t.Fatalf("Extra = %v, want nil for a description of modelled keys only", back.Extra)
	}
}
