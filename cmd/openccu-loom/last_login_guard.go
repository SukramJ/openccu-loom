// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// lastLoginGuard refuses the change that would take away the last way to log
// in. Without a login the daemon is back in its first run, whose setup makes
// an administrator for whoever asks first. The user store has the same rule
// for the last admin ([sqlitestore.ErrLastAdmin]); this is the one for API
// tokens, for the settings of the logins and, where a CCU checks the logins,
// for centrals.
//
// The mutex joins the look at the stores and the change, so two deletions at
// once cannot each count on the credential the other one removes.
type lastLoginGuard struct {
	cfg      *config.Config
	users    *sqlitestore.UserStore
	tokens   *sqlitestore.TokenStore
	centrals *sqlitestore.CentralsStore

	mu sync.Mutex
	// leaving counts the changes under way that take a central away, by its
	// name. Such a change tears the live central down, which can take long,
	// so it runs without the mutex; meanwhile its central counts as gone.
	leaving map[string]int
}

// takeCentral runs change, which takes the central name away, unless that
// would leave nothing to log in with.
func (g *lastLoginGuard) takeCentral(ctx context.Context, name string, change func() error) error {
	if err := g.reserveCentral(ctx, name); err != nil {
		return err
	}
	defer g.releaseCentral(name)
	return change()
}

func (g *lastLoginGuard) reserveCentral(ctx context.Context, name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.check(ctx, loginChange{central: name}); err != nil {
		return err
	}
	if g.leaving == nil {
		g.leaving = make(map[string]int)
	}
	g.leaving[name]++
	return nil
}

func (g *lastLoginGuard) releaseCentral(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.leaving[name]--
	if g.leaving[name] <= 0 {
		delete(g.leaving, name)
	}
}

// loginChange is what a change takes away.
type loginChange struct {
	// token is the fingerprint of a deleted token.
	token string
	// central is the name of a deleted or switched-off central.
	central string
	// cfg is the config after a changed section; nil leaves it as it is.
	cfg *config.Config
}

// check returns [handlers.ErrLastLogin] when nothing would be left to log in
// with after change. Unlike the first-run probe it asks what works, not what
// is configured: an expired token, or a CCU other than the one that checks the
// logins, lets nobody in. A store that cannot be read refuses too, by its
// error. The caller holds the mutex.
func (g *lastLoginGuard) check(ctx context.Context, change loginChange) error {
	if g.users == nil {
		return nil
	}
	cfg := config.Clone(g.cfg)
	if change.cfg != nil {
		cfg = config.Clone(change.cfg)
	}
	// The config file's tokens are taken into the store once, so the store
	// alone says which of them still work.
	cfg.North.REST.Auth.Tokens = nil
	var src authSources
	var err error
	if src.localUsers, err = g.users.Count(ctx); err != nil {
		return err
	}
	if g.tokens != nil && cfg.North.REST.Auth.BearerAuthEnabled() {
		rows, err := g.tokens.List(ctx)
		if err != nil {
			return err
		}
		now := time.Now()
		for i := range rows {
			expired := rows[i].ExpiresAt != nil && !rows[i].ExpiresAt.After(now)
			if !expired && rows[i].Fingerprint != change.token {
				src.persistedTokens = true
			}
		}
	}
	if g.centrals != nil {
		rows, err := g.centrals.List(ctx)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			// The table is not in use; the config file's centrals are.
			src.hasCentral = len(cfg.Centrals) > 0
		}
		checks := cfg.North.REST.Auth.CCU.Central
		for i := range rows {
			gone := rows[i].Name == change.central || g.leaving[rows[i].Name] > 0
			if rows[i].Enabled && !gone && (checks == "" || rows[i].Name == checks) {
				src.hasCentral = true
			}
		}
	}
	if noAuthSourceConfigured(cfg, src) {
		return handlers.ErrLastLogin
	}
	return nil
}

// guardLastLogin puts guard in front of the two administrations the REST API
// changes. A nil service stays nil, which the router answers as unavailable.
func guardLastLogin(
	guard *lastLoginGuard, tokens handlers.TokenAdminService, centrals handlers.CentralAdminService,
) (handlers.TokenAdminService, handlers.CentralAdminService) {
	if tokens != nil {
		tokens = guardedTokenAdmin{TokenAdminService: tokens, guard: guard}
	}
	if centrals != nil {
		centrals = guardedCentralAdmin{CentralAdminService: centrals, guard: guard}
	}
	return tokens, centrals
}

// guardedTokenAdmin is the token administration behind a [lastLoginGuard].
type guardedTokenAdmin struct {
	handlers.TokenAdminService
	guard *lastLoginGuard
}

// Delete implements [handlers.TokenAdminService].
func (a guardedTokenAdmin) Delete(ctx context.Context, fingerprint string) error {
	a.guard.mu.Lock()
	defer a.guard.mu.Unlock()
	rows, err := a.List(ctx)
	if err != nil {
		return err
	}
	for i := range rows {
		if rows[i].Fingerprint != fingerprint {
			continue
		}
		if err := a.guard.check(ctx, loginChange{token: fingerprint}); err != nil {
			return err
		}
		break
	}
	return a.TokenAdminService.Delete(ctx, fingerprint)
}

// guardedCentralAdmin is the central administration behind a
// [lastLoginGuard]. Switching a central off counts as removing it: a disabled
// one checks no logins.
type guardedCentralAdmin struct {
	handlers.CentralAdminService
	guard *lastLoginGuard
}

// Delete implements [handlers.CentralAdminService].
func (a guardedCentralAdmin) Delete(ctx context.Context, name string) error {
	return a.guarded(ctx, name, func() error { return a.CentralAdminService.Delete(ctx, name) })
}

// Put implements [handlers.CentralAdminService].
func (a guardedCentralAdmin) Put(ctx context.Context, row sqlitestore.CentralRow) error {
	if row.Enabled {
		return a.CentralAdminService.Put(ctx, row)
	}
	return a.guarded(ctx, row.Name, func() error { return a.CentralAdminService.Put(ctx, row) })
}

// guarded runs change unless it would remove the last login. A central that
// is not there or already off provides none, so changing it is free.
func (a guardedCentralAdmin) guarded(ctx context.Context, name string, change func() error) error {
	if row, err := a.Get(ctx, name); err == nil && row.Enabled {
		return a.guard.takeCentral(ctx, name, change)
	}
	return change()
}

// effectiveConfig is the part of [configstore.Store] a [guardedConfigAdmin]
// asks for the config after a change.
type effectiveConfig interface {
	EffectiveWith(ctx context.Context, sec configstore.Section, raw []byte) (*configstore.EffectiveResult, error)
}

// guardedConfigAdmin is the settings administration behind a
// [lastLoginGuard]. The sections under north.rest hold the switches of every
// login the settings know.
type guardedConfigAdmin struct {
	handlers.ConfigAdminService
	store effectiveConfig
	guard *lastLoginGuard
}

// guardLastLoginSettings puts guard in front of svc; a nil svc stays nil.
func guardLastLoginSettings(guard *lastLoginGuard, svc handlers.ConfigAdminService, store effectiveConfig) handlers.ConfigAdminService {
	if svc == nil {
		return nil
	}
	return guardedConfigAdmin{ConfigAdminService: svc, store: store, guard: guard}
}

// PutSection implements [handlers.ConfigAdminService].
func (a guardedConfigAdmin) PutSection(
	ctx context.Context, section configstore.Section, valueJSON []byte, updatedBy string,
) (sqlitestore.SectionRow, error) {
	a.guard.mu.Lock()
	defer a.guard.mu.Unlock()
	if err := a.check(ctx, section, valueJSON); err != nil {
		return sqlitestore.SectionRow{}, err
	}
	return a.ConfigAdminService.PutSection(ctx, section, valueJSON, updatedBy)
}

// DeleteSection implements [handlers.ConfigAdminService].
func (a guardedConfigAdmin) DeleteSection(ctx context.Context, section configstore.Section) error {
	a.guard.mu.Lock()
	defer a.guard.mu.Unlock()
	if err := a.check(ctx, section, nil); err != nil {
		return err
	}
	return a.ConfigAdminService.DeleteSection(ctx, section)
}

func (a guardedConfigAdmin) check(ctx context.Context, section configstore.Section, raw []byte) error {
	if !strings.HasPrefix(string(section), string(configstore.SectionREST)) {
		return nil
	}
	after, err := a.store.EffectiveWith(ctx, section, raw)
	if err != nil {
		return err
	}
	return a.guard.check(ctx, loginChange{cfg: after.Config})
}
