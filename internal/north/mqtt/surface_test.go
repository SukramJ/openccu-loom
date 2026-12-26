// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"testing"

	hapublisher "sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// TestMQTTCommandsCarryTheMQTTSurface pins that every routed command's
// context names the MQTT surface.
func TestMQTTCommandsCarryTheMQTTSurface(t *testing.T) {
	t.Parallel()
	c := NewCommandSubscriber(NewNoopClient(), NewTopicBuilder("gh"), nil, nil)
	var got hmenum.Surface
	c.syncingDropped(func(ctx context.Context, _ hapublisher.Command) {
		got = hmreqctx.SurfaceFromContext(ctx)
	})(context.Background(), hapublisher.Command{})
	if got != hmenum.SurfaceMQTT {
		t.Fatalf("surface = %q, want mqtt", got)
	}
}
