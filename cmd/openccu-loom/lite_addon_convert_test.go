// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/warnings"
)

// putRecorder notes the row of every Put, in order, as the caller passed it. The
// enabled flags matter to [putRecorder.sequence]: a disabled save
// is a removal to the live admin service, which deletes what is stored under
// the central's name, so the sequence shows whether a move keeps it.
type putRecorder struct {
	handlers.CentralAdminService
	mu   sync.Mutex
	puts []sqlitestore.CentralRow
}

func (p *putRecorder) Put(ctx context.Context, row sqlitestore.CentralRow) error {
	p.mu.Lock()
	p.puts = append(p.puts, row)
	p.mu.Unlock()
	return p.CentralAdminService.Put(ctx, row)
}

func (p *putRecorder) sequence() []bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	seq := make([]bool, 0, len(p.puts))
	for i := range p.puts {
		seq = append(seq, p.puts[i].Enabled)
	}
	return seq
}

func (p *putRecorder) stored() []sqlitestore.CentralRow {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.puts)
}

// migratedCCURow is the central a box brings along from OpenCCU: the CCU
// on the loopback, with its account, RPC ports and CUxD.
func migratedCCURow(name string) sqlitestore.CentralRow {
	return sqlitestore.CentralRow{
		Name: name, Host: "127.0.0.1", Enabled: true,
		Username: "Admin", PasswordPlain: "secret",
		Port: 2010, Ports: map[string]int{"HmIP-RF": 2010},
		PrimaryInterface: "CUxD",
		Interfaces:       []config.InterfaceSpec{{Name: "HmIP-RF", Port: 2010}, {Name: "CUxD"}},
	}
}

// TestLiteAddonOnboardingMovesTheMigratedCentralToLite pins what happens to
// the central a move from OpenCCU to openccu-lite leaves behind: the one CCU
// central pointing at the box itself becomes an openccu-lite central under
// its own name, credentialed by the add-on token file, with the box's
// interfaces and none of the CCU's fields — in one enabled save, which the
// live admin service turns into a restart; a disabled save first would be a
// removal and delete what is stored under the central's name.
func TestLiteAddonOnboardingMovesTheMigratedCentralToLite(t *testing.T) {
	store, fake := startOnboardFixture(t)
	ctx := t.Context()
	if err := store.Put(ctx, migratedCCURow("Otto")); err != nil {
		t.Fatalf("seed: %v", err)
	}
	admin := &putRecorder{CentralAdminService: store}

	maybeStartLiteAddonOnboarding(ctx, admin, nil, slog.New(slog.DiscardHandler))

	var row sqlitestore.CentralRow
	deadline := time.Now().Add(20 * time.Second)
	for {
		rows, err := store.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(rows) == 1 && rows[0].SystemType == "openccu-lite" && rows[0].Enabled {
			row = rows[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the central was not moved to openccu-lite: %+v", rows)
		}
		time.Sleep(100 * time.Millisecond)
	}

	if row.Name != "Otto" {
		t.Errorf("name = %q, want the central's own name kept", row.Name)
	}
	if row.APITokenFile != os.Getenv(liteAddonTokenPathEnv) || row.APITokenPlain != "" {
		t.Errorf("token file = %q plain = %q, want the add-on token file only", row.APITokenFile, row.APITokenPlain)
	}
	if row.Username != "" || row.PasswordPlain != "" || row.Port != 0 || len(row.Ports) != 0 {
		t.Errorf("CCU fields survived: user %q password %q port %d ports %v", row.Username, row.PasswordPlain, row.Port, row.Ports)
	}
	u, err := url.Parse(fake.URL())
	if err != nil {
		t.Fatal(err)
	}
	if row.Host != u.Hostname() {
		t.Errorf("host = %q, want %q", row.Host, u.Hostname())
	}
	got := make([]string, 0, len(row.Interfaces))
	for _, in := range row.Interfaces {
		if in.Port != 0 {
			t.Errorf("interface %s keeps port %d", in.Name, in.Port)
		}
		got = append(got, in.Name)
	}
	if want := litefake.DefaultInterfaces(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("interfaces = %v, want the box's %v", got, want)
	}
	if row.PrimaryInterface != "" {
		t.Errorf("primary interface = %q, want it dropped with CUxD", row.PrimaryInterface)
	}
	if seq := admin.sequence(); len(seq) != 1 || !seq[0] {
		t.Errorf("Put sequence (enabled) = %v, want [true]", seq)
	}
}

// TestLiteAddonOnboardingLeavesOtherCentralsAsTheyAre pins the limits of the
// move: a CCU elsewhere on the network, two centrals that both point at the
// box, and a box that already has a central on the add-on token are not
// touched.
func TestLiteAddonOnboardingLeavesOtherCentralsAsTheyAre(t *testing.T) {
	cases := map[string]func(token string) []sqlitestore.CentralRow{
		"remote ccu": func(string) []sqlitestore.CentralRow {
			row := migratedCCURow("remote")
			row.Host = "192.0.2.9"
			return []sqlitestore.CentralRow{row}
		},
		"two local centrals": func(string) []sqlitestore.CentralRow {
			return []sqlitestore.CentralRow{migratedCCURow("one"), migratedCCURow("two")}
		},
		"box already a central": func(token string) []sqlitestore.CentralRow {
			return []sqlitestore.CentralRow{
				migratedCCURow("old"),
				{
					Name: "box", Host: "127.0.0.1", SystemType: "openccu-lite", APITokenFile: token, Enabled: true,
					Interfaces: []config.InterfaceSpec{{Name: "HmIP-RF"}},
				},
			}
		},
	}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			store, _ := startOnboardFixture(t)
			ctx := t.Context()
			for _, row := range seed(os.Getenv(liteAddonTokenPathEnv)) {
				if err := store.Put(ctx, row); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			admin := &putRecorder{CentralAdminService: store}

			maybeStartLiteAddonOnboarding(ctx, admin, nil, slog.New(slog.DiscardHandler))
			time.Sleep(2 * time.Second)

			if seq := admin.sequence(); len(seq) != 0 {
				t.Errorf("the onboarding wrote %d central(s), want none", len(seq))
			}
		})
	}
}

// TestLiteAddonOnboardingNamesACentralItCannotMove pins the warning: a box
// without the add-on token cannot have its migrated central moved, and the
// central lands on the warning list with that reason instead of waiting for
// a CCU without a word. Once the operator has switched it to openccu-lite
// themselves, the warning goes.
func TestLiteAddonOnboardingNamesACentralItCannotMove(t *testing.T) {
	store, _ := startOnboardFixture(t)
	ctx := t.Context()
	if err := os.Remove(os.Getenv(liteAddonTokenPathEnv)); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, migratedCCURow("Otto")); err != nil {
		t.Fatalf("seed: %v", err)
	}
	moves := newLiteMoveLedger(store)
	changed := make(chan struct{}, 1)
	defer moves.OnChange(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})()
	aggr := warnings.New(nil, nil, nil, nil).WithLiteMoves(moves)

	maybeStartLiteAddonOnboarding(ctx, store, moves, slog.New(slog.DiscardHandler))

	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("the ledger never told its observers about the central that could not be moved")
	}
	got := aggr.Active(context.Background())
	if len(got) != 1 || got[0].ID != "lite-move:Otto" || got[0].Central != "Otto" ||
		got[0].MessageKey != "warnings.lite_move_pending.no_token" {
		t.Fatalf("warnings = %+v, want one no_token move for Otto", got)
	}
	rows, err := store.List(ctx)
	if err != nil || len(rows) != 1 || rows[0].SystemType == "openccu-lite" {
		t.Fatalf("rows = %+v err = %v, want the central untouched", rows, err)
	}

	moved := rows[0]
	moved.SystemType = "openccu-lite"
	if err := store.Put(ctx, moved); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if got := aggr.Active(context.Background()); len(got) != 0 {
		t.Errorf("warnings after the switch = %+v, want none", got)
	}
}

// TestHostIsThisMachine pins what counts as the box itself: the loopback,
// and an address one of the machine's interfaces carries — a central
// created with the box's LAN address is as local as one on 127.0.0.1 —
// and nothing else on the same network.
func TestHostIsThisMachine(t *testing.T) {
	t.Parallel()
	o := &liteAddonOnboarder{ifaceAddrs: func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.ParseIP("192.0.2.50"), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.ParseIP("2001:db8::50"), Mask: net.CIDRMask(64, 128)},
		}, nil
	}}
	for host, want := range map[string]bool{
		"127.0.0.1":    true,
		"::1":          true,
		"192.0.2.50":   true,
		"2001:db8::50": true,
		"192.0.2.51":   false,
		"2001:db8::51": false,
	} {
		if got := o.hostIsThisMachine(t.Context(), host); got != want {
			t.Errorf("hostIsThisMachine(%q) = %v, want %v", host, got, want)
		}
	}
}

// TestLiteAddonOnboardingMovesNoCentralByANameItOnlyLooksUp pins that the name
// service does not decide which central is moved: a name that merely resolves to
// the box is left as it is, with a warning, while the box's own name is moved.
func TestLiteAddonOnboardingMovesNoCentralByANameItOnlyLooksUp(t *testing.T) {
	for host, moved := range map[string]bool{"ccu-in-the-cellar.example": false, "box.example": true, "BOX": true} {
		t.Run(host, func(t *testing.T) {
			store, _ := startOnboardFixture(t)
			row := migratedCCURow("Otto")
			row.Host = host
			if err := store.Put(t.Context(), row); err != nil {
				t.Fatalf("seed: %v", err)
			}
			moves := newLiteMoveLedger(store)
			o := &liteAddonOnboarder{
				admin: store, moves: moves, logger: slog.New(slog.DiscardHandler),
				lookup: func(context.Context, string) ([]net.IPAddr, error) {
					return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
				},
				hostname:  func() (string, error) { return "box.local", nil },
				tokenPath: os.Getenv(liteAddonTokenPathEnv), baseURL: os.Getenv(liteAddonBaseURLEnv),
				retryEvery: 50 * time.Millisecond, window: 20 * time.Second,
			}
			o.run(t.Context())
			rows, err := store.List(t.Context())
			if err != nil || len(rows) != 1 {
				t.Fatalf("List = %+v, %v", rows, err)
			}
			if got := rows[0].SystemType == "openccu-lite"; got != moved {
				t.Errorf("moved = %v, want %v", got, moved)
			}
			if got := rows[0].Username != ""; got == moved {
				t.Errorf("the CCU login is kept = %v", got)
			}
			if got := len(moves.PendingLiteMoves()); got == 1 == moved {
				t.Errorf("%d warnings, moved = %v", got, moved)
			}
		})
	}
}
