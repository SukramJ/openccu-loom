// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

// Package reliability holds the daemon's own bookkeeping around southbound
// calls: the ping/pong tracker, the command tracker behind optimistic
// updates, the in-flight tracker that stages values while a write is on the
// wire, and the incident records they produce.
//
// The call path itself — circuit breaker, retry, per-class throttles and
// read coalescing — is go-hmrpc's reliability package; [InterfaceClient]
// runs every call through it. Nothing here depends on a transport.
package reliability
