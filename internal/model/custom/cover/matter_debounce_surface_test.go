// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package cover

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	windowcoveringspec "thingfabric.dev/go-fabric/cluster/spec/windowcovering"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// ctxRecordingWriter keeps the context of every SetValue it receives.
type ctxRecordingWriter struct {
	mu   sync.Mutex
	ctxs []context.Context
}

func (w *ctxRecordingWriter) SetValue(ctx context.Context, _ string, _ hmenum.Parameter, _ any, _ hmenum.CommandPriority) error {
	w.mu.Lock()
	w.ctxs = append(w.ctxs, ctx)
	w.mu.Unlock()
	return nil
}

// TestGoToDeferredWriteKeepsTheInvokeSurface pins that the debounced CCU write
// runs under the surface of the invoke that armed it even though the invoke
// context is cancelled long before the timer fires: a deferred write that
// lost the surface would be recorded as unknown in the command ring, and one
// that kept the cancellation would be dropped.
func TestGoToDeferredWriteKeepsTheInvokeSurface(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		w := &ctxRecordingWriter{}
		c, _, _ := newRig(t, "HmIP-BROLL:3", w, custom.CoverCapabilities{})

		ctx, cancel := context.WithCancel(hmreqctx.WithSurface(context.Background(), hmenum.SurfaceMatter))
		srv := matterServers(t, c)[0]
		if _, err := srv.MatterInvoke(ctx, windowcoveringspec.CmdGoToLiftPercentage,
			windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
			t.Fatalf("GoToLiftPercentage: %v", err)
		}
		cancel() // the command handler has returned before the timer fires
		settleGoToWrites()

		w.mu.Lock()
		defer w.mu.Unlock()
		if len(w.ctxs) != 1 {
			t.Fatalf("deferred writes reached the writer %d times, want 1", len(w.ctxs))
		}
		got := w.ctxs[0]
		if err := got.Err(); err != nil {
			t.Errorf("deferred write context is cancelled (%v); the invoke's cancellation must not reach the timer", err)
		}
		if s := hmreqctx.SurfaceFromContext(got); s != hmenum.SurfaceMatter {
			t.Errorf("deferred write surface = %q, want %q: a Matter-caused deferred write was recorded as unknown", s, hmenum.SurfaceMatter)
		}
	})
}
