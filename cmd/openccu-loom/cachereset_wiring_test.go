// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/config"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestCacheResetTopologySeesRuntimeAdoptedCentral pins that the cache-reset
// topology reports a CCU the operator adopted at runtime.
//
// cfg.Centrals is materialised once, when the config is loaded, and the adopt
// path deliberately never appends to it — the adopted CCU lives in the
// registry and in SQLite. A topology that reads only cfg.Centrals therefore
// expands a scope to zero units for that CCU, and cachereset.Service.Clear
// loops over an empty set: no cache is cleared, no bring-up is re-inited, and
// the handler still answers HTTP 200 with an all-zero report. The operator's
// primary recovery action silently does nothing until the daemon restarts.
func TestCacheResetTopologySeesRuntimeAdoptedCentral(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		Centrals: []config.CentralConfig{{
			Name:       "ccu-boot",
			Interfaces: []config.InterfaceSpec{{Name: "HmIP-RF"}, {Name: "BidCos-RF"}},
		}},
	}

	reg := central.NewRegistry()
	adopted, err := central.New(central.Config{Name: "ccu-adopted"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	adopted.Clients.Register(&coordinators.ClientEntry{
		InterfaceID: "ccu-adopted-HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
	})
	if err := reg.Register(adopted); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	topo := daemonTopology{cfg: cfg, reg: reg}

	centrals := topo.Centrals()
	if !slices.Contains(centrals, "ccu-adopted") {
		t.Errorf("runtime-adopted central missing from topology: %v", centrals)
	}
	if !slices.Contains(centrals, "ccu-boot") {
		t.Errorf("boot-configured central missing from topology: %v", centrals)
	}

	if ifaces := topo.Interfaces("ccu-adopted"); !slices.Contains(ifaces, "HmIP-RF") {
		t.Errorf("runtime-adopted central's interfaces missing: %v", ifaces)
	}
	// A boot-configured central keeps reporting its configured interfaces even
	// when no client has come up yet — otherwise a cache reset issued while the
	// CCU is unreachable would clear nothing.
	ifaces := topo.Interfaces("ccu-boot")
	if !slices.Contains(ifaces, "HmIP-RF") || !slices.Contains(ifaces, "BidCos-RF") {
		t.Errorf("boot-configured interfaces missing: %v", ifaces)
	}
}

// TestCacheResetTopologyDeduplicatesInterfaces guards that a central present
// in both config and registry does not report an interface twice, which would
// make the service clear the same unit twice.
func TestCacheResetTopologyDeduplicatesInterfaces(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		Centrals: []config.CentralConfig{{
			Name:       "ccu1",
			Interfaces: []config.InterfaceSpec{{Name: "HmIP-RF"}},
		}},
	}
	reg := central.NewRegistry()
	u, err := central.New(central.Config{Name: "ccu1"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	u.Clients.Register(&coordinators.ClientEntry{
		InterfaceID: "ccu1-HmIP-RF",
		Interface:   hmenum.InterfaceHmIPRF,
	})
	if err := reg.Register(u); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	topo := daemonTopology{cfg: cfg, reg: reg}

	if got := topo.Centrals(); len(got) != 1 {
		t.Errorf("central listed twice: %v", got)
	}
	if got := topo.Interfaces("ccu1"); len(got) != 1 {
		t.Errorf("interface listed twice: %v", got)
	}
}

// openDaemonDB opens a second handle on the database of the daemon that runs
// on cfg.
func openDaemonDB(t *testing.T, cfg *config.Config) *sql.DB {
	t.Helper()
	gooseMigrateMu.Lock()
	db, err := sqlitestore.Open(t.Context(), sqlitestore.FileDSN(filepath.Join(cfg.DataDir, "openccu-loom.db")))
	gooseMigrateMu.Unlock()
	if err != nil {
		t.Fatalf("open the daemon's database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestCacheClearReachesTheDurableAuditTrail clears the caches of the real
// daemon over REST and reads the audit table of its database. GET /audit
// answers from that table whenever the daemon has a database, so an entry
// that stops at the in-memory ring is one no operator ever sees.
func TestCacheClearReachesTheDurableAuditTrail(t *testing.T) {
	cfg := firstRunGateConfig(t)
	cfg.North.REST.Auth.Users = map[string]string{"admin": "admin-pass"}
	d := credentialsDaemon{t: t, addr: startDaemonForTest(t, cfg)}

	if got := d.do(http.MethodPost, "/api/v1/admin/cache/clear", `{"kind":"global"}`, basicAs("admin", "admin-pass")); got != http.StatusOK {
		t.Fatalf("POST /admin/cache/clear = %d, want 200", got)
	}

	// The entry is written behind the answer, by the recorder's own goroutine.
	store := sqlitestore.NewAuditStore(openDaemonDB(t, cfg))
	waitFor(t, func() bool {
		rows, err := store.List(t.Context(), "", 0)
		if err != nil {
			t.Fatalf("read the audit table: %v", err)
		}
		return slices.ContainsFunc(rows, func(e audit.Entry) bool {
			return e.Action == audit.ActionCacheClear && e.User == "admin"
		})
	}, fmt.Sprintf("the audit table holds no %q entry by admin", audit.ActionCacheClear))
}
