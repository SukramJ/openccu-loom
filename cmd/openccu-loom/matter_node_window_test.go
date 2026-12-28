// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
)

// windowBundle boots the bridge on the given commissioning settings and
// returns the bundle with the node page family's options wired the way
// wireMatterRuntime wires them, the empty topology allowed (the test
// registry carries no CCU devices).
func windowBundle(t *testing.T, central string, mutate func(*config.Config)) (*matterBridgeBundle, fabricui.Options) {
	t.Helper()
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.Commissioning.WindowWhileUnpaired = true // commissioned as it starts
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = "127.0.0.1:0"
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: central, Host: "127.0.0.1"}}
	if mutate != nil {
		mutate(cfg)
	}
	reg := buildTestRegistry(t, central)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bundle, _ := startMatterBridge(ctx, cfg, reg, openTestLoomDB(t), nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Fatal("startMatterBridge returned nil")
	}
	t.Cleanup(bundle.stop)
	mcfg := cfg.North.Matter.WithDefaults()
	return bundle, fabricui.Options{
		Node:               bundle.Node(),
		Events:             bundle.events,
		ConfiguredWindow:   bundle.configuredCommissioning && !mcfg.Commissioning.EphemeralWindow,
		AllowEmptyTopology: true,
	}
}

type windowBody struct {
	Discriminator   uint16 `json:"discriminator"`
	Passcode        uint32 `json:"passcode"`
	DurationSeconds uint16 `json:"duration_seconds"`
	QRCode          string `json:"qr_code"`
	ManualCode      string `json:"manual_code"`
}

// TestOperatorWindowReplacesTheBootWindow: an uncommissioned node opens
// its own window at Start (the facade's semantics, adopted in ADR 0084
// phase 3); the operator's request must not be refused by that window —
// it is restarted with the requested duration, on the configured
// credentials, and the codes are the node's. A second request while the
// operator's window runs answers the contract's 409 rather than
// restarting the window under a pairing in progress; after the window
// closed a new one opens.
func TestOperatorWindowReplacesTheBootWindow(t *testing.T) {
	t.Parallel()
	bundle, opts := windowBundle(t, "ccu-boot-window", func(cfg *config.Config) {
		cfg.North.Matter.Commissioning.Passcode = 20202021
	})
	if w := bundle.Node().Window(); !w.Open || !w.Own {
		t.Fatalf("the node did not open its own window at Start (open=%v own=%v)", w.Open, w.Own)
	}
	api := newNodeAPI(t, opts)

	rec := serveNodeAPIOn(t, api, http.MethodPost, "/api/v1/node/pairing/window", `{"duration_seconds":180}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("open over the boot window = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var got windowBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	payload, err := bundle.Node().SetupPayload()
	if err != nil {
		t.Fatalf("SetupPayload: %v", err)
	}
	if got.DurationSeconds != 180 || got.QRCode != payload.QR || got.ManualCode != payload.Manual {
		t.Fatalf("window = %+v, want 180 s on the node's codes (%s, %s)", got, payload.QR, payload.Manual)
	}
	if w := bundle.Node().Window(); !w.Open || !w.Own || w.Timeout != 180*time.Second {
		t.Fatalf("after the open: open=%v own=%v timeout=%s, want the node's own window for 180 s", w.Open, w.Own, w.Timeout)
	}

	if rec := serveNodeAPIOn(t, api, http.MethodPost, "/api/v1/node/pairing/window", `{"duration_seconds":180}`); rec.Code != http.StatusConflict {
		t.Fatalf("second open while the operator's window runs = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if rec := serveNodeAPIOn(t, api, http.MethodPost, "/api/v1/node/pairing/window/close", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("close = %d %s, want 204", rec.Code, rec.Body.String())
	}
	if rec := serveNodeAPIOn(t, api, http.MethodPost, "/api/v1/node/pairing/window", `{"duration_seconds":200}`); rec.Code != http.StatusOK {
		t.Fatalf("open after the window closed = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

// TestOperatorWindowWithoutAPasscodeRunsOnFreshCredentials: the node runs
// on a random passcode when none is configured
// (matterCommissioningCredentials) and its boot window on credentials
// nobody holds; the operator's window replaces it with credentials
// generated for that window, whose passcode the response carries.
func TestOperatorWindowWithoutAPasscodeRunsOnFreshCredentials(t *testing.T) {
	t.Parallel()
	bundle, opts := windowBundle(t, "ccu-fresh-window", nil)
	if bundle.configuredCommissioning || opts.ConfiguredWindow {
		t.Fatal("passcode 0 was reported as a configured passcode")
	}
	rec := serveNodeAPI(t, opts, http.MethodPost, "/api/v1/node/pairing/window", `{"duration_seconds":180}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("open = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var got windowBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Passcode == 0 || got.Discriminator == 0 || got.QRCode == "" || got.ManualCode == "" {
		t.Fatalf("window = %+v, want fresh credentials with their codes", got)
	}
	if !bundle.Node().Window().Open {
		t.Fatal("the window is not open after the operator's open")
	}
}

// TestRefusedWindowRequestKeepsTheBootWindow: a POST /node/pairing/window
// the node API refuses — a foreign Origin, a request without the page's
// header (no admin rights), a malformed body, a duration out of range, a
// node whose topology is not ready — leaves the node's boot window open
// with its original deadline. The replacement of the boot window belongs
// after the handler's admission and validation; revoking it before them
// left a bridge nobody could pair until the operator opened a new window.
func TestRefusedWindowRequestKeepsTheBootWindow(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		body       string
		header     func(*http.Request)
		emptyReady bool
		want       int
	}{
		{name: "origin null", body: `{"duration_seconds":180}`, header: func(r *http.Request) { r.Header.Set("Origin", "null") }, emptyReady: true, want: http.StatusForbidden},
		{name: "foreign origin", body: `{"duration_seconds":180}`, header: func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, emptyReady: true, want: http.StatusForbidden},
		{name: "no admin header", body: `{"duration_seconds":180}`, header: func(r *http.Request) { r.Header.Del(fabricui.RequestHeader) }, emptyReady: true, want: http.StatusForbidden},
		{name: "duration out of range", body: `{"duration_seconds":1}`, emptyReady: true, want: http.StatusBadRequest},
		{name: "malformed body", body: `{`, emptyReady: true, want: http.StatusBadRequest},
		{name: "topology not ready", body: `{"duration_seconds":180}`, emptyReady: false, want: http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bundle, opts := windowBundle(t, "ccu-refused-window", func(cfg *config.Config) {
				cfg.North.Matter.Commissioning.Passcode = 20202021
			})
			before := bundle.Node().Window()
			if !before.Open || !before.Own {
				t.Fatalf("the node did not open its own window at Start (open=%v own=%v)", before.Open, before.Own)
			}
			opts.AllowEmptyTopology = tc.emptyReady
			api := newNodeAPI(t, opts)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/node/pairing/window", strings.NewReader(tc.body))
			req.Host = "127.0.0.1"
			req.Header.Set(fabricui.RequestHeader, "1")
			req.Header.Set("Content-Type", "application/json")
			if tc.header != nil {
				tc.header(req)
			}
			rec := httptest.NewRecorder()
			api.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d %s, want %d", rec.Code, rec.Body.String(), tc.want)
			}
			after := bundle.Node().Window()
			if !after.Open || !after.Own || after.Timeout != before.Timeout || !after.Deadline.Equal(before.Deadline) {
				t.Fatalf("window after a refused request: open=%v own=%v timeout=%s deadline=%s, want the boot window (timeout=%s deadline=%s)",
					after.Open, after.Own, after.Timeout, after.Deadline, before.Timeout, before.Deadline)
			}
		})
	}
}
