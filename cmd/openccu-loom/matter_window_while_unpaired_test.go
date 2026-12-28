// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"net/http"
	"testing"

	"thingfabric.dev/go-fabric/node"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestWindowWhileUnpairedAtStart drives
// north.matter.commissioning.window_while_unpaired through startMatterBridge,
// one case per value. On, the uncommissioned node opens its own window at
// Start; off, the default, it opens none, and the operator's request on the
// node page is the only thing that makes it commissionable.
func TestWindowWhileUnpairedAtStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		whileUnpaired bool
		wantOpen      bool
	}{
		{name: "on", whileUnpaired: true, wantOpen: true},
		{name: "off", whileUnpaired: false, wantOpen: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bundle, opts := windowBundle(t, "ccu-on-demand-"+tc.name, func(cfg *config.Config) {
				cfg.North.Matter.Commissioning.Passcode = 20202021
				cfg.North.Matter.Commissioning.WindowWhileUnpaired = tc.whileUnpaired
			})
			if w := bundle.Node().Window(); w.Open != tc.wantOpen {
				t.Fatalf("window open at start = %v (own=%v), want %v", w.Open, w.Own, tc.wantOpen)
			}
			rec := serveNodeAPI(t, opts, http.MethodPost, "/api/v1/node/pairing/window", `{"duration_seconds":180}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("operator open = %d %s, want 200", rec.Code, rec.Body.String())
			}
			if w := bundle.Node().Window(); w.Kind != node.WindowOwn {
				t.Fatalf("after the operator's open: kind=%v, want the node's own window", w.Kind)
			}
		})
	}
}

// TestWindowWhileUnpairedAfterTheOperatorsWindow: without a
// configured passcode the operator's window runs on fresh credentials
// (node.OpenBasicWindow). When it is closed, a node without a fabric
// leaves every window to the operator, unless window_while_unpaired reopens
// its own on credentials nobody was shown.
func TestWindowWhileUnpairedAfterTheOperatorsWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		whileUnpaired  bool
		wantOpenOnStop bool
	}{
		{name: "on", whileUnpaired: true, wantOpenOnStop: true},
		{name: "off", whileUnpaired: false, wantOpenOnStop: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bundle, opts := windowBundle(t, "ccu-on-demand-basic-"+tc.name, func(cfg *config.Config) {
				cfg.North.Matter.Commissioning.WindowWhileUnpaired = tc.whileUnpaired
			})
			api := newNodeAPI(t, opts)
			if rec := serveNodeAPIOn(t, api, http.MethodPost, "/api/v1/node/pairing/window", `{"duration_seconds":180}`); rec.Code != http.StatusOK {
				t.Fatalf("operator open = %d %s, want 200", rec.Code, rec.Body.String())
			}
			if w := bundle.Node().Window(); w.Kind != node.WindowBasic {
				t.Fatalf("operator's window kind = %v, want a basic window on fresh credentials", w.Kind)
			}
			if rec := serveNodeAPIOn(t, api, http.MethodPost, "/api/v1/node/pairing/window/close", ""); rec.Code != http.StatusNoContent {
				t.Fatalf("close = %d %s, want 204", rec.Code, rec.Body.String())
			}
			if w := bundle.Node().Window(); w.Open != tc.wantOpenOnStop {
				t.Fatalf("after the close: open=%v kind=%v, want open=%v", w.Open, w.Kind, tc.wantOpenOnStop)
			}
		})
	}
}
