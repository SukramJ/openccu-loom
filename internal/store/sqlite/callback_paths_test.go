// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"testing"

	"sukramj.dev/go-hmrpc/receiver"
)

// TestCallbackPathIsDrawnOnceAndForgottenWithTheCentral pins what the CCU's
// registration rests on: a central keeps its segment, two centrals never share
// one, and a removed central's segment is gone.
func TestCallbackPathIsDrawnOnceAndForgottenWithTheCentral(t *testing.T) {
	t.Parallel()
	db := openTestDB(t, "callback-paths")
	ctx := t.Context()

	first, owed, err := CallbackPath(ctx, db, "ccu1")
	if err != nil || !owed {
		t.Fatalf("first call: release owed=%v err=%v, want it owed", owed, err)
	}
	if !receiver.ValidName(first) || len(first) < 26 {
		t.Fatalf("a segment of %d characters (valid=%v), want at least 26 a path accepts", len(first), receiver.ValidName(first))
	}
	again, owed, err := CallbackPath(ctx, db, "ccu1")
	if err != nil || !owed || again != first {
		t.Fatalf("second call: owed=%v same=%v err=%v, want the stored segment, the release still owed", owed, again == first, err)
	}
	if err := CallbackNameReleased(ctx, db, "ccu1"); err != nil {
		t.Fatalf("CallbackNameReleased: %v", err)
	}
	if again, owed, err := CallbackPath(ctx, db, "ccu1"); err != nil || owed || again != first {
		t.Fatalf("after the release: owed=%v same=%v err=%v", owed, again == first, err)
	}
	other, _, err := CallbackPath(ctx, db, "ccu2")
	if err != nil || other == first {
		t.Fatalf("second central: shares the first one's segment (err=%v)", err)
	}

	if _, err := DeleteCentralState(ctx, "ccu1", db); err != nil {
		t.Fatalf("DeleteCentralState: %v", err)
	}
	fresh, _, err := CallbackPath(ctx, db, "ccu1")
	if err != nil || fresh == first {
		t.Fatalf("after the removal: reused=%v err=%v, want a new segment", fresh == first, err)
	}
}
