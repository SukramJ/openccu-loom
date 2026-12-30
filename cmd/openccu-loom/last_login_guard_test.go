// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/deployment"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

type loginStores struct {
	db       *sql.DB
	users    *sqlitestore.UserStore
	tokens   *sqlitestore.TokenStore
	centrals *sqlitestore.CentralsStore
}

func newLoginStores(t *testing.T) loginStores {
	t.Helper()
	db := openMigratedTestDB(t, "logins.db")
	return loginStores{
		db: db, users: sqlitestore.NewUserStore(db),
		tokens: sqlitestore.NewTokenStore(db), centrals: sqlitestore.NewCentralsStore(db),
	}
}

func (s loginStores) guarded(cfg *config.Config) (handlers.TokenAdminService, handlers.CentralAdminService) {
	return guardLastLogin(&lastLoginGuard{cfg: cfg, users: s.users, tokens: s.tokens, centrals: s.centrals}, s.tokens, s.centrals)
}

func (s loginStores) probe(cfg *config.Config) bool {
	return firstRunProbe(cfg, s.users, s.tokens, s.centrals, nil)(context.Background())
}

// The last API token stays while nothing else can log in: without it the
// setup for the first administrator would open again.
func TestTheLastTokenStaysWhileNothingElseCanLogIn(t *testing.T) {
	ctx := t.Context()
	s := newLoginStores(t)
	cfg := config.Default()
	tokens, _ := s.guarded(cfg)
	one, err := tokens.Create(ctx, sqlitestore.CreateInput{Subject: "a", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	two, err := tokens.Create(ctx, sqlitestore.CreateInput{Subject: "b", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if err := tokens.Delete(ctx, two.Fingerprint); err != nil {
		t.Fatalf("delete one of two tokens: %v", err)
	}
	if err := tokens.Delete(ctx, "unknown"); !errors.Is(err, sqlitestore.ErrTokenNotFound) {
		t.Errorf("delete of an unknown token = %v, want ErrTokenNotFound", err)
	}
	if err := tokens.Delete(ctx, one.Fingerprint); !errors.Is(err, handlers.ErrLastLogin) {
		t.Errorf("delete of the last token = %v, want ErrLastLogin", err)
	}
	if s.probe(cfg) {
		t.Error("the first setup is open again")
	}
	if err := s.users.Put(ctx, "admin", "a-long-password", auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := tokens.Delete(ctx, one.Fingerprint); err != nil {
		t.Errorf("delete with a local admin in place: %v", err)
	}
}

// Where a CCU checks the logins, its last enabled central is a login too, and
// switching it off removes it as deleting it does.
func TestTheLastCentralStaysWhileOnlyItsUsersCanLogIn(t *testing.T) {
	ctx := t.Context()
	s := newLoginStores(t)
	cfg := config.Default()
	cfg.North.REST.Auth.CCU.Enabled = new(true)
	_, centrals := s.guarded(cfg)
	row := sqlitestore.CentralRow{Name: "ccu", Host: "192.0.2.1", Enabled: true}
	if err := centrals.Put(ctx, row); err != nil {
		t.Fatal(err)
	}
	if err := centrals.Delete(ctx, "ccu"); !errors.Is(err, handlers.ErrLastLogin) {
		t.Errorf("delete = %v, want ErrLastLogin", err)
	}
	off := row
	off.Enabled = false
	if err := centrals.Put(ctx, off); !errors.Is(err, handlers.ErrLastLogin) {
		t.Errorf("switching off = %v, want ErrLastLogin", err)
	}
	if err := centrals.Put(ctx, sqlitestore.CentralRow{Name: "second", Host: "192.0.2.2", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := centrals.Delete(ctx, "ccu"); err != nil {
		t.Errorf("delete with a second central in place: %v", err)
	}
}

// Without CCU logins a central is no login, so it can go at any time, also in
// a daemon nobody has set up yet.
func TestACentralThatChecksNoLoginsCanBeDeleted(t *testing.T) {
	ctx := t.Context()
	s := newLoginStores(t)
	cfg := config.Default()
	cfg.North.REST.Auth.CCU.Enabled = new(false)
	if err := s.users.Put(ctx, "admin", "a-long-password", auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	_, centrals := s.guarded(cfg)
	if err := centrals.Put(ctx, sqlitestore.CentralRow{Name: "ccu", Host: "192.0.2.1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := centrals.Delete(ctx, "ccu"); err != nil {
		t.Errorf("delete: %v", err)
	}
}

// The setup is closed wherever a proxy in front of the daemon logs the
// operator in: that operator never sees the wizard, so nobody would close it.
func TestSetupIsClosedWhereAProxyLogsTheOperatorIn(t *testing.T) {
	for name, tc := range map[string]struct {
		kind   deployment.Kind
		mutate func(*config.Config)
		open   bool
	}{
		"home assistant add-on":              {kind: deployment.HAAddon},
		"home assistant, passthrough off":    {kind: deployment.HAAddon, mutate: func(c *config.Config) { c.North.REST.Auth.HAIngress.Enabled = new(false) }, open: true},
		"openccu-lite add-on":                {kind: deployment.LiteAddon},
		"openccu-lite add-on, box login off": {kind: deployment.LiteAddon, mutate: func(c *config.Config) { c.North.REST.Auth.OcculiteSSO.Enabled = new(false) }, open: true},
		"home assistant, rest port moved":    {kind: deployment.HAAddon, mutate: func(c *config.Config) { c.North.REST.Listen = ":9000" }, open: true},
		"standalone":                         {kind: deployment.Standalone, open: true},
		"standalone with the switch on":      {kind: deployment.Standalone, mutate: func(c *config.Config) { c.North.REST.Auth.HAIngress.Enabled = new(true) }, open: true},
	} {
		t.Run(name, func(t *testing.T) {
			declared := string(tc.kind)
			if tc.kind == deployment.LiteAddon {
				// The box is recognised by its two files, not declared.
				declared = string(deployment.CCUAddon)
				dir := t.TempDir()
				for env, content := range map[string]string{
					liteAddonVersionPathEnv: "VARIANT=lite\n", liteAddonTokenPathEnv: "olt_test\n",
				} {
					file := filepath.Join(dir, env)
					if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
					t.Setenv(env, file)
				}
			}
			t.Setenv(deployment.EnvVar, declared)
			if got := deploymentKind(); got != tc.kind {
				t.Fatalf("deployment = %q, want %q", got, tc.kind)
			}
			cfg := config.Default()
			if tc.mutate != nil {
				tc.mutate(cfg)
			}
			if got := newLoginStores(t).probe(cfg); got != tc.open {
				t.Errorf("setup open = %v, want %v", got, tc.open)
			}
		})
	}
}

// Settings that cannot be read are no first run: the login configured in them
// is there, only not known.
func TestSetupStaysClosedWhenTheSettingsCannotBeRead(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newLoginStores(t)
	cfg := config.Default()
	if !s.probe(cfg) {
		t.Fatal("precondition: an empty daemon is in its first run")
	}
	if firstRunProbe(cfg, s.users, s.tokens, s.centrals, errors.New("overlay"))(ctx) {
		t.Error("setup open although the stored settings are not in effect")
	}
	cfg.North.REST.Auth.CCU.Enabled = new(true)
	if _, err := s.db.ExecContext(ctx, "DROP TABLE centrals"); err != nil {
		t.Fatal(err)
	}
	if s.probe(cfg) {
		t.Error("setup open although the stored centrals cannot be read")
	}
}

// Of the Home Assistant network only the Supervisor is trusted; the other
// addresses on it are add-ons.
func TestOnlyTheSupervisorIsTrustedByDefault(t *testing.T) {
	t.Setenv(deployment.EnvVar, string(deployment.HAAddon))
	trust := buildIngressTrust(config.Default(), nil)
	if trust.TrustedCIDR == nil {
		t.Fatal("the passthrough is off in the add-on")
	}
	for peer, want := range map[string]bool{
		"172.30.32.2": true, "172.30.32.1": false, "172.30.32.3": false, "172.30.33.5": false,
	} {
		if got := trust.TrustedCIDR.Contains(net.ParseIP(peer)); got != want {
			t.Errorf("%s trusted = %v, want %v", peer, got, want)
		}
	}
}

// Only a login that works keeps the last one from being needed: an expired
// token lets nobody in, and neither does a CCU other than the one that checks
// the logins.
func TestALoginThatDoesNotWorkDoesNotCount(t *testing.T) {
	ctx := t.Context()
	s := newLoginStores(t)
	cfg := config.Default()
	cfg.Bootstrap.AllowFirstRunSetup = new(false)
	tokens, _ := s.guarded(cfg)
	valid, err := tokens.Create(ctx, sqlitestore.CreateInput{Subject: "valid", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if _, err := tokens.Create(ctx, sqlitestore.CreateInput{Subject: "expired", Role: auth.RoleAdmin, ExpiresAt: &past}); err != nil {
		t.Fatal(err)
	}
	if err := tokens.Delete(ctx, valid.Fingerprint); !errors.Is(err, handlers.ErrLastLogin) {
		t.Errorf("delete of the last valid token = %v, want ErrLastLogin", err)
	}

	s = newLoginStores(t)
	cfg = config.Default()
	cfg.North.REST.Auth.CCU.Enabled = new(true)
	cfg.North.REST.Auth.CCU.Central = "a"
	_, centrals := s.guarded(cfg)
	for _, name := range []string{"a", "b"} {
		if err := centrals.Put(ctx, sqlitestore.CentralRow{Name: name, Host: "192.0.2.1", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := centrals.Delete(ctx, "a"); !errors.Is(err, handlers.ErrLastLogin) {
		t.Errorf("delete of the central that checks the logins = %v, want ErrLastLogin", err)
	}
	if err := centrals.Delete(ctx, "b"); err != nil {
		t.Errorf("delete of the other central: %v", err)
	}
}

// The settings hold the switches of the logins; the only one in use cannot be
// switched off or reset away.
func TestTheOnlyLoginInTheSettingsStaysOn(t *testing.T) {
	ctx := t.Context()
	s := newLoginStores(t)
	sections := sqlitestore.NewConfigSectionStore(s.db)
	base := config.Default()
	store := configstore.New(&config.BootstrapConfig{}, sections, s.centrals, configstore.WithBaseConfig(base))
	guard := &lastLoginGuard{cfg: base, users: s.users, tokens: s.tokens, centrals: s.centrals}
	svc := guardLastLoginSettings(guard, configAdminAdapter{store: store, sections: sections}, store)

	on, off := []byte(`{"enabled":true}`), []byte(`{"enabled":false}`)
	if _, err := svc.PutSection(ctx, configstore.SectionOIDC, on, "test"); err != nil {
		t.Fatalf("switch on: %v", err)
	}
	if _, err := svc.PutSection(ctx, configstore.SectionOIDC, off, "test"); !errors.Is(err, handlers.ErrLastLogin) {
		t.Errorf("switch off = %v, want ErrLastLogin", err)
	}
	if err := svc.DeleteSection(ctx, configstore.SectionOIDC); !errors.Is(err, handlers.ErrLastLogin) {
		t.Errorf("reset = %v, want ErrLastLogin", err)
	}
	if eff, err := store.Effective(ctx); err != nil || !eff.Config.North.REST.Auth.OIDC.Enabled {
		t.Fatalf("the refused change was stored (err %v)", err)
	}
	if _, err := svc.PutSection(ctx, configstore.SectionLocale, []byte(`{"locale":"de"}`), "test"); err != nil {
		t.Errorf("a section without a login: %v", err)
	}
	if err := s.users.Put(ctx, "admin", "a-long-password", auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteSection(ctx, configstore.SectionOIDC); err != nil {
		t.Errorf("reset with a local admin in place: %v", err)
	}
}

// A network that cannot be read falls back to the Supervisor alone, so the
// operator is not locked out by a typing error.
func TestAnUnreadableProxyNetworkMeansTheSupervisor(t *testing.T) {
	t.Setenv(deployment.EnvVar, string(deployment.HAAddon))
	cfg := config.Default()
	cfg.North.REST.Auth.HAIngress.TrustedProxyCIDR = "172.30.32.2"
	trust := buildIngressTrust(cfg, nil)
	if trust.TrustedCIDR == nil || trust.TrustedCIDR.String() != defaultSupervisorCIDR {
		t.Errorf("trusted = %v, want %s", trust.TrustedCIDR, defaultSupervisorCIDR)
	}
}

// The port the login through Home Assistant depends on is the one the add-on
// declares.
func TestIngressPortIsTheAddonsPort(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "packaging", "ha-addon", "openccu-loom", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\ningress_port: "+ingressPort+"\n") {
		t.Errorf("the add-on does not declare ingress_port %s", ingressPort)
	}
}

// slowCentralAdmin deletes a central only when released, as a teardown that
// takes long does.
type slowCentralAdmin struct {
	handlers.CentralAdminService
	started, release chan struct{}
}

func (a slowCentralAdmin) Delete(ctx context.Context, name string) error {
	close(a.started)
	<-a.release
	return a.CentralAdminService.Delete(ctx, name)
}

// A central that is being torn down holds up no other change, and counts as
// gone for it: two deletions at once cannot take both logins.
func TestACentralBeingRemovedBlocksNobodyAndCountsAsGone(t *testing.T) {
	ctx := t.Context()
	s := newLoginStores(t)
	cfg := config.Default()
	cfg.North.REST.Auth.CCU.Enabled = new(true)
	guard := &lastLoginGuard{cfg: cfg, users: s.users, tokens: s.tokens, centrals: s.centrals}
	slow := slowCentralAdmin{CentralAdminService: s.centrals, started: make(chan struct{}), release: make(chan struct{})}
	_, removing := guardLastLogin(guard, nil, slow)
	tokens, centrals := guardLastLogin(guard, s.tokens, s.centrals)
	for _, name := range []string{"a", "b"} {
		if err := centrals.Put(ctx, sqlitestore.CentralRow{Name: name, Host: "192.0.2.1", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	token, err := tokens.Create(ctx, sqlitestore.CreateInput{Subject: "t", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}

	removed := make(chan error, 1)
	go func() { removed <- removing.Delete(ctx, "a") }()
	<-slow.started

	other := make(chan error, 2)
	go func() {
		other <- tokens.Delete(ctx, token.Fingerprint)
		other <- centrals.Delete(ctx, "b")
	}()
	for _, want := range []error{nil, handlers.ErrLastLogin} {
		select {
		case err := <-other:
			if !errors.Is(err, want) {
				t.Errorf("change during the removal = %v, want %v", err, want)
			}
		case <-time.After(10 * time.Second):
			close(slow.release)
			t.Fatal("a change waits for the removal of a central")
		}
	}
	close(slow.release)
	if err := <-removed; err != nil {
		t.Errorf("the removal itself: %v", err)
	}
}
