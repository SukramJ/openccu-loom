// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"log/slog"
	"runtime/debug"
)

// SafeGo starts fn in a new goroutine and ensures that any panic does not
// tear down the whole program: the stack trace is logged at slog.LevelError
// and the goroutine exits cleanly.
//
// Used by the adapter's background tasks — among them the central bring-up,
// the refresh after CONFIG_PENDING, the event bridge's schedule loads, the
// liveness poll and the openccu-lite metadata stream. The caller owns the
// goroutine's lifetime; SafeGo only recovers and logs.
//
// `name` identifies the goroutine in the log and should be a static
// identifier (e.g. the function name or a job tag).
// fn may be nil — in that case nothing happens.
//
// loom:reachable:reason="utility wrapper for panic-safe goroutines; called from central_bringup.go, auto_refresh.go, eventbridge.go's background tasks and rega_liveness.go's poller, among others"
func SafeGo(name string, fn func()) {
	if fn == nil {
		return
	}
	go runSafely(slog.Default(), name, fn)
}

// runSafely runs fn and logs a panic of it instead of passing it on. It is
// for a task that serves one interface or device: its defect must not take
// every central down.
func runSafely(logger *slog.Logger, name string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error(
				"adapter goroutine panicked",
				slog.String("name", name),
				slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())),
			)
		}
	}()
	fn()
}
