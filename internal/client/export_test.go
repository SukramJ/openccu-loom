// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import rpcrel "sukramj.dev/go-hmrpc/reliability"

// GuardedCaller exposes guardedCaller to the external test package, so its
// tests run a client over the same real reliability stack.
var GuardedCaller = guardedCaller

// FastPolicy exposes fastPolicy to the external test package.
func FastPolicy() rpcrel.Policy { return fastPolicy() }
