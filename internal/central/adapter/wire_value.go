// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// ParamValueFromWire collapses a typed XML-RPC value into a
// [hmtypes.ParamValue] so downstream consumers don't have to handle
// the sum type. Lives in the adapter layer, which owns the xmlrpc
// import; the domain EventCoordinator receives a [hmtypes.ParamValue]
// directly and remains free of transport dependencies.
func ParamValueFromWire(v value.Value) hmtypes.ParamValue {
	switch x := v.(type) {
	case nil, value.Nil:
		return hmtypes.NoneValue()
	case value.Bool:
		return hmtypes.BoolValue(bool(x))
	case value.Int:
		return hmtypes.IntValue(int(x))
	case value.Double:
		return hmtypes.FloatValue(float64(x))
	case value.String:
		return hmtypes.StringValue(string(x))
	case value.Array:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(value.String); ok {
				out = append(out, string(s))
			}
		}
		return hmtypes.ListValue(out)
	default:
		return hmtypes.NoneValue()
	}
}
