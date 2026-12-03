// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package rpcserver

import (
	"errors"

	"sukramj.dev/go-hmrpc/callback"
)

// Handlers is implemented by an object that wants to receive CCU
// callbacks. It is go-hmrpc's [callback.Handler]: both listeners serve a
// central through [callback.NewMux], so the method table, the argument
// decoding and the fault rules are the module's, and this package keeps
// only the routing to the right central.
type Handlers = callback.Handler

// ErrNoHandlers is returned when a callback arrives for an unknown
// central/interface.
var ErrNoHandlers = errors.New("rpcserver: no handlers registered")
