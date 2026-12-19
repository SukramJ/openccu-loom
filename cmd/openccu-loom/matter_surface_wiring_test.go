// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/im"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// onOffClusterID and onOffCmdOn are the OnOff cluster and its On command
// (core spec §1.5).
const (
	onOffClusterID datatype.ClusterID = 0x0006
	onOffCmdOn     datatype.CommandID = 0x01
)

// surfaceRecordingWriter records the surface stamped on the context of every
// CCU write that reaches it, the same value the command ring records.
type surfaceRecordingWriter struct {
	mu       sync.Mutex
	surfaces []hmenum.Surface
}

func (w *surfaceRecordingWriter) record(ctx context.Context) {
	w.mu.Lock()
	w.surfaces = append(w.surfaces, hmreqctx.SurfaceFromContext(ctx))
	w.mu.Unlock()
}

func (w *surfaceRecordingWriter) SetValue(ctx context.Context, _ string, _ hmenum.Parameter, _ any, _ hmenum.CommandPriority) error {
	w.record(ctx)
	return nil
}

func (w *surfaceRecordingWriter) PutParamset(ctx context.Context, _ string, _ hmenum.ParamsetKey, _ map[string]any, _ hmenum.CommandPriority) error {
	w.record(ctx)
	return nil
}

func (w *surfaceRecordingWriter) seen() []hmenum.Surface {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]hmenum.Surface(nil), w.surfaces...)
}

// TestMatterInvokeWriteCarriesTheMatterSurface pins, through the daemon's own
// startMatterBridge and a commissioned controller session, that the CCU write
// an OnOff On invoke causes runs under the Matter surface. Without the node's
// handler-context hook the write reaches the CCU stamped as unknown and the
// command ring files a Matter-caused write under no surface.
func TestMatterInvokeWriteCarriesTheMatterSurface(t *testing.T) {
	w := &surfaceRecordingWriter{}
	ctx, _, sess, onOffEP := bootCommissionedBridgeWithWriter(t, w)

	res, err := sess.Invoke(ctx, im.ConcreteCommandPath{Endpoint: onOffEP, Cluster: onOffClusterID, Command: onOffCmdOn}, nil)
	if err != nil {
		t.Fatalf("OnOff On on endpoint %d: %v", onOffEP, err)
	}
	if res.Status != contract.StatusSuccess {
		t.Fatalf("OnOff On answered status %v, want success", res.Status)
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(w.seen()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := w.seen()
	if len(got) == 0 {
		t.Fatal("OnOff On never reached the data point's CCU writer")
	}
	for i, s := range got {
		if s != hmenum.SurfaceMatter {
			t.Errorf("CCU write %d recorded surface %q, want %q: a Matter-caused write was recorded as unknown", i, s, hmenum.SurfaceMatter)
		}
	}
}
