// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp_test

import (
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/security"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

type fakeSecurityReader struct{ snap security.Snapshot }

func (f *fakeSecurityReader) Snapshot() security.Snapshot { return f.snap }

// TestSecurityStatusKeepsTheClassOrder reads the security status of four
// known classes. They come in the declared order, the most severe first,
// and a class without a source is left out.
func TestSecurityStatusKeepsTheClassOrder(t *testing.T) {
	t.Parallel()
	snap := security.Snapshot{Classes: map[hmenum.SecurityClass]security.ClassState{}}
	for _, c := range []hmenum.SecurityClass{
		hmenum.SecurityClassWater, hmenum.SecurityClassPanic, hmenum.SecurityClassIntrusion, hmenum.SecurityClassSmoke,
	} {
		snap.Classes[c] = security.ClassState{
			Class: c, Active: c == hmenum.SecurityClassPanic, Sources: []hmevent.SecuritySourceRef{{Name: string(c)}},
		}
	}
	cs := connect(t, mcp.Deps{
		Centrals: &fakeCentrals{names: []string{"alpha"}},
		Devices:  newFakeDevices(),
		Security: &fakeSecurityReader{snap: snap},
	})
	defer cs.Close()

	res := callTool(t, cs, "get_security_status", map[string]any{})
	if res.IsError {
		t.Fatalf("get_security_status returned an error: %v", res.Content)
	}
	var out struct {
		Classes []struct {
			Class   string `json:"class"`
			Active  bool   `json:"active"`
			Sources int    `json:"sources"`
		} `json:"classes"`
	}
	unmarshalStructured(t, res, &out)
	got := make([]string, 0, len(out.Classes))
	for _, c := range out.Classes {
		got = append(got, c.Class)
		if c.Active != (c.Class == "panic") || c.Sources != 1 {
			t.Errorf("class %s: active=%v sources=%d", c.Class, c.Active, c.Sources)
		}
	}
	if want := []string{"smoke", "intrusion", "panic", "water"}; !slices.Equal(got, want) {
		t.Errorf("classes = %v, want %v", got, want)
	}
}
