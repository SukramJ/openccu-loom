// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"
)

// binrpcCaller is the call side of the CUxD backend: it takes and returns
// plain Go values over a [hmrpc.Caller]. BIN-RPC carries the same value types
// as XML-RPC in a binary encoding, so the conversion helpers of xmlrpcCaller
// serve here as well.
type binrpcCaller struct{ client hmrpc.Caller }

func (c *binrpcCaller) Call(ctx context.Context, method string, args ...any) (any, error) {
	reply, err := c.callRaw(ctx, method, args)
	if err != nil {
		return nil, err
	}
	return xmlRPCValueToGo(reply), nil
}

// callRaw encodes the Go args into value.Value params (CUxD shares the
// XML-RPC value set) and returns the decoded reply Value untouched.
func (c *binrpcCaller) callRaw(ctx context.Context, method string, args []any) (value.Value, error) {
	params := make([]value.Value, 0, len(args))
	for _, arg := range args {
		v, err := goToXMLRPCValue(arg)
		if err != nil {
			return nil, fmt.Errorf("arg to binrpc: %w", err)
		}
		params = append(params, v)
	}
	return c.client.Call(ctx, method, params...)
}
