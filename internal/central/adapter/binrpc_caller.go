// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"fmt"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"
)

// binrpcCaller bridges a [binrpc.Client] to the [backends.Caller]
// interface. BIN-RPC uses the same value types as XML-RPC but with a
// compact binary codec; the xmlrpcCaller conversion helpers are reused
// here because BIN-RPC values share the value.Value hierarchy.
//
// client is the reliability stack in production, or the bare transport
// for the connectivity probe.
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
