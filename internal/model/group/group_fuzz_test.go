// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package group

import (
	"reflect"
	"testing"
)

// FuzzParseGroupList feeds arbitrary text to the groups.gson decoder. The
// payload is whatever the CCU's file holds, so the decoder must never
// panic, must answer either groups or an error, and must decode the same
// text the same way twice.
func FuzzParseGroupList(f *testing.F) {
	for _, seed := range []string{
		"", "-1", " -1 ", "{}", `{"groups":[]}`, twoGroupsPayload,
		`{"groups":[{"id":1,"groupProperties":{"NAME":7,"FORBID_SINGLE_OPERATION":true}}]}`,
		`{"groups":[{"groupMembers":[{"id":""}]}]}`, `{"groups":null}`, `[`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := ParseGroupList(raw)
		if err != nil {
			if got != nil {
				t.Fatalf("error %v with groups %v; an error must carry no groups", err, got)
			}
			return
		}
		if got == nil {
			t.Fatal("nil groups without an error; callers rely on a non-nil slice")
		}
		again, err := ParseGroupList(raw)
		if err != nil || !reflect.DeepEqual(got, again) {
			t.Fatalf("second decode differs: %v / %v (err %v)", got, again, err)
		}
	})
}
