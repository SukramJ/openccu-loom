// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// TestWSCommandsCarryTheWebSocketSurface pins that a command's context
// names the WebSocket surface, over the REST surface of the upgrade
// request it arrived on.
func TestWSCommandsCarryTheWebSocketSurface(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	var got hmenum.Surface
	r.Register("test.probe", func(ctx context.Context, _ json.RawMessage) (any, error) {
		got = hmreqctx.SurfaceFromContext(ctx)
		return nil, nil
	})
	upgrade := hmreqctx.WithSurface(context.Background(), hmenum.SurfaceREST)
	if res := r.Dispatch(upgrade, "test.probe", nil); res.Error != nil {
		t.Fatalf("dispatch: %+v", res.Error)
	}
	if got != hmenum.SurfaceWebSocket {
		t.Fatalf("surface = %q, want websocket", got)
	}
}
