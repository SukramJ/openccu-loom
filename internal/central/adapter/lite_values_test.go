// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"encoding/json"
	"reflect"
	"testing"

	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// TestTypedValueUsesParamsetDescription pins the re-typing of stream
// values: the described TYPE decides the XML-RPC kind, so a FLOAT sent as
// JSON 1 is a double again (the cache compares by kind), and without a
// description the JSON value keeps its natural type.
func TestTypedValueUsesParamsetDescription(t *testing.T) {
	t.Parallel()
	pd := func(ty hmenum.ParameterType) hmproto.ParameterData { return hmproto.ParameterData{Type: ty} }
	cases := []struct {
		name  string
		pd    hmproto.ParameterData
		known bool
		raw   string
		want  value.Value
	}{
		{"float from integral json", pd(hmenum.ParameterTypeFloat), true, `1`, value.Double(1)},
		{"float", pd(hmenum.ParameterTypeFloat), true, `21.5`, value.Double(21.5)},
		{"integer", pd(hmenum.ParameterTypeInteger), true, `3`, value.Int(3)},
		{"integer rounds half away", pd(hmenum.ParameterTypeInteger), true, `2.5`, value.Int(3)},
		{"enum", pd(hmenum.ParameterTypeEnum), true, `2`, value.Int(2)},
		{"bool", pd(hmenum.ParameterTypeBool), true, `true`, value.Bool(true)},
		{"bool from number", pd(hmenum.ParameterTypeBool), true, `0`, value.Bool(false)},
		{"action", pd(hmenum.ParameterTypeAction), true, `true`, value.Bool(true)},
		{"string", pd(hmenum.ParameterTypeString), true, `"x"`, value.String("x")},
		{"string from number", pd(hmenum.ParameterTypeString), true, `1.25`, value.String("1.25")},
		{"unknown integral", hmproto.ParameterData{}, false, `7`, value.Int(7)},
		{"unknown fractional", hmproto.ParameterData{}, false, `7.5`, value.Double(7.5)},
		{"unknown string", hmproto.ParameterData{}, false, `"a"`, value.String("a")},
		{"unknown null", hmproto.ParameterData{}, false, `null`, value.Nil{}},
		{"unknown array", hmproto.ParameterData{}, false, `[1,"a"]`, value.Array{value.Int(1), value.String("a")}},
		{"not json", pd(hmenum.ParameterTypeFloat), true, `{`, value.Nil{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := typedValue(tc.pd, tc.known, json.RawMessage(tc.raw))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("typedValue(%s, %v, %s) = %#v, want %#v", tc.pd.Type, tc.known, tc.raw, got, tc.want)
			}
		})
	}
}
