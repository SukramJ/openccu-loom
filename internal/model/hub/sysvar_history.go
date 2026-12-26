// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub

import (
	"context"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// SysvarRecord is what the daemon knows about a system variable beyond its
// definition: the confirmed value and when it last saw it and saw it change.
type SysvarRecord struct {
	Value         hmtypes.ParamValue
	LastSeenAt    time.Time
	LastChangedAt time.Time
}

// SysvarHistory carries [SysvarRecord]s across daemon restarts. The CCU
// cannot: ReGa stamps every variable with its own start time when it loads
// them, so its timestamp does not say when a value last changed.
//
// Recall is answered from memory, during a scan; Store writes the complete
// set of one central, keyed by [Sysvar.KeySegment].
type SysvarHistory interface {
	Recall(key string) (SysvarRecord, bool)
	Store(ctx context.Context, records map[string]SysvarRecord) error
}

// SetSysvarHistory installs the history the hub recalls new variables from
// and stores observed ones to. Nil removes it.
func (h *Hub) SetSysvarHistory(hist SysvarHistory) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sysvarHistory = hist
}

func (h *Hub) history() SysvarHistory {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sysvarHistory
}

// PrimeSysvar hands a newly created variable the record a previous daemon
// run stored for it. A scan calls it after the variable's identity is
// applied ([Sysvar.ApplyMeta]) and before its first value, so a value that
// did not change across the restart keeps its change time.
func (h *Hub) PrimeSysvar(s *Sysvar) {
	if s == nil {
		return
	}
	hist := h.history()
	if hist == nil {
		return
	}
	if r, ok := hist.Recall(s.KeySegment()); ok {
		s.recall(r)
	}
}

// StoreSysvars writes the record of every observed variable to the
// history. A scan calls it once it has brought the variable set in line
// with the CCU, so a variable the CCU no longer reports leaves the history
// with it.
func (h *Hub) StoreSysvars(ctx context.Context) error {
	hist := h.history()
	if hist == nil {
		return nil
	}
	records := make(map[string]SysvarRecord)
	for _, s := range h.Sysvars() {
		if r, ok := s.Record(); ok {
			records[s.KeySegment()] = r
		}
	}
	return hist.Store(ctx, records)
}
