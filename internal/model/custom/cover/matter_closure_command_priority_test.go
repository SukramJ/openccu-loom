// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package cover

import (
	"context"
	"sync"
	"testing"

	closuredef "thingfabric.dev/go-fabric/cluster/spec/closurecontrol"
	"thingfabric.dev/go-fabric/datatype"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// closurePriorityWriter records the CommandPriority of every southbound
// write. The package's recordWriter drops it, which is the value under
// test here.
type closurePriorityWriter struct {
	mu   sync.Mutex
	seen []hmenum.CommandPriority
}

func (w *closurePriorityWriter) SetValue(
	_ context.Context, _ string, _ hmenum.Parameter, _ any, priority hmenum.CommandPriority,
) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.seen = append(w.seen, priority)
	return nil
}

func (w *closurePriorityWriter) priorities() []hmenum.CommandPriority {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]hmenum.CommandPriority(nil), w.seen...)
}

// TestClosureCommandsReachTheWriterAtHighPriority pins the southbound
// urgency of a ClosureControl command on a garage drive.
//
// The cluster server used to hand the priority into the Move / Stop
// handlers as an argument. It no longer does — the cluster contract
// names no host enum at all — so the value is decided by the handlers in
// newGarageClosureServer, and only a test that drives MatterInvoke and
// reads the writer can still observe it.
//
// The regression is silent: nothing between the writer and the command
// queue branches on the priority. And CommandPriorityCritical is the
// ZERO value, so the natural regression — a dropped constant, an unset
// field — escalates every bridged drive command rather than degrading
// it.
func TestClosureCommandsReachTheWriterAtHighPriority(t *testing.T) {
	t.Parallel()
	open := closuredef.TargetPositionMoveToFullyOpen
	closed := closuredef.TargetPositionMoveToFullyClosed
	vent := closuredef.TargetPositionMoveToVentilationPosition

	for _, c := range []struct {
		what   string
		cmdID  datatype.CommandID
		fields any
	}{
		{"MoveTo fully open", closuredef.CmdMoveTo, closuredef.MoveToRequest{Position: &open}},
		{"MoveTo fully closed", closuredef.CmdMoveTo, closuredef.MoveToRequest{Position: &closed}},
		{"MoveTo ventilation", closuredef.CmdMoveTo, closuredef.MoveToRequest{Position: &vent}},
		{"Stop", closuredef.CmdStop, nil},
	} {
		w := &closurePriorityWriter{}
		ch := newGarageChannel(t, "MOD0001:1", w)
		g := NewGarage(GarageConfig{
			Channel:      ch,
			Writer:       w,
			Capabilities: custom.CoverCapabilities{SupportsVent: true, SupportsStop: true},
		})
		srv := closureServer(t, g)
		if srv == nil {
			t.Fatal("no closure projection was built — the guard lost its subject")
		}
		// ClosureControl refuses a MoveTo until the drive reported a state.
		g.OnState(DoorStateVentilation)
		if c.cmdID == closuredef.CmdStop {
			// Since go-fabric v0.2.0 a Stop acts only on a closure that is
			// moving (matter.js parity) and answers SUCCESS without reaching
			// the handler otherwise, so put the drive in motion first.
			g.OnSection(sectionOpening)
		}

		if _, err := srv.MatterInvoke(context.Background(), c.cmdID, c.fields); err != nil {
			t.Fatalf("MatterInvoke(%s): %v", c.what, err)
		}
		got := w.priorities()
		if len(got) == 0 {
			t.Fatalf("%s reached the writer 0 times, want at least 1", c.what)
		}
		for i, p := range got {
			if p != hmenum.CommandPriorityHigh {
				t.Errorf("%s: write %d queued at %v, want %v (Critical is the zero value, so an unset priority lands there)",
					c.what, i, p, hmenum.CommandPriorityHigh)
			}
		}
	}
}
