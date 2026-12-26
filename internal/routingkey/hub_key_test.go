// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package routingkey

import "testing"

// TestHubKeySegments pins the identity segment of hub keys: the ReGa id
// first, then the Logic key as logic_<key> — its underscore kept, so a
// Logic key never reads as a ReGa id or a name slug — then the name.
func TestHubKeySegments(t *testing.T) {
	t.Parallel()
	sysvars := []struct {
		vid        int
		logic, nam string
		want       string
	}{
		{1234, "", "Anwesenheit", "1234"},
		{1234, "anwesenheit", "Anwesenheit", "1234"},
		{0, "1234", "Anwesenheit", "logic_1234"},
		{0, "sun-azimuth", "Sonne", "logic_sun-azimuth"},
		{0, "", "Alarm: Küche", "alarm-kuche"},
	}
	for _, tc := range sysvars {
		if got := SysvarKeySegment(tc.vid, tc.logic, tc.nam); got != tc.want {
			t.Errorf("SysvarKeySegment(%d, %q, %q) = %q, want %q", tc.vid, tc.logic, tc.nam, got, tc.want)
		}
	}
	programs := []struct{ id, name, want string }{
		{"1500", "Rollo", "1500"},
		{LogicKeySegment("rollo-ab"), "Rollo", "logic_rollo-ab"},
		{"", "Rollo ab", "rollo-ab"},
	}
	for _, tc := range programs {
		if got := ProgramKeySegment(tc.id, tc.name); got != tc.want {
			t.Errorf("ProgramKeySegment(%q, %q) = %q, want %q", tc.id, tc.name, got, tc.want)
		}
	}
	if got := CanonicalUniqueID("fake000001", "sysvar", SysvarKeySegment(0, "flag", "Flag"), ""); got != "loom_fake000001_sysvar_logic_flag" {
		t.Errorf("Logic sysvar key = %q, want loom_fake000001_sysvar_logic_flag", got)
	}
}
