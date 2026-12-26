// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub

import (
	"context"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// changeLog is where the hub and every object it holds record a change made
// on the CCU. The REST handlers, the WebSocket commands and the MQTT command
// topics all end in the methods of these objects, so an entry written here
// covers each of them and none twice.
//
// The hub hands one log to the objects as it takes them in; the recorder
// arrives later, when the daemon wires the central. A nil log records
// nothing.
type changeLog struct {
	centralName string

	mu  sync.RWMutex
	rec audit.Recorder
}

func (l *changeLog) setRecorder(rec audit.Recorder) {
	l.mu.Lock()
	l.rec = rec
	l.mu.Unlock()
}

// record writes one entry, with this hub's central and the surface the
// change came in on.
func (l *changeLog) record(ctx context.Context, e audit.Entry) {
	if l == nil {
		return
	}
	l.mu.RLock()
	rec := l.rec
	l.mu.RUnlock()
	e.Central = l.centralName
	e.Note = audit.SourceNote(ctx, e.Note)
	audit.RecordFrom(ctx, rec, e)
}

// isPersonal reports whether ctx came in on a surface that names who is
// asking. A message broker does not: its topics carry the regular writes of
// automations, which would bury the changes people make.
func isPersonal(ctx context.Context) bool {
	switch hmreqctx.SurfaceFromContext(ctx) {
	case hmenum.SurfaceREST, hmenum.SurfaceWebSocket, hmenum.SurfaceMCP:
		return true
	default:
		return false
	}
}

// SetAuditRecorder wires the audit sink for every change made through this
// hub. It returns the teardown that takes the sink away again.
func (h *Hub) SetAuditRecorder(rec audit.Recorder) (remove func()) {
	h.changes.setRecorder(rec)
	return func() { h.changes.setRecorder(nil) }
}
