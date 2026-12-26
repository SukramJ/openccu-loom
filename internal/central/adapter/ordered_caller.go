// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/base64"

	"sukramj.dev/go-hmrpc/value"

	"sukramj.dev/go-hmrpc/xmlrpc"

	"github.com/SukramJ/openccu-loom/internal/orderedjson"
)

// xmlRPCValueToOrdered converts a decoded value.Value into the
// order-preserving [orderedjson] model. Unlike [xmlRPCValueToGo] it keeps
// struct member order, which the device-definition export
// (internal/model/device/definitionexport) writes as it arrived. BIN-RPC shares the
// value.Value hierarchy, so the same converter serves both transports.
//
// Scalars map to the narrowest type the [orderedjson] encoder formats like
// orjson: integers to int64, doubles to float64 (orjson float repr), strings
// verbatim. dateTime/base64 do not occur in device or paramset descriptions;
// they degrade to their textual forms defensively rather than failing.
func xmlRPCValueToOrdered(v value.Value) any {
	switch x := v.(type) {
	case value.Nil:
		return nil
	case value.String:
		return string(x)
	case value.Int:
		return int64(x)
	case value.Bool:
		return bool(x)
	case value.Double:
		return float64(x)
	case value.DateTime:
		return x.Time().Format(xmlrpc.ISO8601CompactLayout)
	case value.Base64:
		return base64.StdEncoding.EncodeToString([]byte(x))
	case value.Array:
		out := make(orderedjson.Array, 0, len(x))
		for _, e := range x {
			out = append(out, xmlRPCValueToOrdered(e))
		}
		return out
	case value.Struct:
		out := orderedjson.NewObject(len(x.Members))
		for _, m := range x.Members {
			out.Set(m.Name, xmlRPCValueToOrdered(m.Value))
		}
		return out
	}
	return nil
}

// CallOrdered issues an XML-RPC call and returns the reply as an
// order-preserving [orderedjson] value. It mirrors [xmlrpcCaller.Call] but
// taps the decoded value.Value before it is flattened into an unordered map.
func (c *xmlrpcCaller) CallOrdered(ctx context.Context, method string, args ...any) (any, error) {
	reply, err := c.callRaw(ctx, method, args)
	if err != nil {
		return nil, err
	}
	return xmlRPCValueToOrdered(reply), nil
}

// CallOrdered issues a BIN-RPC call and returns the reply as an
// order-preserving [orderedjson] value. CUxD speaks the value.Value type
// set over a binary codec, so the xmlrpc converter applies unchanged.
func (c *binrpcCaller) CallOrdered(ctx context.Context, method string, args ...any) (any, error) {
	reply, err := c.callRaw(ctx, method, args)
	if err != nil {
		return nil, err
	}
	return xmlRPCValueToOrdered(reply), nil
}
