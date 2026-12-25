// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package connwatch translates the events of a go-hmrpc ccu.Connection
// into the daemon's own vocabulary (ADR 0094): the interface states and
// failure reasons of [hmenum], the connection, recovery, breaker and
// ping/pong events of [hmevent] on a central's event bus, and the recovery
// bookkeeping the metrics and the central-state evaluation read.
//
// A [Watcher] is the ccu.Watcher of one central's connection. It never
// publishes on the goroutine that reports the event: go-hmrpc requires
// Notify not to block and not to call back into the connection, and the
// event bus runs its handlers on the publishing goroutine. Events are
// queued in order and published by the watcher's own goroutine.
//
// [Watcher.Reconnect] turns the asynchronous ccu.Connection.Reconnect into
// the blocking request the REST reconnect endpoint answers with.
package connwatch
