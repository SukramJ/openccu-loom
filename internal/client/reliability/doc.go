// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package reliability holds the daemon's own bookkeeping around southbound
// calls: the command tracker, which keeps sent values until the CCU's echo,
// the in-flight tracker, which holds values while a write is on the wire, and
// the contract the incident timeline is recorded through.
//
// The call path itself — circuit breaker, retry, per-class throttles and
// read coalescing — is go-hmrpc's reliability package; [InterfaceClient]
// runs every call through it. Nothing here depends on a transport.
package reliability
