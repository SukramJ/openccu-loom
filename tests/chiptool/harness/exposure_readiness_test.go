// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package harness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeNode is a node API that serves an empty exposure list until
// rowsAfter GETs have been answered — a daemon whose device model has
// not loaded yet — and an empty endpoint list until endpointsAfter GETs
// of /node/endpoints have followed the PUT.
type fakeNode struct {
	mu             sync.Mutex
	rows           []map[string]any
	rowsAfter      int
	endpointsAfter int // -1: never
	exposureGETs   int
	put            []string
	endpointGETs   int // counted only after the PUT
}

func (f *fakeNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/exposure":
		f.exposureGETs++
		items := []map[string]any{}
		if f.exposureGETs > f.rowsAfter {
			items = f.rows
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	case r.Method == http.MethodPut && r.URL.Path == "/api/v1/node/exposure":
		var body struct {
			Items []struct {
				Key string `json:"key"`
			} `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, it := range body.Items {
			f.put = append(f.put, it.Key)
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/node/endpoints":
		eps := []map[string]any{}
		if f.put != nil {
			f.endpointGETs++
			if f.endpointsAfter >= 0 && f.endpointGETs > f.endpointsAfter {
				eps = append(eps, map[string]any{"endpoint_id": 3})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"endpoints": eps, "structural": []any{}})
	default:
		http.NotFound(w, r)
	}
}

func row(key, state string, enabled bool) map[string]any {
	return map[string]any{"key": key, "enabled": enabled, "verdict": map[string]any{"state": state}}
}

func bridgeFor(t *testing.T, f *fakeNode) *Bridge {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &Bridge{restAddr: strings.TrimPrefix(srv.URL, "http://")}
}

// A model that loads after the first reads still gets its exposures
// enabled, and the call returns only once the node serves a bridged
// endpoint.
func TestEnableAllExposuresWaitsForALateModel(t *testing.T) {
	f := &fakeNode{
		rows: []map[string]any{
			row("a", "mappable", false),
			row("b", "partially_mappable", false),
			row("c", "unmappable", false),
			row("d", "mappable", true),
		},
		rowsAfter:      3,
		endpointsAfter: 2,
	}
	b := bridgeFor(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	n, err := b.EnableAllExposures(ctx)
	if err != nil {
		t.Fatalf("EnableAllExposures: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if n != 2 || !slices.Equal(f.put, []string{"a", "b"}) {
		t.Fatalf("enabled %d rows %v, want 2 rows [a b] — the empty list of an unloaded model was taken as final", n, f.put)
	}
	if f.endpointGETs <= f.endpointsAfter {
		t.Fatalf("returned after %d endpoint reads, before the node served a bridged endpoint (read %d)", f.endpointGETs, f.endpointsAfter+1)
	}
}

// An exposure list that holds nothing to enable when the deadline
// passes is an error that says what the list held.
func TestEnableAllExposuresFailsOnAnEmptyListAfterTheDeadline(t *testing.T) {
	cases := []struct {
		name string
		rows []map[string]any
		want string
	}{
		{"empty", nil, "last list: 0 rows"},
		{"only-unmappable", []map[string]any{row("c", "unmappable", false)}, "last list: 1 rows (unmappable=1)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeNode{rows: tc.rows, endpointsAfter: 0}
			b := bridgeFor(t, f)
			ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
			defer cancel()

			n, err := b.EnableAllExposures(ctx)
			if err == nil {
				t.Fatalf("EnableAllExposures returned n=%d, nil error for a list with nothing to enable", n)
			}
			if !strings.Contains(err.Error(), "no exposable row") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name the list it saw (%q)", err, tc.want)
			}
		})
	}
}

// Enabled exposures that never turn into a bridged endpoint are an
// error, not a silent success.
func TestEnableAllExposuresFailsWhenNoEndpointAppears(t *testing.T) {
	f := &fakeNode{rows: []map[string]any{row("a", "mappable", false)}, endpointsAfter: -1}
	b := bridgeFor(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()

	_, err := b.EnableAllExposures(ctx)
	if err == nil || !strings.Contains(err.Error(), "no bridged endpoint") {
		t.Fatalf("got err=%v, want an error naming the missing bridged endpoint", err)
	}
}
