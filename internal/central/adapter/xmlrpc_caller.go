// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"

	"sukramj.dev/go-hmrpc/xmlrpc"
)

// toXMLRPCInt32 narrows a Go integer to the int32 range XML-RPC `<i4>`
// can carry, clamping out-of-range inputs to the type bounds rather than
// silently wrapping. CCU parameters are well within int32; the clamp is
// a defensive guard against an overflowing conversion.
func toXMLRPCInt32(n int64) int32 {
	switch {
	case n > math.MaxInt32:
		return math.MaxInt32
	case n < math.MinInt32:
		return math.MinInt32
	default:
		return int32(n)
	}
}

// xmlrpcCaller bridges the XML-RPC transport client to the
// [backends.Caller] interface expected by the backend factory. It
// normalises Go scalars/slices into value.Value, calls the wire, and
// flattens the reply back into plain Go types so backend wrappers can
// reflect over maps/slices/scalars without knowing the value.Value
// hierarchy.
//
// The argument shapes are those of goToXMLRPCValue: nil, string, bool, the
// integer types int, int32 and int64 (sent as 32 bits, clamped to that range),
// float32 and float64, []string, []any and map[string]any of the same. Any
// other type is an error, not a call.
//
// client is the reliability stack in production, or the bare transport
// for the connectivity probe.
type xmlrpcCaller struct{ client hmrpc.Caller }

func (c *xmlrpcCaller) Call(ctx context.Context, method string, args ...any) (any, error) {
	reply, err := c.callRaw(ctx, method, args)
	if err != nil {
		return nil, err
	}
	return xmlRPCValueToGo(reply), nil
}

// callRaw encodes the Go args into value.Value params and returns the
// decoded reply Value untouched, so callers can flatten it to plain Go
// (Call) or preserve member order (CallOrdered).
func (c *xmlrpcCaller) callRaw(ctx context.Context, method string, args []any) (value.Value, error) {
	params := make([]value.Value, 0, len(args))
	for _, arg := range args {
		v, err := goToXMLRPCValue(arg)
		if err != nil {
			return nil, fmt.Errorf("arg to xmlrpc: %w", err)
		}
		params = append(params, v)
	}
	return c.client.Call(ctx, method, params...)
}

func goToXMLRPCValue(v any) (value.Value, error) {
	switch x := v.(type) {
	case nil:
		return value.Nil{}, nil
	case string:
		return value.String(x), nil
	case int:
		return value.Int(toXMLRPCInt32(int64(x))), nil
	case int32:
		return value.Int(x), nil
	case int64:
		return value.Int(toXMLRPCInt32(x)), nil
	case bool:
		return value.Bool(x), nil
	case float64:
		return value.Double(x), nil
	case float32:
		return value.Double(x), nil
	case []string:
		out := make(value.Array, 0, len(x))
		for _, s := range x {
			out = append(out, value.String(s))
		}
		return out, nil
	case []any:
		out := make(value.Array, 0, len(x))
		for _, e := range x {
			ev, err := goToXMLRPCValue(e)
			if err != nil {
				return nil, err
			}
			out = append(out, ev)
		}
		return out, nil
	case map[string]any:
		members := make([]value.Member, 0, len(x))
		for k, val := range x {
			mv, err := goToXMLRPCValue(val)
			if err != nil {
				return nil, err
			}
			members = append(members, value.Member{Name: k, Value: mv})
		}
		return value.Struct{Members: members}, nil
	}
	return nil, fmt.Errorf("unsupported arg %T", v)
}

func xmlRPCValueToGo(v value.Value) any {
	switch x := v.(type) {
	case value.Nil:
		return nil
	case value.String:
		return string(x)
	case value.Int:
		return int(x)
	case value.Bool:
		return bool(x)
	case value.Double:
		return float64(x)
	case value.DateTime:
		return x.Time().Format(xmlrpc.ISO8601CompactLayout)
	case value.Base64:
		return base64.StdEncoding.EncodeToString([]byte(x))
	case value.Array:
		out := make([]any, 0, len(x))
		for _, e := range x {
			out = append(out, xmlRPCValueToGo(e))
		}
		return out
	case value.Struct:
		out := make(map[string]any, len(x.Members))
		for _, m := range x.Members {
			out[m.Name] = xmlRPCValueToGo(m.Value)
		}
		return out
	}
	return nil
}
