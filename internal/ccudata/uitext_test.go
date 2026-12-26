// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ccudata

import "testing"

// TestUnescapeUITextDecodesBothForms covers the two encodings the WebUI's texts
// use for a letter outside ASCII, and the percent signs that stay what they are.
func TestUnescapeUITextDecodesBothForms(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"Bew&auml;sserungsaktor", "Bewässerungsaktor"},
		{"Bei Bet%E4tigung des Sensors", "Bei Betätigung des Sensors"},
		{"T%FCr %F6ffnen", "Tür öffnen"},
		{"%D6ffnen/Schlie%DFen", "Öffnen/Schließen"},
		{"%e4%f6%fc", "äöü"},
		{"T%FCr &amp; Tor", "Tür & Tor"},

		{"100 %", "100 %"},
		{"50 % of the level", "50 % of the level"},
		{"window 100% and closed", "window 100% and closed"},
		{"Leuchte (100%) geöffnet", "Leuchte (100%) geöffnet"},
		{"100%ab", "100%ab"},
		{"Aktion '%s'?", "Aktion '%s'?"},
		{"a%20b", "a%20b"},
		{"%F", "%F"},
		{"%", "%"},
		{"%%E4", "%ä"},
		{"%G4", "%G4"},
		{"", ""},
	} {
		if got := UnescapeUIText(tc.in); got != tc.want {
			t.Errorf("UnescapeUIText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
