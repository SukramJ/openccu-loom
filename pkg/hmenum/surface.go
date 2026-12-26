// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// Surface names the north-bound surface a command entered the daemon
// through. Every ingress stamps it on the request context
// (hmreqctx.WithSurface); a south-bound write whose context carries none is
// recorded as [SurfaceUnknown], never attributed by guess.
type Surface string

// Surface values.
const (
	SurfaceREST      Surface = "rest"
	SurfaceWebSocket Surface = "websocket"
	SurfaceMQTT      Surface = "mqtt"
	SurfaceMCP       Surface = "mcp"
	SurfaceMatter    Surface = "matter"
	// SurfaceDaemon is a write the daemon starts on its own: a repair, a
	// refresh, a timer it owns.
	SurfaceDaemon  Surface = "daemon"
	SurfaceUnknown Surface = "unknown"
)

// String returns the wire representation.
func (s Surface) String() string { return string(s) }
