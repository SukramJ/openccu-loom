// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package reliability

import (
	"context"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// IncidentRecorder is the contract every reliability primitive uses to log an
// incident into a persistent backend. The daemon's implementation is the
// recorder the central adapter resolves lazily from the cache coordinator
// (cacheIncidentRecorder in internal/central/adapter/reliability_wiring.go),
// which forwards to the store-backed recorder once it is installed.
//
// In Go the contract is synchronous but the recorder may dispatch
// asynchronously internally.
type IncidentRecorder interface {
	// RecordIncident persists one incident. The implementation is
	// expected to handle deduplication (e.g. SQLite BumpIfRecent).
	// Errors are logged but not propagated — incidents are best-effort.
	RecordIncident(ctx context.Context, inc IncidentRecord) error
}

// IncidentRecord is the wire-format-neutral payload an
// [IncidentRecorder] consumes. Source-specific helpers (e.g.
// `WirePingPongIncidents`) build these and pass them on.
type IncidentRecord struct {
	CentralName string
	InterfaceID string
	Type        hmenum.IncidentType
	Severity    hmenum.IncidentSeverity
	Message     string
	Details     string
}

// WirePingPongIncidents installs a [PingPongTracker.SetMismatchHook]
// that records every mismatch as an incident. Pass nil to disable.
//
// Severity defaults to Warning for pending-mismatches (PING sent but
// no PONG within TTL) and Error for unknown-mismatches (PONG arrived
// without a matching PING — possible CCU restart).
func WirePingPongIncidents(t *PingPongTracker, rec IncidentRecorder, centralName, iface string) {
	if t == nil || rec == nil {
		return
	}
	t.SetMismatchHook(func(m Mismatch) {
		sev := hmenum.IncidentSeverityWarning
		msg := "ping/pong: pending TTL exceeded"
		if m.Kind == hmenum.PingPongMismatchUnknown {
			// PingPongMismatchPending is handled by the default severity/message above.
			sev = hmenum.IncidentSeverityError
			msg = "ping/pong: unknown PONG (CCU restart?)"
		}
		_ = rec.RecordIncident(context.Background(), IncidentRecord{
			CentralName: centralName,
			InterfaceID: iface,
			Type:        hmenum.IncidentTypePingPongMismatch,
			Severity:    sev,
			Message:     msg,
			Details:     m.ID,
		})
	})
}
