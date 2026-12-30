// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"log/slog"
	"net/netip"
	"sync"
	"time"
)

// refusalWarnInterval is the least time between two warnings about refused
// callback connections. A CCU behind an address translation connects for every
// event, and one line a minute is enough to find the cause.
const refusalWarnInterval = time.Minute

// refusalWarning logs a refused callback connection as a warning that names
// the peer and the setting. A CCU whose address reaches the daemon rewritten
// (a container network, a NAT, a second network interface) otherwise comes up,
// reports live and never delivers a value, with nothing to say why.
type refusalWarning struct {
	logger *slog.Logger

	mu         sync.Mutex
	last       time.Time
	suppressed int
}

func newRefusalWarning(logger *slog.Logger) *refusalWarning {
	return &refusalWarning{logger: logger}
}

// refused logs the connection peer opened on listener at time at, unless a
// warning was logged less than [refusalWarnInterval] before. Safe for
// concurrent use; it runs on the listeners' accept paths.
func (w *refusalWarning) refused(listener string, peer netip.Addr, at time.Time) {
	w.mu.Lock()
	if !w.last.IsZero() && at.Sub(w.last) < refusalWarnInterval {
		w.suppressed++
		w.mu.Unlock()
		return
	}
	suppressed := w.suppressed
	w.last, w.suppressed = at, 0
	w.mu.Unlock()
	w.logger.Warn("callback.peer.refused",
		slog.String("listener", listener),
		slog.String("peer", peer.Unmap().String()),
		slog.Int("suppressed", suppressed),
		slog.String("reason", "the address belongs to no configured CCU"),
		slog.String("remedy", "if this is your CCU, use this address as its host, or switch callback.restrict_source_ips off in the settings when a NAT or container network rewrites it"))
}
