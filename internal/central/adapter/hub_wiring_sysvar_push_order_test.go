// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/jsonrpc"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// A value pushed while a refresh's SysVar.getAll is in flight is newer than
// what that refresh brings back: the refresh keeps it instead of putting the
// older value back until the next change.
func TestSysvarRefreshKeepsAValuePushedDuringItsRequest(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("c")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		var result any
		if req["method"] == "SysVar.getAll" {
			if calls.Add(1) == 2 {
				// The push arrives while this request is answered.
				sv, ok := h.Sysvar("Temperatur")
				if !ok {
					t.Error("the first refresh built no variable")
				} else {
					sv.OnValueObserved(hmtypes.FloatValue(21.5), time.Now())
				}
			}
			result = []map[string]any{{"id": "2256", "name": "Temperatur", "type": "NUMBER", "value": "20.000000"}}
		}
		resp, _ := json.Marshal(map[string]any{"result": result, "error": nil})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(resp)
	}))
	defer srv.Close()
	jc, err := jsonrpc.NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	opts := hubScanOptions{enableSysvarScan: true}
	if err := loadSysvars(context.Background(), jc, nil, h, nil, opts); err != nil {
		t.Fatal(err)
	}
	if err := loadSysvars(context.Background(), jc, nil, h, nil, opts); err != nil {
		t.Fatal(err)
	}
	sv, _ := h.Sysvar("Temperatur")
	if v, _ := sv.Value(); !v.Equal(hmtypes.FloatValue(21.5)) {
		t.Errorf("value %v after the refresh, want the pushed 21.5", v)
	}
	// The next refresh, which starts after the push, records its value.
	if err := loadSysvars(context.Background(), jc, nil, h, nil, opts); err != nil {
		t.Fatal(err)
	}
	if v, _ := sv.Value(); !v.Equal(hmtypes.FloatValue(20)) {
		t.Errorf("value %v after a later refresh, want 20", v)
	}
}
