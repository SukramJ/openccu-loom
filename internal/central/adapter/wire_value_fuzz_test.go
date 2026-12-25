// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"strings"
	"testing"

	"sukramj.dev/go-hmrpc/value"
	"sukramj.dev/go-hmrpc/xmlrpc"

	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// FuzzParamValueFromWire decodes arbitrary XML-RPC values the way an event
// callback carries them and collapses each through ParamValueFromWire. The
// value comes from the interface process, so the conversion must never
// panic and must keep the kind it was sent with: a scalar stays that
// scalar, an array becomes a list, everything else becomes None.
func FuzzParamValueFromWire(f *testing.F) {
	for _, seed := range []string{
		"<boolean>1</boolean>", "<i4>-7</i4>", "<int>2147483647</int>",
		"<double>0.5</double>", "<double>1e309</double>", "<string>ÄÖÜ</string>",
		"plain text", "<nil/>", "<base64>AAEC</base64>",
		"<dateTime.iso8601>20261203T12:00:00</dateTime.iso8601>",
		"<array><data><value>a</value><value><i4>1</i4></value></data></array>",
		"<struct><member><name>L</name><value><i4>1</i4></value></member></struct>",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, inner string) {
		call := `<?xml version="1.0"?><methodCall><methodName>event</methodName><params>` +
			`<param><value>` + inner + `</value></param></params></methodCall>`
		mc, err := xmlrpc.DecodeCall(strings.NewReader(call))
		if err != nil || len(mc.Params) != 1 {
			return
		}
		v := mc.Params[0]
		got := ParamValueFromWire(v)
		want := hmtypes.ValueKindNone
		switch x := v.(type) {
		case value.Bool:
			want = hmtypes.ValueKindBool
		case value.Int:
			want = hmtypes.ValueKindInt
		case value.Double:
			want = hmtypes.ValueKindFloat
		case value.String:
			want = hmtypes.ValueKindString
		case value.Array:
			want = hmtypes.ValueKindList
			if len(got.List) > len(x) {
				t.Fatalf("list of %d from an array of %d", len(got.List), len(x))
			}
		}
		if got.Kind != want {
			t.Fatalf("%T became %v, want %v", v, got.Kind, want)
		}
	})
}
