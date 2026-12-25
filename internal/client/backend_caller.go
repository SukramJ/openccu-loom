// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// BackendCaller adapts [*InterfaceClient] to [backends.Caller] so
// the backend wrappers can drive calls through the reliability
// stack.
type BackendCaller struct {
	client   *InterfaceClient
	priority hmenum.CommandPriority
}

// NewBackendCaller constructs an adapter that drives every backend call
// at priority. Pass CommandPriorityLow for the normal wire path so reads
// and writes are subject to the throttle's bounded queue and pacing;
// reserve CommandPriorityCritical for paths that must bypass the queue
// (init/ping already bypass the throttle at a lower layer). The zero value
// is Critical, so an explicit priority is required — passing a bare 0
// silently runs the whole path at Critical.
func NewBackendCaller(c *InterfaceClient, priority hmenum.CommandPriority) *BackendCaller {
	return &BackendCaller{client: c, priority: priority}
}

// Call implements backends.Caller.
func (c *BackendCaller) Call(ctx context.Context, method string, args ...any) (any, error) {
	return c.client.Call(ctx, method, args, c.priority)
}

// CallAt implements backends.Caller: the same path as Call, at the
// priority the command carries rather than the one this caller was
// constructed with.
func (c *BackendCaller) CallAt(
	ctx context.Context, priority hmenum.CommandPriority, method string, args ...any,
) (any, error) {
	return c.client.Call(ctx, method, args, priority)
}

// Priority exposes the configured priority, useful in tests.
func (c *BackendCaller) Priority() hmenum.CommandPriority { return c.priority }

// Verify BackendCaller satisfies backends.Caller at compile time.
var _ backends.Caller = (*BackendCaller)(nil)
