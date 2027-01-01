// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// waitForRun polls the run until it has left the running state.
func waitForRun(t *testing.T, a *BackupAdapter, id string) hmapi.BackupRun {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		run, err := a.BackupRun(context.Background(), id)
		if err != nil {
			t.Fatalf("BackupRun(%s): %v", id, err)
		}
		if run.State != hmapi.BackupRunRunning {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s is still running", id)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestPruneKeepsBackupsNobodyScheduled pins what keep_last may delete: an
// archive somebody asked for is theirs, however old it is.
func TestPruneKeepsBackupsNobodyScheduled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	reg := newRegistryWith(t, "alpha")
	wireCreateBackup(t, reg, "alpha", func(context.Context) ([]byte, error) {
		return validSbkArchive(t), nil
	})
	dir := t.TempDir()
	storage, err := NewFilesystemBackupStorage(dir)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	a := NewBackupAdapter(reg).SetStorage(storage)

	manual, err := a.CreateBackupForCentral(ctx, "alpha")
	if err != nil {
		t.Fatalf("manual: %v", err)
	}
	scheduled := make([]string, 3)
	for i := range scheduled {
		if scheduled[i], err = a.CreateScheduledBackupForCentral(ctx, "alpha"); err != nil {
			t.Fatalf("scheduled: %v", err)
		}
	}
	// Oldest first, the manual one oldest of all.
	for i, id := range append([]string{manual}, scheduled...) {
		mt := time.Date(2026, 1, 1, i, 0, 0, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(dir, id+".sbk"), mt, mt); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
	}

	if err := a.Prune(ctx, "alpha", 1); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	list, err := a.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := map[string]bool{}
	for _, e := range list {
		got[e.ID] = e.Scheduled
	}
	want := map[string]bool{manual: false, scheduled[2]: true}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("after keep_last 1: %v (id → scheduled), want %v", got, want)
	}
	// The markers of the pruned ones are gone with them.
	left, err := filepath.Glob(filepath.Join(dir, "*"+backupScheduledSuffix))
	if err != nil || len(left) != 1 {
		t.Errorf("markers left: %v (%v), want the one of %s", left, err, scheduled[2])
	}
}

// TestBackupRunTellsTheOutcome pins that whoever triggered a backup learns
// how it ended, the failure above all: it used to be in the log only.
func TestBackupRunTellsTheOutcome(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	reg := newRegistryWith(t, "alpha")
	release := make(chan struct{})
	outcome := errors.New("the CCU is busy")
	wireCreateBackup(t, reg, "alpha", func(context.Context) ([]byte, error) {
		<-release
		if outcome != nil {
			return nil, outcome
		}
		return validSbkArchive(t), nil
	})
	storage, err := NewFilesystemBackupStorage(t.TempDir())
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	a := NewBackupAdapter(reg).SetStorage(storage)

	id, err := a.TriggerBackupForCentral(ctx, "alpha")
	if err != nil {
		t.Fatalf("trigger: %v", err)
	}
	run, err := a.BackupRun(ctx, id)
	if err != nil || run.State != hmapi.BackupRunRunning || run.Central != "alpha" || run.StartedAt == nil {
		t.Fatalf("while it runs: %+v, %v", run, err)
	}
	close(release)
	run = waitForRun(t, a, id)
	if run.State != hmapi.BackupRunFailed || !strings.Contains(run.Error, "the CCU is busy") || run.FinishedAt == nil || run.Backup != nil {
		t.Errorf("after a failure: %+v", run)
	}

	outcome = nil
	if id, err = a.TriggerBackup(ctx); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	run = waitForRun(t, a, id)
	if run.State != hmapi.BackupRunSucceeded || run.Backup == nil || run.Backup.ID != id || run.Error != "" {
		t.Errorf("after a success: %+v", run)
	}

	// Another adapter on the same storage is the daemon after a restart.
	restarted := NewBackupAdapter(reg).SetStorage(storage)
	if run, err = restarted.BackupRun(ctx, id); err != nil || run.State != hmapi.BackupRunSucceeded || run.Central != "alpha" {
		t.Errorf("after a restart: %+v, %v", run, err)
	}

	if err := a.Delete(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for _, gone := range []string{id, "alpha-20200101-000000"} {
		if _, err := a.BackupRun(ctx, gone); !errors.Is(err, hmerr.ErrBackupNotFound) {
			t.Errorf("BackupRun(%s) = %v, want not found", gone, err)
		}
	}
}

// TestBackupRunWithoutStorageFailed pins that an archive nobody kept is no
// success.
func TestBackupRunWithoutStorageFailed(t *testing.T) {
	t.Parallel()
	reg := newRegistryWith(t, "alpha")
	wireCreateBackup(t, reg, "alpha", func(context.Context) ([]byte, error) {
		return validSbkArchive(t), nil
	})
	a := NewBackupAdapter(reg)
	id, err := a.TriggerBackupForCentral(context.Background(), "alpha")
	if err != nil {
		t.Fatalf("trigger: %v", err)
	}
	if run := waitForRun(t, a, id); run.State != hmapi.BackupRunFailed || run.Error == "" {
		t.Errorf("run = %+v, want failed", run)
	}
}

// TestBackupRunsAreBounded pins the memory of a daemon that runs for months,
// and that a run still going is never the one forgotten.
func TestBackupRunsAreBounded(t *testing.T) {
	t.Parallel()
	var runs backupRuns
	runs.start("running", "alpha")
	for i := range 3 * maxBackupRuns {
		id := fmt.Sprintf("run-%d", i)
		runs.start(id, "alpha")
		runs.finish(id, errors.New("no"))
	}
	if n := len(runs.byID); n > maxBackupRuns {
		t.Errorf("%d runs kept, want at most %d", n, maxBackupRuns)
	}
	if _, ok := runs.get("running"); !ok {
		t.Error("the run still going was forgotten")
	}
	if _, ok := runs.get(fmt.Sprintf("run-%d", 3*maxBackupRuns-1)); !ok {
		t.Error("the newest run was forgotten")
	}
}
