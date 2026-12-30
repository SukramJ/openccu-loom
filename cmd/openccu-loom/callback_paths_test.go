// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/adapter"
)

// TestCallbackPathsSurviveARestart pins that two runs of the daemon over one
// database announce the same callback path, that the release of the central's
// name stays owed until it was made, and that a cancelled bring-up reads the
// stored path too.
func TestCallbackPathsSurviveARestart(t *testing.T) {
	t.Parallel()
	db := openTestLoomDB(t)
	run := func(ctx context.Context) adapter.CallbackPath {
		return callbackPaths(db, slog.New(slog.DiscardHandler))(ctx, "ccu1")
	}
	first := run(t.Context())
	if first.Segment == "" || first.NameReleased == nil {
		t.Fatalf("first run: empty=%v release owed=%v", first.Segment == "", first.NameReleased != nil)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	second := run(cancelled)
	if second.Segment != first.Segment || second.NameReleased == nil {
		t.Fatalf("second run: same=%v release owed=%v, want the stored path and the release still owed",
			second.Segment == first.Segment, second.NameReleased != nil)
	}
	second.NameReleased(t.Context())
	if third := run(t.Context()); third.Segment != first.Segment || third.NameReleased != nil {
		t.Fatalf("after the release: same=%v release owed=%v", third.Segment == first.Segment, third.NameReleased != nil)
	}
}

// TestCallbackPathsWithoutAStoreStaySecret pins the fallback: with no database,
// or one that fails, a path is drawn. It is never empty, which would put the
// central's name back on the wire, and never logged.
func TestCallbackPathsWithoutAStoreStaySecret(t *testing.T) {
	t.Parallel()
	closed := openTestLoomDB(t)
	_ = closed.Close()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	path := callbackPaths(closed, logger)(t.Context(), "ccu1").Segment
	if len(path) < 26 {
		t.Fatalf("failing store: a path of %d characters", len(path))
	}
	if !strings.Contains(logs.String(), "callback.path.store_failed") {
		t.Fatal("a failing store is not reported")
	}
	if strings.Contains(logs.String(), path) {
		t.Fatal("the log carries the callback path")
	}
	if path := callbackPaths(nil, logger)(t.Context(), "ccu1").Segment; len(path) < 26 {
		t.Fatalf("no store: a path of %d characters", len(path))
	}
}
