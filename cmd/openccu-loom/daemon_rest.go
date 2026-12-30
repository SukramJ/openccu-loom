// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	gosql "database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// restWiringDeps carries the already-constructed subsystems the REST
// wiring phase reads. They are produced by earlier phases of the
// composition root (audit persistence, shared SQLite stores, the
// in-memory auth stores) and threaded through unchanged.
type restWiringDeps struct {
	cfg      *config.Config
	logger   *slog.Logger
	reg      *central.Registry
	auditBuf *audit.Buffer
	// auditRec is the recorder the durable audit trail is written through
	// (the buffer alone when no database opened). Every admin-grade surface
	// records through it; the raw auditBuf reaches only the in-memory ring,
	// which the audit read path stops consulting the moment SQLite is
	// present.
	auditRec      audit.Recorder
	auditDB       *gosql.DB
	healthTracker *health.Tracker
	configStore   *configstore.Store
	sqUsers       *sqlitestore.UserStore
	sqCentrals    *sqlitestore.CentralsStore
	sqTokens      *sqlitestore.TokenStore
	sqSections    *sqlitestore.ConfigSectionStore
	users         *auth.MemoryUserStore
	tokens        *auth.MemoryTokenStore
	sessions      *auth.SessionStore
	// wsHub is the live WebSocket hub. This phase re-registers the chained
	// token store on it, because the in-band {op:"reauth"} frame resolves
	// through the hub's own store and the boot-time registration knows only
	// the YAML-seeded in-memory tokens.
	wsHub *ws.Hub
	// authMw and sessionResolve are the auth middleware + session
	// resolver built by the auth phase. When SQLite persistence is
	// available this phase swaps authMw for the chained stores and
	// re-binds the REST resolver; the updated values come back via
	// restWiring.
	authMw         *auth.Middleware
	restResolve    func(next http.Handler) http.Handler
	sessionResolve func(next http.Handler) http.Handler
}

// restWiring is the result of the REST wiring phase. It surfaces the
// values the REST router/server build (and the shutdown path) read
// later in the composition root.
type restWiring struct {
	statusMetrics *middleware.StatusMetrics
	auth          *handlers.AuthDeps
	configAdmin   handlers.ConfigAdminService
	userAdmin     handlers.UserAdminService
	tokenAdmin    handlers.TokenAdminService
	centralAdmin  handlers.CentralAdminService
	// tokenPurger drops every bearer token bound to a subject, across
	// both the durable and the in-memory token store. The user-delete
	// route reads it so a removed account keeps no live credential in
	// either.
	tokenPurger handlers.TokenPurger
	// authMw and authResolve carry the (possibly swapped) auth
	// middleware + REST resolver back to the caller. They equal the
	// input values when SQLite persistence is unavailable.
	authMw      *auth.Middleware
	authResolve func(next http.Handler) http.Handler
}

// seedLegacyAuthFromConfig takes the config file's (YAML) basic-auth users
// and API tokens over into the SQLite user/token stores, where credentials
// live from then on (they no longer round-trip through the north.rest config
// section).
//
// A credential the operator deletes through the CRUD surface is not
// resurrected by a later boot. The users are taken over only while the table
// holds no admin: the store never gives up its last one, so no admin means
// that none was ever stored (see [sqlitestore.UserStore.HasAdmin]). The
// tokens are taken over once per database, which the database records.
//
// Whatever it takes over, the config file's own copy stops being a way in:
// [configFileUsers] closes it for the users, and the tokens are dropped from
// fileTokens, which holds nothing else at this point of the boot. They stay
// only when the database could not store them. A nil store is skipped.
func seedLegacyAuthFromConfig(
	ctx context.Context,
	users *sqlitestore.UserStore,
	tokens *sqlitestore.TokenStore,
	fileTokens *auth.MemoryTokenStore,
	cfg *config.Config,
	logger *slog.Logger,
) {
	for _, path := range cfg.ShortTokens() {
		logger.Warn("auth.token.short",
			slog.String("setting", path),
			slog.String("effect", "the token is short enough to be guessed"),
			slog.String("remedy", fmt.Sprintf("use a random one of at least %d characters", config.MinTokenLength)))
	}
	if users != nil && len(cfg.North.REST.Auth.Users) > 0 {
		if err := users.SeedAdmins(ctx, cfg.North.REST.Auth.Users); err != nil {
			logger.Warn("auth.seed.user", slog.String("err", err.Error()))
		}
		if err := users.RepairHashedSeeds(ctx, cfg.North.REST.Auth.Users); err != nil {
			logger.Warn("auth.seed.user.repair",
				slog.String("err", err.Error()),
				slog.String("effect", "users given as a bcrypt hash in the config file may be unable to sign in until the database can be written and the daemon is restarted"))
		}
		warnOnIgnoredConfigUsers(ctx, users, cfg.North.REST.Auth.Users, logger)
	}
	if tokens != nil && len(cfg.North.REST.Auth.Tokens) > 0 {
		taken, err := tokens.SeedFromConfig(ctx, cfg.North.REST.Auth.Tokens, configTokenSubject)
		if err != nil {
			logger.Warn("auth.seed.token", slog.String("err", err.Error()))
		}
		if taken {
			if fileTokens != nil {
				for _, t := range fileTokens.List() {
					fileTokens.DeleteByID(t.ID)
				}
			}
			warnOnIgnoredConfigTokens(ctx, tokens, cfg.North.REST.Auth.Tokens, logger)
		}
	}
}

// lockoutHelp names the published section on getting back in.
const lockoutHelp = "docs/admin/troubleshooting.md, section Authentication lockout"

// warnOnIgnoredConfigUsers names, on every boot, the users of the config file
// that do not sign in as the file says because the database decides. Nothing
// else tells the operator: from the outside it is a refused login.
//
// Whether the file or the web interface was changed last cannot be told, so
// the database wins either way. That makes an edit of the file the case that
// needs the hint most, an admin who meant to reset a password there above all.
//
// It costs one key derivation per user whose password stands in the file in
// plain text, once per boot, as loading the file's users already does. Before
// the database holds an admin the file is still the way in and there is
// nothing to report.
func warnOnIgnoredConfigUsers(ctx context.Context, users *sqlitestore.UserStore, file map[string]string, logger *slog.Logger) {
	has, err := users.HasAdmin(ctx)
	if err != nil {
		logger.Warn("auth.config_users.check", slog.String("err", err.Error()))
		return
	}
	if !has {
		return
	}
	names := map[sqlitestore.ConfigUserState][]string{}
	for name, password := range file {
		state, err := users.ConfigUserState(ctx, name, password)
		if err != nil {
			logger.Warn("auth.config_users.check", slog.String("err", err.Error()))
			return
		}
		names[state] = append(names[state], name)
	}
	for state, reason := range map[sqlitestore.ConfigUserState]string{
		sqlitestore.ConfigUserMissing: "the database holds no such user: deleted there, or added to the file after its users were taken over",
		sqlitestore.ConfigUserDiffers: "the database holds another password for the user: changed there, or edited in the file after its users were taken over (an entry given as a hash is compared as text, so its password may still be the right one)",
	} {
		ignored := names[state]
		if len(ignored) == 0 {
			continue
		}
		slices.Sort(ignored)
		logger.Warn("auth.config_users.ignored",
			slog.Any("users", ignored),
			slog.String("reason", reason),
			slog.String("effect", "the database decides who signs in, not the entry in the config file"),
			slog.String("remedy", "change the user in the web interface and remove the entry from the config file; without a working admin login see "+lockoutHelp))
	}
}

// warnOnIgnoredConfigTokens names, on every boot, the API tokens of the
// config file that the token table does not hold. A token is named by its
// fingerprint, never by its value.
func warnOnIgnoredConfigTokens(ctx context.Context, tokens *sqlitestore.TokenStore, file map[string]string, logger *slog.Logger) {
	rows, err := tokens.List(ctx)
	if err != nil {
		logger.Warn("auth.config_tokens.check", slog.String("err", err.Error()))
		return
	}
	known := make(map[string]struct{}, len(rows))
	for i := range rows {
		known[rows[i].Fingerprint] = struct{}{}
	}
	ignored := make([]string, 0, len(file))
	for secret := range file {
		fp := sqlitestore.TokenFingerprint(secret)
		if _, ok := known[fp]; !ok {
			ignored = append(ignored, fp)
		}
	}
	if len(ignored) == 0 {
		return
	}
	slices.Sort(ignored)
	logger.Warn("auth.config_tokens.ignored",
		slog.Any("fingerprints", ignored),
		slog.String("reason", "the database does not hold the token: deleted there, or added to the file when the database already held tokens"),
		slog.String("effect", "requests with the token are refused"),
		slog.String("remedy", "create a token in the web interface, use it in the client, and remove the entry from the config file"))
}

// wireREST performs the REST wiring phase of the composition root: it
// starts the SQLite health probe, runs the
// idempotent one-shot seeds for the users and centrals tables, layers
// the SQLite stores on top of the in-memory auth stores, wires the REST
// status metrics into the health tracker, and assembles the REST auth
// deps + admin services.
//
// There are no inline defers in the phase, so it returns no teardown.
//
//nolint:funlen,gocognit // composition/wiring: REST handler + router assembly
func wireREST(ctx context.Context, d restWiringDeps) restWiring {
	cfg := d.cfg
	logger := d.logger

	authMw := d.authMw
	// baseResolve is the auth + session chain this phase hands to the
	// router: the boot-time one, or the chained-store one built below
	// when the app database opened.
	baseResolve := d.restResolve

	// Optional CCU authentication provider (ADR 0043). Its position in
	// the login chain is governed by `auth.ccu.primary`: when primary
	// (the default when enabled) the CCU is tried first, otherwise last.
	// Either way local users remain a break-glass fallback because the
	// CCU store maps every failure to "unauthenticated".
	ccuStore := buildCCUAuthStore(cfg, d.reg, d.sqCentrals, logger)
	ccuPrimary := ccuAuthPrimary(cfg.North.REST.Auth.CCU)
	fileUsers := configFileUsers{database: d.sqUsers, file: d.users}

	// The chain, not either store alone, is the set of stores a bearer
	// token can authenticate against: the durable one plus the in-memory
	// one the legacy POST /auth/tokens still writes into. It is therefore
	// also what an account deletion has to purge — purging only the
	// durable store leaves the deleted user a live credential in the
	// fallback the bearer chain reaches the moment SQLite misses.
	chainedTokens := auth.ChainedTokenStore{Primary: d.sqTokens, Secondary: d.tokens}

	if d.auditDB != nil && d.healthTracker != nil {
		stopProbe := sqlitestore.StartHealthProbe(ctx, d.auditDB, d.healthTracker, sqlitestore.DefaultProbeInterval)
		_ = stopProbe // daemon shutdown handled by the parent context cancel
	}

	if d.auditDB != nil {
		// Take the config file's (YAML) users and API tokens over into the
		// SQLite stores. This is what keeps an operator's YAML-pinned logins
		// working once credentials live in the database.
		seedLegacyAuthFromConfig(ctx, d.sqUsers, d.sqTokens, d.tokens, cfg, logger)

		// Same idempotent seed for the centrals table: if SQLite is
		// empty AND the YAML lists at least one CCU, copy the list
		// into the centrals table so the SPA's CCUs tab shows the
		// running config from the first boot. After that, edit
		// authoritatively via the SPA.
		if n, err := d.sqCentrals.Count(ctx); err == nil && n == 0 {
			for i := range cfg.Centrals {
				cc := &cfg.Centrals[i]
				row := sqlitestore.CentralRow{
					Name: cc.Name,
					// The southbound bring-up ran before this seed and has
					// already resolved the CCU's serial, but the backfill it
					// performs updates an existing row — and on a first boot
					// there is none yet, so it matched nothing and reported
					// success. Carrying the resolved serial into the seed is
					// what makes the first boot persist it; SSDP then
					// recognises a host-configured CCU (localhost, where a
					// host match can never succeed) by serial instead.
					Serial:                serialForSeed(d.reg, cc.Name),
					KeySerial:             keySerialForSeed(d.reg, cc),
					Host:                  cc.Host,
					Port:                  cc.Port,
					JSONRPCPort:           cc.JSONRPCPort,
					Username:              cc.Username,
					PasswordPlain:         cc.Password, // YAML password becomes the SQLite default
					SystemType:            string(cc.SystemType),
					APITokenPlain:         cc.APIToken, // sealed at rest like the password
					APITokenFile:          cc.APITokenFile,
					TLS:                   cc.TLS,
					TLSInsecureSkipVerify: cc.TLSInsecureSkipVerify,
					TLSFingerprint:        cc.TLSFingerprint,
					PrimaryInterface:      cc.PrimaryInterface,
					Interfaces:            cc.Interfaces,
					Ports:                 cc.Ports,
					Visibility:            cc.Visibility,
					Enabled:               true,
				}
				if perr := d.sqCentrals.Put(ctx, row); perr != nil {
					logger.Warn("centrals.seed", slog.String("name", cc.Name), slog.String("err", perr.Error()))
				}
			}
		}

		// The SQLite stores answer first. The in-memory stores behind them
		// are asked only on a clean "unauthenticated" miss: the config
		// file's users while the database holds no admin (see
		// [configFileUsers]), and the tokens the legacy POST /auth/tokens
		// minted.
		//
		// The scheme gates apply here exactly as they do to the
		// pre-swap middleware: SQLite is open on every normal boot, so
		// an ungated rebuild would discard `basic_enabled: false` /
		// `bearer_enabled: false` in essentially every deployment and
		// keep serving the scheme the operator switched off.
		authMw = gatedAuthMiddleware(
			cfg,
			loginChainWithCCU(d.sqUsers, fileUsers, ccuStore, ccuPrimary),
			chainedTokens,
		)
		// The WebSocket hub resolves the in-band {op:"reauth"} token through
		// its own store, and it was handed the in-memory one built from the
		// YAML `auth.tokens` map. Every token the operator mints through the
		// admin surface lives only in SQLite, so it authenticated the upgrade
		// (which goes through the chain above) and then failed reauth, which
		// drops the connection. Register the same chain here.
		if d.wsHub != nil && cfg.North.REST.Auth.BearerAuthEnabled() {
			d.wsHub.SetTokenStore(chainedTokens)
		}
		// Re-bind the chain after swapping the middleware so the REST
		// resolver picks up the chained stores.
		baseResolve = func(next http.Handler) http.Handler {
			return authMw.Resolve(d.sessionResolve(next))
		}
	}

	// The HA Ingress passthrough (ADR 0044) is the INNERMOST resolver so
	// real credentials (bearer/session/basic) always win — it only
	// injects an admin identity when nothing else resolved. It is wired
	// on both paths: gating it on the app database would leave an
	// Ingress-only deployment whose data directory failed to open with
	// no way to authenticate at all, which is exactly the boot the
	// operator needs the UI for.
	ingressMW := auth.IngressPassthrough(buildIngressTrust(cfg, logger), logger)
	// The box-shell SSO passthrough (ADR 0079) sits innermost next to the
	// HA Ingress one: both are fallbacks that only ever inject when no
	// credential resolved, and their stamps (supervised HA add-on vs the
	// openccu-lite add-on) are mutually exclusive deployments.
	occuliteMW := auth.OcculiteSSOPassthrough(buildOcculiteSSOTrust(cfg, logger), logger)
	restResolve := func(next http.Handler) http.Handler {
		return baseResolve(ingressMW(occuliteMW(next)))
	}

	// REST status metrics — 5xx/4xx counters surfaced as health
	// gauges. Wired into the chi middleware chain via Deps.StatusMetrics
	// and read back through RegisterGauge so the diagnostics dump and
	// the SPA's Diagnostics view can render the values.
	restStatusMetrics := middleware.NewStatusMetrics()
	if d.healthTracker != nil {
		sm := restStatusMetrics
		d.healthTracker.RegisterGauge("rest.5xx",
			func() float64 { return float64(sm.ServerErrors()) })
		d.healthTracker.RegisterGauge("rest.4xx",
			func() float64 { return float64(sm.ClientErrors()) })
		d.healthTracker.RegisterGauge("rest.requests_total",
			func() float64 { return float64(sm.TotalRequests()) })
	}

	// Mark the session cookie Secure whenever the deployment terminates
	// TLS — directly (TLSEnabled) or behind a proxy the operator has
	// declared via CSRFSecure or an https public_url. Without this the
	// cookie rides plaintext requests and a downgraded request can leak it.
	secureCookie := cookiesSecure(cfg)
	// The token create/revoke entries go through the durable recorder, not
	// the raw ring: with a database present the audit read path serves
	// exclusively from SQL, so a buffer-only entry is invisible on
	// GET /api/v1/audit and gone entirely after a restart — leaving the
	// issuance and revocation of a credential with no trace at all.
	var auditRec audit.Recorder
	switch {
	case d.auditRec != nil:
		auditRec = d.auditRec
	case d.auditBuf != nil:
		auditRec = d.auditBuf
	}
	// One log for every way in, so a sweep over the form and HTTP Basic is
	// gathered by the same rule. Without a recorder nothing is kept.
	var logins *audit.LoginLog
	if auditRec != nil {
		logins = audit.NewLoginLog(auditRec, accountLookup(d.sqUsers, d.users, logger))
		if authMw != nil {
			authMw.BasicFailed = func(ctx context.Context, username string) {
				logins.Failed(ctx, username, audit.LoginBasic)
			}
		}
	}
	restAuth := &handlers.AuthDeps{
		Logins:        logins,
		Users:         d.users,
		Sessions:      d.sessions,
		Tokens:        d.tokens,
		Secure:        secureCookie,
		AuditRecorder: auditRec,
	}
	// When SQLite-backed user persistence is available, route the
	// /auth/login resolver through the same chain the header schemes use.
	// The legacy /auth/users read path continues to hit the in-memory
	// snapshot via AuthDeps.Users.
	if d.sqUsers != nil {
		restAuth.LoginUsers = loginChainWithCCU(d.sqUsers, fileUsers, ccuStore, ccuPrimary)
	}

	// Admin services backed by the SQLite stores opened above. The user,
	// token and central interfaces (UserAdminService / TokenAdminService /
	// CentralAdminService) are satisfied directly by the corresponding
	// *sqlite.Store; ConfigAdminService goes through configAdminAdapter,
	// which layers the section store over the config store.
	var (
		configAdminSvc  handlers.ConfigAdminService
		userAdminSvc    handlers.UserAdminService
		tokenAdminSvc   handlers.TokenAdminService
		centralAdminSvc handlers.CentralAdminService
	)
	if d.configStore != nil {
		configAdminSvc = configAdminAdapter{store: d.configStore, sections: d.sqSections}
		userAdminSvc = d.sqUsers
		tokenAdminSvc = d.sqTokens
		centralAdminSvc = d.sqCentrals
	}

	return restWiring{
		statusMetrics: restStatusMetrics,
		auth:          restAuth,
		configAdmin:   configAdminSvc,
		userAdmin:     userAdminSvc,
		tokenAdmin:    tokenAdminSvc,
		centralAdmin:  centralAdminSvc,
		tokenPurger:   chainedTokens,
		authMw:        authMw,
		authResolve:   restResolve,
	}
}

// serialForSeed returns the serial the southbound bring-up resolved for
// centralName, or "" when the central is not registered yet or its CCU has not
// answered. Empty is the documented value for a row whose serial is unknown,
// and the periodic backfill fills it in later.
func serialForSeed(reg *central.Registry, centralName string) string {
	if reg == nil {
		return ""
	}
	u, ok := reg.Get(centralName)
	if !ok || u == nil {
		return ""
	}
	return u.SystemInformation().Serial
}

// keySerialForSeed is the key anchor (ADR 0096) a first-boot seed row
// carries: the configured one, else the anchor the running central already
// keys on. The bring-up's pin ran before the row existed and matched nothing,
// so without this the anchor would wait for the next connect.
func keySerialForSeed(reg *central.Registry, cc *config.CentralConfig) string {
	if cc.KeySerial != "" {
		return cc.KeySerial
	}
	if reg == nil {
		return ""
	}
	return reg.CanonicalKeySerial(cc.Name)
}

// cookiesSecure reports whether the daemon's cookies carry the Secure flag:
// the deployment terminates TLS itself (TLSEnabled), or the operator declared
// a terminating proxy via csrf_secure, or public_url is https. One rule for
// the session cookie and the CSRF double-submit cookie.
func cookiesSecure(cfg *config.Config) bool {
	return cfg.North.REST.TLSEnabled() ||
		cfg.North.REST.CSRFSecure ||
		strings.HasPrefix(strings.ToLower(cfg.North.REST.PublicURL), "https://")
}
