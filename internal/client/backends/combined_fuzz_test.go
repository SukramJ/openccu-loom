// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package backends

import "testing"

// FuzzParseCombinedParameter feeds arbitrary values of the two combined
// parameters to their parser. The value is a string the interface process
// sends, so the parser must never panic, must answer a map only together
// with ok, and must only ever produce the parameters the combined value
// stands for.
func FuzzParseCombinedParameter(f *testing.F) {
	for _, seed := range []struct{ name, value string }{
		{parameterCombined, "L=100,L2=50"},
		{parameterCombined, "L=0"},
		{parameterCombined, "L2=200,X=1"},
		{parameterCombined, "L="},
		{parameterCombined, ""},
		{parameterCombined, ",,"},
		{parameterLevelCombined, "0x64,0x32"},
		{parameterLevelCombined, "0xC8,abc"},
		{parameterLevelCombined, "0x,0x"},
		{parameterLevelCombined, "1,2,3"},
		{"STATE", "1"},
	} {
		f.Add(seed.name, seed.value)
	}
	allowed := map[string]map[string]bool{
		parameterCombined:      {parameterLevel: true, parameterLevel2: true},
		parameterLevelCombined: {parameterLevel: true, parameterLevelSlats: true},
	}
	f.Fuzz(func(t *testing.T, name, value string) {
		got, ok := ParseCombinedParameter(name, value)
		if !ok {
			if got != nil {
				t.Fatalf("ParseCombinedParameter(%q, %q) = %v without ok", name, value, got)
			}
			return
		}
		keys, known := allowed[name]
		if !known {
			t.Fatalf("ParseCombinedParameter(%q, %q) parsed a parameter that is not combined", name, value)
		}
		if len(got) == 0 {
			t.Fatalf("ParseCombinedParameter(%q, %q) = ok with an empty map", name, value)
		}
		for k := range got {
			if !keys[k] {
				t.Fatalf("ParseCombinedParameter(%q, %q) produced %q", name, value, k)
			}
		}
	})
}
