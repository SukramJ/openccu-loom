// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"sukramj.dev/go-hmrpc/ccu"
	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// liteInterfacesBox answers GET /api/rpc/v1/interfaces with rows, the
// only call a lite generation makes before it builds its connection.
func liteInterfacesBox(t *testing.T, rows []occulited.RPCInterface) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rpc/v1/interfaces" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestLiteConnectionAttachesEveryAddonInterface pins ADR 0097 point 1 at
// the generation: the configuration names radios only, and every add-on
// interface the box reports is served on top, a stopped one too — the
// connection waits for the box to report it up, and a box lists an add-on
// it has just added as not running until the add-on's init. The unit
// knows which interfaces an add-on provides — the test the radio-only
// paths ask. The generation's own interface list gains the add-ons, and
// the configuration it was copied from does not.
func TestLiteConnectionAttachesEveryAddonInterface(t *testing.T) {
	t.Parallel()
	url := liteInterfacesBox(t, []occulited.RPCInterface{
		{Name: "HmIP-RF", Running: true},
		{Name: "Logic", Running: true, Addon: "logic"},
		{Name: "Stopped", Running: false, Addon: "other"},
	})
	client, err := occulited.New(occulited.Config{BaseURL: url, Token: "t"})
	if err != nil {
		t.Fatalf("occulited.New: %v", err)
	}
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	configured := make([]config.InterfaceSpec, 1, 4) // spare capacity: an in-place append would show
	configured[0] = config.InterfaceSpec{Name: "HmIP-RF"}
	cc := config.CentralConfig{Name: "box", Interfaces: configured}
	p := &liteProfile{cc: cc, client: client, logger: slog.Default()}
	g := &ccuGeneration{
		cc: cc, unit: unit, logger: slog.Default(), ctx: context.Background(),
		addClose: func(func()) {},
	}

	var cfg ccu.Config
	served := p.configureConnection(g, &cfg)

	if len(served) != 3 || !served["HmIP-RF"] || !served["Logic"] || !served["Stopped"] {
		t.Fatalf("served = %v, want HmIP-RF, Logic and Stopped", served)
	}
	names := make([]string, 0, len(cfg.Interfaces))
	for _, i := range cfg.Interfaces {
		names = append(names, i.Name)
	}
	if !slices.Equal(names, []string{"HmIP-RF", "Logic", "Stopped"}) {
		t.Errorf("connection interfaces = %v, want [HmIP-RF Logic Stopped]", names)
	}
	genNames := make([]string, 0, len(g.cc.Interfaces))
	for _, s := range g.cc.Interfaces {
		genNames = append(genNames, s.Name)
	}
	if !slices.Equal(genNames, []string{"HmIP-RF", "Logic", "Stopped"}) {
		t.Errorf("generation interfaces = %v, want [HmIP-RF Logic Stopped]", genNames)
	}
	if got := configured[:cap(configured)][1].Name; got != "" {
		t.Errorf("the configuration's backing array was written: %q", got)
	}
	if !unit.IsAddonInterface(hmenum.Interface("Logic")) || unit.IsAddonInterface(hmenum.InterfaceHmIPRF) {
		t.Errorf("IsAddonInterface: Logic=%v HmIP-RF=%v, want true/false",
			unit.IsAddonInterface("Logic"), unit.IsAddonInterface(hmenum.InterfaceHmIPRF))
	}
}

// TestLiteConnectionWithoutInterfaceListServesTheConfiguration pins the
// failure side: a box whose interface list cannot be read attaches no
// add-on and still serves every configured interface.
func TestLiteConnectionWithoutInterfaceListServesTheConfiguration(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	client, err := occulited.New(occulited.Config{BaseURL: srv.URL, Token: "t"})
	if err != nil {
		t.Fatalf("occulited.New: %v", err)
	}
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	cc := config.CentralConfig{Name: "box", Interfaces: []config.InterfaceSpec{{Name: "HmIP-RF"}}}
	p := &liteProfile{cc: cc, client: client, logger: slog.Default()}
	g := &ccuGeneration{
		cc: cc, unit: unit, logger: slog.Default(), ctx: context.Background(),
		addClose: func(func()) {},
	}

	var cfg ccu.Config
	served := p.configureConnection(g, &cfg)

	if len(served) != 1 || !served["HmIP-RF"] || len(cfg.Interfaces) != 1 {
		t.Fatalf("served = %v, interfaces = %v, want the configured HmIP-RF only", served, cfg.Interfaces)
	}
}
