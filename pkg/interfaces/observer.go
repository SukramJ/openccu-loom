// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package interfaces

import "sukramj.dev/go-hmrpc"

// TransportObserver receives per-request lifecycle callbacks from a
// southbound transport (XML-RPC, BIN-RPC, JSON-RPC). It is go-hmrpc's
// [hmrpc.Observer], so an observer Loom builds plugs into the module's
// clients without an adapter. Implementations fan out to health
// recording and slow-call logging.
//
// Start runs on the calling goroutine with the call's ctx; neither method
// may block on I/O.
type TransportObserver = hmrpc.Observer

// RequestInfo identifies one observed call: protocol, method, host and
// interface.
type RequestInfo = hmrpc.Context

// RequestResult is the outcome of one observed call.
type RequestResult = hmrpc.Result

// RequestSpan is the observer's own handle for one call; the transport
// passes it back to End unchanged.
type RequestSpan = hmrpc.Span

// NoopObserver observes nothing.
type NoopObserver = hmrpc.NopObserver
