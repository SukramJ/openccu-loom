// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"fmt"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/value"

	"sukramj.dev/go-hmrpc/binrpc"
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

// binrpcAnnouncer sends CUxD init/deinit calls via the outbound
// BIN-RPC client. CUxD expects the same two-arg init(callbackURL,
// interfaceID) shape as XML-RPC.
type binrpcAnnouncer struct{ client *binrpc.Client }

func newBINRPCAnnouncer(c *binrpc.Client) *binrpcAnnouncer {
	return &binrpcAnnouncer{client: c}
}

// Init registers the BIN-RPC callback URL with CUxD.
func (a *binrpcAnnouncer) Init(ctx context.Context, interfaceID, callbackURL string) error {
	_, err := a.client.Call(
		ctx, "init",
		value.String(callbackURL),
		value.String(interfaceID),
	)
	if err != nil {
		return fmt.Errorf("binrpc init: %w", err)
	}
	return nil
}

// Deinit deregisters callbackURL with CUxD. The second parameter is omitted
// — see [xmlrpcAnnouncer.Deinit] for why the interface id must not be sent.
func (a *binrpcAnnouncer) Deinit(ctx context.Context, callbackURL string) error {
	_, err := a.client.Call(
		ctx, "init",
		value.String(callbackURL),
	)
	if err != nil {
		return fmt.Errorf("binrpc deinit: %w", err)
	}
	return nil
}
