// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// Every value kind survives the store; a whole float stays a float, which
// the kind token is there for.
func TestSysvarHistoryRoundTripsEveryKind(t *testing.T) {
	t.Parallel()
	db, err := sqlite.Open(context.Background(), sqlite.FileDSN(t.TempDir()+"/h.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := sqlite.NewSysvarValuesStore(db)
	ctx := context.Background()
	at := time.UnixMilli(time.Now().UnixMilli())
	values := map[string]hmtypes.ParamValue{
		"none": hmtypes.NoneValue(), "bool": hmtypes.BoolValue(true), "int": hmtypes.IntValue(42),
		"float": hmtypes.FloatValue(3), "string": hmtypes.StringValue("an"), "list": hmtypes.ListValue([]string{"a", "b"}),
	}
	records := map[string]hub.SysvarRecord{}
	for k, v := range values {
		records[k] = hub.SysvarRecord{Value: v, LastSeenAt: at, LastChangedAt: at.Add(-time.Minute)}
	}
	first, _ := newSysvarHistory(ctx, store, "ccu")
	if err := first.Store(ctx, records); err != nil {
		t.Fatalf("Store: %v", err)
	}
	again, err := newSysvarHistory(ctx, store, "ccu")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	for k, want := range records {
		got, ok := again.Recall(k)
		if !ok || !got.Value.Equal(want.Value) || !got.LastChangedAt.Equal(want.LastChangedAt) || !got.LastSeenAt.Equal(want.LastSeenAt) {
			t.Errorf("%s: recalled %+v (%v), want %+v", k, got, ok, want)
		}
	}
}
