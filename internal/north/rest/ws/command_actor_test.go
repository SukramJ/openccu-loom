// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
)

// TestDispatchNamesTheCallerForTheChangeLog pins that a command handler's
// context carries the connection's subject as the change log's actor, so a
// change a domain records for it names who asked.
func TestDispatchNamesTheCallerForTheChangeLog(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	var got audit.Actor
	r.Register("paramset.put", func(ctx context.Context, _ json.RawMessage) (any, error) {
		got, _ = audit.ActorFrom(ctx)
		return nil, nil
	})
	ctx := auth.ContextWithIdentity(context.Background(), auth.Identity{Subject: "anna", Role: auth.RoleOperator})
	if res := r.Dispatch(ctx, "paramset.put", nil); res.Error != nil {
		t.Fatalf("dispatch: %+v", res.Error)
	}
	if got.User != "anna" {
		t.Fatalf("actor = %+v, want anna", got)
	}
}
