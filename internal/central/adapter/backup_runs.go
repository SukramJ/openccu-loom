// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// maxBackupRuns bounds how many triggered runs are remembered. A run is asked
// for while it goes and shortly after, so this only has to outlast the
// callers that are still waiting.
const maxBackupRuns = 50

// backupRuns remembers the runs somebody triggered, so the caller who was
// answered with an id can learn how the run ended. It lives in memory: what
// outlasts the daemon is the archive, and [BackupAdapter.BackupRun] reads a
// success from there. The zero value is ready.
type backupRuns struct {
	mu    sync.Mutex
	byID  map[string]hmapi.BackupRun
	order []string // oldest first
}

// start remembers a run that begins now.
func (r *backupRuns) start(id, centralName string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = make(map[string]hmapi.BackupRun)
	}
	now := time.Now().UTC()
	r.byID[id] = hmapi.BackupRun{ID: id, Central: centralName, State: hmapi.BackupRunRunning, StartedAt: &now}
	r.order = append(r.order, id)
	for len(r.order) > maxBackupRuns {
		// The oldest one that ended. One still going has a caller waiting.
		i := slices.IndexFunc(r.order, func(id string) bool { return r.byID[id].State != hmapi.BackupRunRunning })
		if i < 0 {
			return
		}
		delete(r.byID, r.order[i])
		r.order = slices.Delete(r.order, i, i+1)
	}
}

// finish records how a run ended.
func (r *backupRuns) finish(id string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.byID[id]
	if !ok {
		return
	}
	now := time.Now().UTC()
	run.FinishedAt = &now
	run.State = hmapi.BackupRunSucceeded
	if err != nil {
		run.State, run.Error = hmapi.BackupRunFailed, err.Error()
	}
	r.byID[id] = run
}

func (r *backupRuns) get(id string) (hmapi.BackupRun, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.byID[id]
	return run, ok
}

// BackupRun implements [interfaces.BackupService]. A stored archive is a run
// that succeeded, whoever started it and whether or not the daemon restarted
// since; a run that is going or has failed is known only to the daemon that
// started it. Everything else is [hmerr.ErrBackupNotFound]: never started,
// deleted, or lost with a restart.
func (a *BackupAdapter) BackupRun(ctx context.Context, id string) (hmapi.BackupRun, error) {
	run, known := a.runs.get(id)
	if known && run.State != hmapi.BackupRunSucceeded {
		return run, nil
	}
	entries, err := a.List(ctx)
	if err != nil {
		return hmapi.BackupRun{}, err
	}
	i := slices.IndexFunc(entries, func(e hmapi.BackupEntry) bool { return e.ID == id })
	if i < 0 {
		return hmapi.BackupRun{}, fmt.Errorf("backup %s: %w", id, hmerr.ErrBackupNotFound)
	}
	if !known {
		run = hmapi.BackupRun{ID: id, Central: entries[i].Central, State: hmapi.BackupRunSucceeded}
	}
	run.Backup = &entries[i]
	return run, nil
}
