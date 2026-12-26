// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Tests the xmlrpc-wire → hmtypes.ParamValue conversion the adapter performs on
// behalf of the (now transport-agnostic) EventCoordinator.
package adapter

import (
	"reflect"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

func TestParamValueFromWire(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   value.Value
		want hmtypes.ParamValue
	}{
		{"nil interface", nil, hmtypes.NoneValue()},
		{"NilValue", value.Nil{}, hmtypes.NoneValue()},
		{"bool", value.Bool(true), hmtypes.BoolValue(true)},
		{"int", value.Int(7), hmtypes.IntValue(7)},
		{"double maps to float", value.Double(1.5), hmtypes.FloatValue(1.5)},
		{"string", value.String("hi"), hmtypes.StringValue("hi")},
		{
			"array keeps only the string members",
			value.Array{value.String("a"), value.Int(42), value.String("b")},
			hmtypes.ListValue([]string{"a", "b"}),
		},
		{"unknown wire type maps to none", value.DateTime(time.Now()), hmtypes.NoneValue()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ParamValueFromWire(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ParamValueFromWire(%v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}
