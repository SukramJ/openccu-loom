// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	hapublisher "sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/openccu-loom/internal/alarm"
	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/auth/oidc"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/i18n"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	northbridge "github.com/SukramJ/openccu-loom/internal/north/bridge"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/internal/north/ui"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// The REST/HTTP server is a PhaseLate rest.Service on the north-bound
// bridge.Registry (ADR 0047).

// authStores bundles the in-memory auth state the composition root builds
// before the REST phase. Without a database they are the only stores. With one,
// wireREST takes their credentials over and puts the SQLite-backed stores in
// front.
type authStores struct {
	users          *auth.MemoryUserStore
	tokens         *auth.MemoryTokenStore
	sessions       *auth.SessionStore
	authMw         *auth.Middleware
	sessionResolve func(http.Handler) http.Handler
	restResolve    func(http.Handler) http.Handler
}

// gatedAuthMiddleware builds the header-auth middleware from the two stores,
// honouring the tri-state scheme gates: the middleware only receives the store
// whose scheme is enabled, and a nil store disables that scheme (see
// [auth.NewMiddleware]). The concrete stores stay available to their callers
// regardless — SPA login and the user/token admin endpoints work on them
// independently of the header-based schemes.
//
// It is shared by every construction site (boot-time in-memory stores, and the
// SQLite-chained rebuild in wireREST) because a site that skips the gate
// re-enables a scheme the operator switched off, with no signal that the
// setting did nothing.
func gatedAuthMiddleware(cfg *config.Config, users auth.UserStore, tokens auth.TokenStore) *auth.Middleware {
	var mwUsers auth.UserStore
	if cfg.North.REST.Auth.BasicAuthEnabled() {
		mwUsers = users
	}
	var mwTokens auth.TokenStore
	if cfg.North.REST.Auth.BearerAuthEnabled() {
		mwTokens = tokens
	}
	return auth.NewMiddleware(mwUsers, mwTokens)
}

// buildAuthStores constructs the in-memory user/token/session stores from
// cfg.North.REST.Auth, registers the token store on the WS hub, and chains
// the token + session resolvers. The SPA authenticates via the session cookie
// POST /auth/login sets, API clients via Bearer or Basic, so both resolvers
// run on the REST listener.
//
// When sessionPersist is non-nil the session store is durable (SQLite-backed,
// save-through): it hydrates active sessions on boot and mirrors
// Issue/Revoke. Without it, or when hydration fails, sessions live in memory
// only.
func buildAuthStores(cfg *config.Config, wsHub *ws.Hub, sessionPersist auth.SessionPersistence, accounts *sqlitestore.UserStore, logger *slog.Logger) authStores {
	users := auth.NewMemoryUserStore()
	for name, pass := range cfg.North.REST.Auth.Users {
		hashed, err := auth.HashPassword(pass)
		if err != nil {
			slog.Warn("auth: skipping YAML-seeded user with unhashable password",
				slog.String("user", name), slog.Any("error", err))
			continue
		}
		users.Put(name, hashed, auth.RoleAdmin)
	}
	tokens := auth.NewMemoryTokenStore(buildTokenMap(cfg))
	sessions := buildSessionStore(sessionPersist, logger, auth.SessionStoreOptions{
		IdleTTL: cfg.North.REST.Auth.SessionIdleTimeout,
		Keep:    sessionStillAllowed(cfg, accountLookup(accounts, users, logger)),
	})

	if cfg.North.REST.Auth.BearerAuthEnabled() {
		// WS upgrades authenticate via the same Bearer tokens; the hub
		// only learns the store when the scheme is on.
		wsHub.SetTokenStore(tokens)
	}
	authMw := gatedAuthMiddleware(cfg, users, tokens)

	sessionResolve := auth.SessionMiddleware(sessions)
	restResolve := func(next http.Handler) http.Handler {
		return authMw.Resolve(sessionResolve(next))
	}
	return authStores{
		users:          users,
		tokens:         tokens,
		sessions:       sessions,
		authMw:         authMw,
		sessionResolve: sessionResolve,
		restResolve:    restResolve,
	}
}

// sessionStillAllowed tells which stored sessions go on after a start: those
// whose principal could still sign in. A session of the identity provider
// ends when that was switched off. One of a name without an account here can
// only come from the CCU, and ends when the CCU's users no longer sign in.
func sessionStillAllowed(cfg *config.Config, known func(ctx context.Context, name string) (string, bool)) func(auth.Identity) bool {
	return func(id auth.Identity) bool {
		if id.Scheme == auth.SchemeOIDC {
			return cfg.North.REST.Auth.OIDC.Enabled
		}
		if ccuAuthEnabled(cfg.North.REST.Auth.CCU) {
			return true
		}
		_, ok := known(context.Background(), id.Subject)
		return ok
	}
}

// buildSessionStore returns a save-through session store when a durable
// backing is available, else the in-memory store. A persistence
// hydration error degrades to in-memory (login still works) rather than
// aborting boot.
//
// opts carries the operator's `north.rest.auth.session_idle_timeout`: the
// idle eviction is a documented control of the store, and this is the one
// place the configured value reaches it — every constructor below takes it.
func buildSessionStore(persist auth.SessionPersistence, logger *slog.Logger, opts auth.SessionStoreOptions) *auth.SessionStore {
	if persist == nil {
		return auth.NewSessionStoreWithOptions(opts)
	}
	sessions, err := auth.NewPersistentSessionStoreWithOptions(persist, logger, opts)
	if err != nil {
		logger.Warn("auth.session.persist.hydrate",
			slog.String("err", err.Error()),
			slog.String("effect", "sessions in-memory only this run"))
		return auth.NewSessionStoreWithOptions(opts)
	}
	return sessions
}

// uiMountDeps bundles the live subsystems the server-rendered diagnostic UI
// router needs. Since the SPA owns login + onboarding, this is now just the
// health reader and translation catalogues behind /health and /about.
type uiMountDeps struct {
	healthAdapter *adapter.HealthAdapter
	catalogs      *i18n.Catalogs
}

// buildBootstrapRouter builds the server-rendered diagnostic surface
// (/health, /about). Since ADR 0044 it is folded onto the REST listener
// (:8119) instead of a stand-alone :8081 server, so it works through one port /
// HA Ingress. Login, logout, OIDC, and first-run onboarding now live in the
// Svelte SPA — this surface exists only as a no-JS fallback for when the SPA
// bundle cannot load. Returns nil when the UI is disabled.
func buildBootstrapRouter(cfg *config.Config, logger *slog.Logger, d uiMountDeps) http.Handler {
	if !cfg.North.UI.IsEnabled() {
		return nil
	}
	return ui.NewRouter(ui.Deps{
		Logger:   logger,
		Lang:     cfg.Locale,
		Health:   d.healthAdapter,
		Catalogs: d.catalogs,
	})
}

// firstRunProbe returns a probe reporting first-run state — no way to
// authenticate yet — that gates the SPA onboarding endpoints
// (GET /api/v1/setup/status, POST /api/v1/setup). nil sqUsers (no durable
// store) reports "not first run" so the probe never traps an operator on a
// backend that cannot persist the onboarding result.
//
// sqTokens and sqCentrals are read live for the same reason the user count
// is: both back an authentication source an operator can add after boot (an
// API token minted through the SPA, a CCU adopted at runtime), and the probe
// gates an endpoint that creates an admin account without any credential.
//
// overlayErr is why the database settings are not in effect, or nil. cfg then
// lacks the logins configured there, OIDC above all, so "nobody can log in"
// cannot be concluded from it and the probe reports false.
func firstRunProbe(
	cfg *config.Config,
	sqUsers *sqlitestore.UserStore,
	sqTokens *sqlitestore.TokenStore,
	sqCentrals *sqlitestore.CentralsStore,
	overlayErr error,
) func(context.Context) bool {
	return func(ctx context.Context) bool {
		if sqUsers == nil || overlayErr != nil {
			return false
		}
		n, err := sqUsers.Count(ctx)
		if err != nil {
			return false
		}
		return firstRunNeedsSetup(cfg, authSources{
			localUsers:      n,
			persistedTokens: hasPersistedToken(ctx, sqTokens),
			hasCentral:      hasConfiguredCentral(ctx, cfg, sqCentrals),
		})
	}
}

// hasPersistedToken reports whether the API-token store holds at least one
// token — a live bearer credential that authenticates through
// [auth.Middleware] exactly like a local user does.
//
// A store error reports true. The probe this feeds opens anonymous admin
// creation, so an unreadable store must not be read as "nobody can
// authenticate"; the user count fails in the same direction.
func hasPersistedToken(ctx context.Context, sqTokens *sqlitestore.TokenStore) bool {
	if sqTokens == nil {
		return false
	}
	n, err := sqTokens.Count(ctx)
	if err != nil {
		return true
	}
	return n > 0
}

// warnOnDormantOnboarding logs once at boot when nobody can log into this
// daemon, or nobody as an administrator. From the SPA these states are
// indistinguishable from a broken login — the log record is the only place that can name the
// cause and the way out.
//
// The first is the deliberate lockout: `bootstrap.allow_first_run_setup: false`
// on a daemon with no authentication source at all. The second is an API token
// as the only credential while `north.rest.auth.bearer_enabled` is false — the
// token then resolves nobody, and onboarding stays closed on purpose, because a
// configured credential must never re-open anonymous admin creation. The third is
// the config file's API tokens as the only credential while the database holds
// none, and the fourth is Home Assistant's login as the only one with a role
// other than admin.
func warnOnDormantOnboarding(ctx context.Context, cfg *config.Config, sqUsers *sqlitestore.UserStore, sqTokens *sqlitestore.TokenStore, sqCentrals *sqlitestore.CentralsStore, logger *slog.Logger) {
	if sqUsers == nil {
		return
	}
	n, err := sqUsers.Count(ctx)
	if err != nil {
		return
	}
	sources := configuredAuthSources(cfg, authSources{
		localUsers:      n,
		persistedTokens: hasPersistedToken(ctx, sqTokens),
		hasCentral:      hasConfiguredCentral(ctx, cfg, sqCentrals),
	})
	if len(sources) == 1 && sources[0] == authSourceAPIToken && !cfg.North.REST.Auth.BearerAuthEnabled() {
		logger.Warn("auth.scheme.dormant",
			slog.String("reason", "an API token is the only configured credential and north.rest.auth.bearer_enabled is false"),
			slog.String("effect", "the token authenticates nobody, and onboarding stays closed because a configured credential must not open anonymous admin creation"),
			slog.String("remedy", "set north.rest.auth.bearer_enabled: true in the config file (or seed a local admin) and restart"))
		return
	}
	if len(sources) == 1 && sources[0] == authSourceAPIToken && !hasPersistedToken(ctx, sqTokens) {
		logger.Warn("auth.config_tokens.dormant",
			slog.String("reason", "the config file's API tokens are the only configured credential, and the database holds none: they were deleted there, or could not be stored (see auth.seed.token)"),
			slog.String("effect", "after a deletion nobody can log in, and onboarding stays closed because a configured credential must not open anonymous admin creation"),
			slog.String("remedy", "add a user under north.rest.auth.users in the config file and restart, or remove north.rest.auth.tokens to open onboarding"))
		return
	}
	if len(sources) == 1 && sources[0] == authSourceIngress && ingressRole(cfg.North.REST.Auth.HAIngress.Role) != auth.RoleAdmin {
		logger.Warn("auth.ingress.no_admin",
			slog.String("reason", "the login through Home Assistant is the only one, and its role is not admin"),
			slog.String("effect", "nobody can administer Loom, and onboarding stays closed because Home Assistant logs its users in"),
			slog.String("remedy", "set north.rest.auth.ha_ingress.role: admin and restart"))
		return
	}
	if cfg.Bootstrap.FirstRunSetupAllowed() || len(sources) > 0 {
		return
	}
	logger.Warn("setup.onboarding.dormant",
		slog.String("reason", "bootstrap.allow_first_run_setup is false and no authentication source is configured"),
		slog.String("effect", "nobody can log in and the onboarding wizard stays closed"),
		slog.String("remedy", "set bootstrap.allow_first_run_setup: true in the config file and restart"))
}

// hasConfiguredCentral reports whether the operator has a central in either
// tier: the boot-time cfg.Centrals snapshot (the YAML tier, plus the DB rows
// layered in at boot) or an enabled row added to the SQLite centrals table
// since — the table is consulted live so a runtime adopt counts immediately.
//
// A store error reports true, as in [hasPersistedToken]: the answer opens
// anonymous admin creation, and an unreadable table is not an empty one.
func hasConfiguredCentral(ctx context.Context, cfg *config.Config, sqCentrals *sqlitestore.CentralsStore) bool {
	if len(cfg.Centrals) > 0 {
		return true
	}
	if sqCentrals == nil {
		return false
	}
	rows, err := sqCentrals.List(ctx)
	if err != nil {
		return true
	}
	return anyEnabledCentral(rows, "")
}

// anyEnabledCentral reports whether rows hold an enabled central other than
// the one named except.
func anyEnabledCentral(rows []sqlitestore.CentralRow, except string) bool {
	for i := range rows {
		if rows[i].Enabled && rows[i].Name != except {
			return true
		}
	}
	return false
}

// firstRunNeedsSetup reports whether the operator still needs onboarding: ONLY
// when there is no way to authenticate yet — no local admin AND no alternative
// provider. In the add-on CCU auth is on by default, so most operators log in
// with their CCU account and never create a local admin; treating that as
// "first run" would trap them on the wizard (regression fixed in 0.14.1).
//
// CCU-delegated login only counts once at least one central is configured:
// it authenticates against a CCU's user database, and with no central there
// is nothing to ask (ADR 0043). Counting it regardless locked a fresh CCU
// add-on install out completely — the wizard was suppressed AND every CCU
// login was rejected, while adding the central needs an authenticated
// session.
//
// The operator can close the surface outright with
// `bootstrap.allow_first_run_setup: false`, which wins over everything else:
// it is a hardening control for deployments that must never expose anonymous
// admin creation, including on a database whose users table was emptied
// (restored volume, blank DB). Its documented consequence is a lockout — with
// the toggle false and no authentication source configured the only way in is
// editing the YAML back and restarting. [warnOnDormantOnboarding] names that
// state in the log so it is diagnosable.
func firstRunNeedsSetup(cfg *config.Config, src authSources) bool {
	return cfg.Bootstrap.FirstRunSetupAllowed() && noAuthSourceConfigured(cfg, src)
}

// authSources carries the facts [noAuthSourceConfigured] can only learn from
// the persistent stores — everything else comes out of cfg. Grouping them
// keeps every call site naming what it passes: the decision opens or closes
// anonymous admin creation, and a silently-swapped positional bool there is
// a remote-privilege bug.
type authSources struct {
	// localUsers is the row count of the SQLite users table.
	localUsers int
	// persistedTokens reports whether the SQLite token store holds at
	// least one API token.
	persistedTokens bool
	// hasCentral reports whether any central is configured, which is what
	// makes CCU-delegated login usable.
	hasCentral bool
}

// noAuthSourceConfigured reports whether the daemon has no way to
// authenticate anyone yet.
//
// Every credential the auth middleware resolves has to be listed here.
// Bearer tokens were missing, and they are resolved FIRST in the chain: a
// token-only deployment — the documented headless setup, since CCU-delegated
// login is off outside the add-on — authenticated its operator perfectly
// while still reporting "first run", which leaves the unauthenticated
// POST /api/v1/setup open for anyone on the network to mint an admin.
//
// A configured credential counts even when the scheme that resolves it is
// currently off. Tokens reach the middleware exclusively through the Bearer
// scheme — [gatedAuthMiddleware] hands it a nil token store when
// `bearer_enabled` is false — so with the scheme off a stored token
// authenticates nobody, and that state does need to be diagnosable. It must
// not be answered by opening anonymous admin creation: an operator who holds
// API tokens has credentials, and re-enabling their scheme is a config edit,
// while POST /api/v1/setup is reachable by anyone who can reach the listener.
// [warnOnDormantOnboarding] names the state in the log instead. Local users
// likewise count regardless of `basic_enabled`: SPA session login resolves
// them without the header scheme.
func noAuthSourceConfigured(cfg *config.Config, src authSources) bool {
	return len(configuredAuthSources(cfg, src)) == 0
}

// The credential sources, named as the boot log names them.
const (
	authSourceLocalUser = "local-user"
	authSourceAPIToken  = "api-token"
	authSourceCCU       = "ccu"
	authSourceOIDC      = "oidc"
	authSourceIngress   = "ha-ingress"
	authSourceBoxSSO    = "occulite-sso"
)

// configuredAuthSources lists every credential source the operator has
// configured. It is the single enumeration of them: [noAuthSourceConfigured]
// asks whether the list is empty, and [warnOnDormantOnboarding] asks whether
// the only entry is one that lets nobody in, or no administrator. Splitting the
// two questions across two lists is how one of them would start missing a
// credential again.
func configuredAuthSources(cfg *config.Config, src authSources) []string {
	sources := make([]string, 0, 6)
	// A persisted local admin, or a YAML-pinned local user.
	if src.localUsers > 0 || len(cfg.North.REST.Auth.Users) > 0 {
		sources = append(sources, authSourceLocalUser)
	}
	// A persisted API token, or a YAML-pinned one (seeded into the store on
	// upgrade).
	if src.persistedTokens || len(cfg.North.REST.Auth.Tokens) > 0 {
		sources = append(sources, authSourceAPIToken)
	}
	// CCU-delegated login authenticates against a CCU's user database, so it
	// only counts once a central exists (ADR 0043).
	if ccuAuthEnabled(cfg.North.REST.Auth.CCU) && src.hasCentral {
		sources = append(sources, authSourceCCU)
	}
	if cfg.North.REST.Auth.OIDC.Enabled {
		sources = append(sources, authSourceOIDC)
	}
	// Home Assistant and the openccu-lite box log their operator in through
	// a proxy in front of the daemon. That operator never sees the wizard
	// ([handlers.SetupStatus] reports it as not required), so no user would
	// ever close the setup for the rest of the network.
	if ingressLoginActive(cfg) {
		sources = append(sources, authSourceIngress)
	}
	if enabled, onBox := occuliteSSOEnabled(cfg); enabled && onBox {
		sources = append(sources, authSourceBoxSSO)
	}
	return sources
}

// awaitShutdown blocks until ctx is cancelled, then runs the graceful
// shutdown sequence: announce the stop to every WebSocket client
// (best-effort) and stop every north-bound server with a bounded timeout;
// the Matter ShutDown event is the node facade's, emitted by its Stop. Production wires ctx to SIGINT/SIGTERM via
// signal.NotifyContext in main.go; tests pass a context.WithCancel ctx so
// they can drive shutdown without signals.
func awaitShutdown(ctx context.Context, logger *slog.Logger, northBridges *northbridge.Registry, wsHub *ws.Hub) {
	logger.Info("daemon.ready")
	<-ctx.Done()
	// context.Cause is non-nil once ctx is cancelled (guaranteed here by the
	// receive above), but guard anyway so a future caller can't trip a nil
	// dereference.
	cause := "canceled"
	if c := context.Cause(ctx); c != nil {
		cause = c.Error()
	}
	logger.Info("daemon.shutdown", slog.String("cause", cause))

	// Tell every WebSocket client the daemon is going away before the
	// servers stop. It is the counterpart of the MQTT bridge's
	// AnnounceOffline: on MQTT a broker holds the last will, so a client
	// learns about a stopped daemon either way, while a WebSocket client
	// sees only a socket that stopped answering — indistinguishable from
	// its own network dropping. The announcement is bounded and
	// best-effort; a SIGKILL cannot send it, and detecting that stays the
	// client's job.
	if wsHub != nil {
		announceCtx, cancelAnnounce := context.WithTimeout(context.Background(), wsShutdownAnnounceTimeout)
		//nolint:contextcheck // shutdown path: the daemon ctx is already cancelled, so the announcement carries its own deadline
		wsHub.PublishDaemonShuttingDown(announceCtx, time.Now().UTC())
		cancelAnnounce()
	}

	// The Matter ShutDown event (§11.1.6.2) is the node facade's: its Stop
	// emits it before the bridge goes down (matterService → bundle.stop).

	//nolint:contextcheck // shutdown path must not inherit the cancelled daemon ctx
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Reverse-order StopAll: the REST/HTTP surface (registered last) stops
	// first — a graceful drain before the rest of the daemon tears down —
	// then the webhook.
	northBridges.StopAll(shutdownCtx) //nolint:contextcheck // shutdown path: shutdownCtx intentionally not derived from daemon ctx
}

// wsShutdownAnnounceTimeout bounds how long the shutdown waits for the
// "daemon is stopping" broadcast to reach the wire. It is deliberately far
// below the 15 s server-stop budget below: the announcement is a courtesy
// that saves a client one reconnect cycle, never a reason to hold up a
// shutdown a supervisor is already timing.
const wsShutdownAnnounceTimeout = 500 * time.Millisecond

// configTokenSubject is the name the config file's API tokens act under. The
// file gives them none, and the token itself must not be it: the subject is
// shown, logged and audited.
const configTokenSubject = "config-token"

func buildTokenMap(cfg *config.Config) map[string]auth.Identity {
	out := make(map[string]auth.Identity, len(cfg.North.REST.Auth.Tokens))
	for token, role := range cfg.North.REST.Auth.Tokens {
		out[token] = auth.Identity{Subject: configTokenSubject, Role: auth.Role(role)}
	}
	return out
}

func buildCORS(cfg *config.Config) *middleware.CORSConfig {
	if len(cfg.North.REST.CORS) == 0 {
		return nil
	}
	return &middleware.CORSConfig{Origins: cfg.North.REST.CORS}
}

// mqttStack bundles every MQTT component the composition root builds
// and tears down as one unit.
type mqttStack struct {
	wiring    *mqtt.Wiring
	lifecycle *mqtt.Lifecycle
	client    mqtt.Client
	// publishLatency times broker acknowledgements. Nil when MQTT is
	// disabled, which the gauge registration handles rather than the
	// probe pretending to have data.
	publishLatency *mqtt.LatencyProbe
	// sweep is the retained-store sweeps' own broker connection. Nil when no
	// broker is configured (the no-op client subscribes in-process and fans
	// nothing out). It MUST NOT be the same object as client — that identity
	// is what doubles every inbound command for the length of a sweep window.
	// TestSweepsDoNotRideTheCommandClient pins that it is built and distinct;
	// TestTheBridgeRoutesItsSweepsThroughTheSweepConnection pins that the
	// bridge actually sweeps on it, which is the half that decides.
	sweep *mqtt.SweepSubscriber
	// sweepTCP is the CONNECT the sweep connection above is really dialled
	// with — the struct [buildMQTT] hands to the factory, not a second copy
	// of it. Recorded on the stack so a test can read the ASSEMBLED value:
	// reading sweepTCPConfig's return instead is correct only for as long as
	// buildMQTT uses that return verbatim, and one `sweepTCP.Will = …` line
	// inside buildMQTT would restore the exact invisible hazard
	// TestTheSweepConnectionCarriesNoLastWill exists to keep out, with the
	// test still green. Zero when no broker is configured.
	sweepTCP mqtt.TCPConfig
}

// northTCPConfig is the CONNECT this daemon dials the north-bound broker
// with, including its last will.
//
// Extracted from [buildMQTT] so the will can be READ rather than reconstructed.
// It is built here and not by the bridge because it belongs to CONNECT and the
// client is constructed before a bridge exists — so its topic can drift from
// the one the published entities reference. A test that hand-rebuilds
// `mqtt.Will{Topic: buildLWTTopic(cfg), …}` agrees with a second copy of itself
// and sees none of that; TestConfiguredLastWillMatchesTheBridgePolicy reads
// this function's output.
//
// It also carries the broker TLS configuration (see [mqttTLSConfig]); the
// error is that function's.
func northTCPConfig(cfg *config.Config, logger *slog.Logger) (mqtt.TCPConfig, error) {
	// MQTT 5.0 is the transport default; operators pin
	// north.mqtt.protocol_version to "3.1.1" for brokers without
	// v5 support (no silent downgrade on the wire).
	var protoVersion mqtt.ProtocolVersion
	switch cfg.North.MQTT.ProtocolVersion {
	case "", "5":
		protoVersion = mqtt.ProtocolV50
	case "3.1.1":
		protoVersion = mqtt.ProtocolV311
	default:
		logger.Warn("mqtt.protocol_version.unknown",
			slog.String("value", cfg.North.MQTT.ProtocolVersion),
			slog.String("effect", "using MQTT 5.0"))
		protoVersion = mqtt.ProtocolV50
	}
	tlsCfg, err := mqttTLSConfig(cfg.North.MQTT, logger)
	if err != nil {
		return mqtt.TCPConfig{}, err
	}
	return mqtt.TCPConfig{
		BrokerURL: cfg.North.MQTT.BrokerURL,
		ClientID:  cfg.North.MQTT.ClientID,
		Username:  cfg.North.MQTT.Username,
		Password:  cfg.North.MQTT.Password,
		TLSConfig: tlsCfg,
		Will: &mqtt.Will{
			Topic: buildLWTTopic(cfg),
			// `<base>/connected` = 0: mqtt-smarthome 2.0 §3.1's "not
			// running" level (ADR 0083), the payload the runtime's
			// [hapublisher.Runtime.Will] reports for a SmartHomeLayout.
			Payload: []byte(hapublisher.ConnectedPayloadDown),
			Retain:  true,
		},
		CleanStart:      true,
		ProtocolVersion: protoVersion,
		Logger:          logger,
	}, nil
}

// mqttTLSConfig is the broker TLS configuration for m, or nil on a
// plaintext broker_url — the scheme selects TLS, and [config.Config.Validate]
// has already refused tls_ca_file / tls_insecure_skip_verify on one. The
// certificate is verified for the broker's host name, against tls_ca_file
// when set and the system roots otherwise.
//
// Validation loaded the CA bundle once; it is loaded again here because the
// file may have changed or vanished since, and a connection that cannot use
// it must fail rather than quietly fall back to the system roots.
func mqttTLSConfig(m config.NorthMQTT, logger *slog.Logger) (*tls.Config, error) {
	u, err := url.Parse(m.BrokerURL)
	if err != nil {
		return nil, config.BrokerURLParseError(m.BrokerURL, err)
	}
	if !config.MQTTTLSScheme(u.Scheme) {
		return nil, nil
	}
	tlsCfg, err := mqtt.NewClientTLSConfigWithCA(u.Hostname(), m.TLSCAFile, m.TLSInsecureSkipVerify)
	if err != nil {
		return nil, fmt.Errorf("mqtt: tls_ca_file: %w", err)
	}
	if m.TLSInsecureSkipVerify {
		logger.Warn("mqtt.tls.insecure_skip_verify",
			slog.String("effect", "the broker certificate is NOT verified; anyone on the path can impersonate the broker and read the credentials"))
	}
	return tlsCfg, nil
}

// sweepSubscriberFor returns the subscribe client the bridge's retained-store
// sweeps ride on: the dedicated sweep connection when one was built, and the
// shared client only in the no-broker wiring, where the recording no-op client
// is the only subscriber there is and no broker fans anything out.
func sweepSubscriberFor(sweep *mqtt.SweepSubscriber, fallback mqtt.Client) mqtt.Subscriber {
	if sweep != nil {
		return sweep
	}
	return fallback
}

// sweepTCPConfig is the CONNECT the retained-store sweeps' own connection
// dials with, and it is deliberately not [northTCPConfig].
//
// No Will, and that absence is the whole point. This connection comes and
// goes with every sweep window and is dropped outright when an UNSUBSCRIBE
// fails, so a will on it would publish the instance's retained `0` to
// `<base>/connected` on any drop the broker noticed ungracefully — a
// broker kick, a dropped socket — and grey out every entity of every CCU
// while the daemon runs on, publishing fine, with nothing in any log saying
// so. A graceful [mqtt.SweepSubscriber.Close] discards a will, which is
// exactly what makes the hazard invisible in normal operation.
//
// A distinct ClientID for the reason a swap needs one: MQTT allows one
// session per identifier (MQTT-3.1.4-2), so sharing the command plane's would
// have the two connections take each other over in a loop. An empty
// configured id stays empty, and the broker assigns a distinct one to each.
//
// Extracted from the closure in [buildMQTT] for the same reason
// [northTCPConfig] was: so the config this daemon really dials with is built
// in one readable place. What the test reads is the ASSEMBLED value on
// [mqttStack.sweepTCP], not this function's return — a test on the return
// alone stays green when buildMQTT mutates the struct after calling it, which
// is the whole hazard. TestTheSweepConnectionCarriesNoLastWill is what turns
// the paragraph above from a comment into a checked statement.
//
// tlsCfg is the command plane's broker TLS configuration (nil on a plaintext
// broker): the sweep connection dials the same broker and must trust it the
// same way. It gets its own clone, so the two clients never share a mutable
// *tls.Config.
func sweepTCPConfig(m config.NorthMQTT, proto mqtt.ProtocolVersion, tlsCfg *tls.Config, logger *slog.Logger) mqtt.TCPConfig {
	if tlsCfg != nil {
		tlsCfg = tlsCfg.Clone()
	}
	return mqtt.TCPConfig{
		BrokerURL:       m.BrokerURL,
		TLSConfig:       tlsCfg,
		ClientID:        sweepClientID(m.ClientID),
		Username:        m.Username,
		Password:        m.Password,
		CleanStart:      true,
		ProtocolVersion: proto,
		Logger:          logger,
	}
}

// sweepClientID derives the sweep connection's client identifier from the
// configured one. An empty configured id stays empty so the broker assigns a
// distinct identifier to each connection; a configured one gets a suffix,
// because two sessions under one identifier take each other over
// (MQTT-3.1.4-2) and the two connections would kick each other in a loop.
func sweepClientID(configured string) string {
	if configured == "" {
		return ""
	}
	return configured + "-sweep"
}

// scheduleWeekProfileSink adapts [adapter.SchedulesDomain] to the
// [mqtt.WeekProfileSink] contract. The schedules domain resolves the
// device through the central registry passed at construction time, so
// the central + iface arguments from the MQTT topic are intentionally
// dropped here. Priority is also dropped: SchedulesDomain sets its own.
type scheduleWeekProfileSink struct {
	sd *adapter.SchedulesDomain
}

func (a scheduleWeekProfileSink) SetActiveProfile(
	ctx context.Context, _, _, deviceAddress string, channelIdx int,
	profileKey string, _ hmenum.CommandPriority,
) error {
	return a.sd.SetActiveProfile(ctx, deviceAddress, channelIdx, profileKey)
}

// alarmSourceMQTT tags every alarm verb the raw MQTT command plane issues
// so the journal / audit trail attributes it correctly.
const alarmSourceMQTT = "mqtt"

// alarmMQTTSink adapts the daemon-level alarm engine onto the
// [mqtt.AlarmSink] contract. Zones are daemon-level, so the sink drives
// the engine directly without central scoping. The master verbs fan out
// best-effort over every zone; a per-zone arm failure is collected and
// also surfaced as a FAILED_TO_ARM event through onArmFailure, wired to
// the MQTT alarm publisher once it exists (see wireSystemStatusSubscribers).
type alarmMQTTSink struct {
	svc *alarm.Service

	mu           sync.RWMutex
	onArmFailure func(zoneID, zoneName string, mode hmenum.AlarmMode, blockers []hmevent.AlarmBlockerDetail)
}

// Compile-time proof the sink satisfies the command-subscriber contract.
var _ mqtt.AlarmSink = (*alarmMQTTSink)(nil)

// newAlarmMQTTSink returns a sink over svc, or nil when the alarm service
// is disabled — the command subscriber then leaves the alarm plane unwired.
func newAlarmMQTTSink(svc *alarm.Service) *alarmMQTTSink {
	if svc == nil {
		return nil
	}
	return &alarmMQTTSink{svc: svc}
}

// setArmFailureHook installs the FAILED_TO_ARM publisher. A nil hook
// disables the per-zone failure event.
func (s *alarmMQTTSink) setArmFailureHook(fn func(zoneID, zoneName string, mode hmenum.AlarmMode, blockers []hmevent.AlarmBlockerDetail)) {
	s.mu.Lock()
	s.onArmFailure = fn
	s.mu.Unlock()
}

func (s *alarmMQTTSink) Arm(ctx context.Context, zoneID string, mode hmenum.AlarmMode, code string) error {
	_, err := s.svc.Engine().Arm(ctx, zoneID, engine.ArmRequest{Mode: mode, Code: code, Source: alarmSourceMQTT})
	return err
}

func (s *alarmMQTTSink) Disarm(ctx context.Context, zoneID, code string) error {
	return s.svc.Engine().DisarmWithCode(ctx, zoneID, "", alarmSourceMQTT, code)
}

func (s *alarmMQTTSink) Silence(ctx context.Context, zoneID, code string) error {
	return s.svc.Engine().SilenceWithCode(ctx, zoneID, "", alarmSourceMQTT, code)
}

// Panic fires the engine's loud panic path (silent=false) for the zone —
// the HA TRIGGER command routes here (notes/concepts/alarm-concept.md §7).
func (s *alarmMQTTSink) Panic(ctx context.Context, zoneID string) error {
	return s.svc.Engine().PanicTrigger(ctx, zoneID, false, "", alarmSourceMQTT)
}

// MasterArm arms every zone best-effort. A zone that does not configure
// the requested mode is skipped silently (not a failure); any other arm
// error is collected and surfaces a FAILED_TO_ARM event with the blocking
// sensors.
func (s *alarmMQTTSink) MasterArm(ctx context.Context, mode hmenum.AlarmMode) error {
	eng := s.svc.Engine()
	var errs []error
	zones := eng.Zones()
	for i := range zones {
		a := &zones[i]
		if _, err := eng.Arm(ctx, a.ID, engine.ArmRequest{Mode: mode, Source: alarmSourceMQTT}); err != nil {
			if errors.Is(err, engine.ErrUnknownMode) {
				continue
			}
			errs = append(errs, err)
			s.emitArmFailure(a.ID, a.Name, mode, err)
		}
	}
	return errors.Join(errs...)
}

// ResetMotion clears the latched motion detectors of one zone.
func (s *alarmMQTTSink) ResetMotion(ctx context.Context, zoneID string) error {
	s.svc.Engine().ResetTriggeredMotion(ctx, zoneID, "", alarmSourceMQTT)
	return nil
}

// MasterResetMotion clears the latched motion detectors of every zone.
//
// Neither form returns an error: a per-device failure is counted in the
// engine result and journalled, and there is nothing an MQTT publisher
// could do with it that the journal and the triggered-count topic do
// not already say.
func (s *alarmMQTTSink) MasterResetMotion(ctx context.Context) error {
	s.svc.Engine().ResetTriggeredMotion(ctx, "", "", alarmSourceMQTT)
	return nil
}

// MasterDisarm disarms every zone best-effort.
func (s *alarmMQTTSink) MasterDisarm(ctx context.Context) error {
	eng := s.svc.Engine()
	var errs []error
	zones := eng.Zones()
	for i := range zones {
		a := &zones[i]
		if err := eng.Disarm(ctx, a.ID, "", alarmSourceMQTT); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// emitArmFailure publishes a FAILED_TO_ARM event, extracting the blocking
// sensors from a not-ready refusal.
func (s *alarmMQTTSink) emitArmFailure(zoneID, zoneName string, mode hmenum.AlarmMode, cause error) {
	s.mu.RLock()
	hook := s.onArmFailure
	s.mu.RUnlock()
	if hook == nil {
		return
	}
	var blockers []hmevent.AlarmBlockerDetail
	if nre, ok := errors.AsType[*engine.NotReadyError](cause); ok {
		blockers = nre.Details
	}
	hook(zoneID, zoneName, mode, blockers)
}

// buildOIDCRest constructs the REST OIDC deps backing the SPA's SSO flow
// (`/api/v1/auth/oidc/{start,callback}`). Returns nil when OIDC is disabled
// or misconfigured — the SPA then hides the SSO button.
func buildOIDCRest(cfg *config.Config, logger *slog.Logger, authDeps *handlers.AuthDeps) *handlers.OIDCDeps {
	client := buildOIDCClient(cfg, logger)
	if client == nil {
		return nil
	}
	return handlers.NewOIDCDeps(client, authDeps, logger)
}

// buildOIDCClient builds the OIDC client from the configured issuer without
// contacting it. Provider discovery is deferred to the first login, so an IdP
// that happens to be down while the daemon boots does not disable SSO until
// the next restart — it recovers on its own once the IdP answers again. Only
// a configuration error (missing issuer / client id / redirect URL, or a
// non-HTTPS issuer) yields nil.
func buildOIDCClient(cfg *config.Config, logger *slog.Logger) *oidc.Client {
	oc := cfg.North.REST.Auth.OIDC
	if !oc.Enabled || oc.Issuer == "" {
		return nil
	}
	client, err := oidc.NewDeferred(oidc.Config{
		Issuer:       oc.Issuer,
		ClientID:     oc.ClientID,
		ClientSecret: oc.ClientSecret,
		RedirectURL:  oc.RedirectURL,
		RoleClaim:    oc.RoleClaim,

		RoleMapping:      parseOIDCRoleMapping(oc.RoleMapping, logger),
		AllowWithoutRole: oc.AllowWithoutRole,
	}, nil)
	if err != nil {
		logger.Warn("oidc.discovery", slog.String("err", err.Error()))
		return nil
	}
	return client
}

// parseOIDCRoleMapping converts the configured claim values into roles. A
// value with a role that does not exist is skipped with a warning, so a typo
// cannot grant another role.
func parseOIDCRoleMapping(m map[string]string, logger *slog.Logger) map[string]auth.Role {
	out := make(map[string]auth.Role, len(m))
	for name, role := range m {
		switch r := auth.Role(role); r {
		case auth.RoleAdmin, auth.RoleOperator, auth.RoleViewer:
			out[name] = r
		default:
			logger.Warn("auth.oidc.role_mapping.bad_role", slog.String("role", role))
		}
	}
	return out
}

// buildMQTT assembles one MQTT stack generation (client, bridge, lifecycle)
// from cfg. Returns nil when MQTT is disabled, and an error only when the
// broker TLS configuration cannot be built (see [mqttTLSConfig]).
//
// centralNames resolves the centrals the daemon currently serves. It is a
// function, not a slice, because a CCU adopted at runtime never reaches
// cfg.Centrals: the retained `<base>/info` document is rebuilt on every
// AnnounceOnline and must name the live fleet. A nil func falls back to the
// boot config.
//
// maintenance carries the daemon-side halves of the maintenance topics; the
// zero value refuses the log-level and restart commands.
func buildMQTT(cfg *config.Config, logger *slog.Logger, collector *metrics.MqttCollector, channelHidden func(central, channelAddress string) bool, centralNames func() []string, maintenance mqttMaintenanceHooks) (*mqttStack, error) {
	if !cfg.North.MQTT.Enabled {
		return nil, nil
	}
	if centralNames == nil {
		centralNames = func() []string { return configuredCentralNames(cfg) }
	}
	var client mqtt.Client
	var connector mqtt.Connector
	// sweepSub is the retained-store sweeps' own broker connection, and it is
	// deliberately not the command plane's client. See [mqtt.SweepSubscriber]
	// for the measurement: a `<base>/#` sweep filter on the SAME client as the
	// command filters makes the broker send one copy per matching
	// subscription and go-mqtt re-match each copy against every filter, so
	// every inbound command runs its handler twice for the length of the
	// window — a doubled `PRESS_SHORT`, a doubled program trigger, a doubled
	// alarm arm, with nothing in any log.
	var sweepSub *mqtt.SweepSubscriber
	// Built before the branch so the sweep connection's CONNECT can be
	// recorded on it AT THE POINT the factory closure reads it — see
	// mqttStack.sweepTCP.
	stack := &mqttStack{}
	if cfg.North.MQTT.BrokerURL == "" {
		// No broker configured but enabled → fall back to the
		// recording no-op client so developers can exercise the
		// wiring without a broker.
		client = mqtt.NewNoopClient()
	} else {
		tcpCfg, err := northTCPConfig(cfg, logger)
		if err != nil {
			return nil, err
		}
		protoVersion := tcpCfg.ProtocolVersion
		tcp := mqtt.NewTCPClient(tcpCfg)
		client = tcp
		connector = tcp
		// Assigned onto the stack, and READ BACK from the stack by the
		// factory below, so the config a test reads there is the same struct
		// value the sweep client is constructed from rather than a parallel
		// copy of it.
		stack.sweepTCP = sweepTCPConfig(cfg.North.MQTT, protoVersion, tcpCfg.TLSConfig, logger)
		sweepSub = mqtt.NewSweepSubscriber(func() (mqtt.Client, mqtt.Connector) {
			// A fresh client per connection, so a sweep that failed to
			// unsubscribe cannot hand its stranded filter to the next one.
			sc := mqtt.NewTCPClient(stack.sweepTCP)
			return sc, sc
		}, logger)
	}

	// Circuit breaker between the bridge and the broker: during a
	// degraded-broker phase (link up, acks missing) publishes fail
	// fast with ErrCircuitOpen instead of each stalling on the
	// AckTimeout. Open-transitions feed the CircuitBreakerOpened
	// counter; the reconnect loop stays in charge of the link itself.
	pub := mqtt.NewBreaker(client, mqtt.BreakerConfig{
		OnStateChange: func(from, to mqtt.BreakerState) {
			logger.Warn("mqtt.breaker.state",
				slog.String("from", from.String()),
				slog.String("to", to.String()))
			if to == mqtt.BreakerOpen && collector != nil && collector.CircuitBreakerOpened != nil {
				collector.CircuitBreakerOpened.Inc()
			}
		},
	})
	// Time the broker's acknowledgements on the way through, so the
	// diagnostics gauges can separate "the broker is slow" from "the CCU is
	// slow" — two failure modes that look identical from a stalled north-bound
	// surface. The probe sits outside the breaker deliberately: a publish the
	// breaker refuses never reached the broker and must not be timed as if it
	// had. See [mqtt.LatencyProbe] for what the number does and does not cover.
	probe := mqtt.NewLatencyProbe(pub)
	stack.publishLatency = probe
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base:        cfg.North.MQTT.TopicBase,
		CentralName: pickFirstCentral(cfg),
		// The retained sweeps compare candidate topics against the live
		// topics of every configured CCU, not just the default one — a
		// retired spelling of one CCU's name can be another CCU's live
		// topic, and clearing that would blank a value in use.
		CentralNames: centralNames(),
		// The snapshot above is taken at boot. A CCU adopted afterwards is
		// not in it, so a sweep would judge that CCU's live topics against
		// a fleet it is not part of and clear them; the supplier is asked
		// per sweep instead.
		CentralNamesSupplier: centralNames,
		RawEnabled:           cfg.North.MQTT.RawEnabled,
		HADiscoveryEnabled:   cfg.North.MQTT.DiscoveryEnabled,
		HADiscoveryBundles:   cfg.North.MQTT.DiscoveryBundles,
		BirthTopic:           cfg.North.MQTT.EffectiveBirthTopic(),
		// Off unless the operator asked for it: see BridgeConfig's field
		// doc for what it deletes when a default-base sibling is present.
		RetractUnscopedDiscovery: cfg.North.MQTT.DiscoveryRetractUnscoped,
		SubDevicesEnabled:        cfg.North.MQTT.SubDevicesEnabled,
		LastSeenInterval:         cfg.North.MQTT.LastSeenInterval,
		Locale:                   cfg.Locale,
		Maintenance:              maintenance.config(cfg.North.MQTT.Maintenance),
		Collector:                collector,
		ChannelHidden:            channelHidden,
		// The bridge's discovery runtime logs the orphan sweep, the birth
		// replay and the snapshot teardown — the layer whose failures are
		// invisible from anywhere else.
		Logger: logger,
	}, probe).WithSubscriber(client).WithSweepSubscriber(sweepSubscriberFor(sweepSub, client))
	wiring := mqtt.NewWiring(bridge, logger)

	stack.wiring = wiring
	stack.client = client
	stack.sweep = sweepSub
	if connector != nil {
		lc := mqtt.NewLifecycle(mqtt.DefaultLifecycle(), connector)
		lc.OnConnect(func(ctx context.Context) {
			_ = bridge.AnnounceOnline(ctx)
			// Re-publish every cached Discovery config so HA recovers
			// all entities after a broker restart or clean-session
			// reconnect that wiped the retained store.
			_ = bridge.RepublishDiscovery(ctx)
		})
		stack.lifecycle = lc
	}
	return stack, nil
}

// buildLWTTopic returns the retained LWT/online topic for the bridge,
// before a bridge exists to ask. It delegates to the same builder the online
// publish and every discovery availability entry use rather than re-assembling
// the string: a second assembly drifts from the declared topic the moment the
// base needs normalising, and the will is the one topic whose divergence stays
// invisible until the daemon is already gone.
func buildLWTTopic(cfg *config.Config) string {
	return mqtt.NewTopicBuilder(cfg.North.MQTT.TopicBase).Connected()
}

// buildRateLimitConfig projects the YAML config into the middleware
// shape, returning nil when rate limiting is disabled so the router
// skips the middleware wiring entirely.
func buildRateLimitConfig(cfg *config.Config) *middleware.RateLimitConfig {
	rl := cfg.North.REST.RateLimit
	if !rl.Enabled {
		return nil
	}
	return &middleware.RateLimitConfig{
		RequestsPerSecond: rl.RequestsPerSecond,
		Burst:             rl.Burst,
	}
}

// runtimeCapabilityDetector implements handlers.CapabilityDetector with
// the runtime state captured at daemon-Deps construction time.
type runtimeCapabilityDetector struct {
	mqtt              bool
	matter            bool
	oidc              bool
	ccuAuth           bool
	supervisedRestart bool
	mcp               bool
	mcpWrite          bool
	alarm             bool
	measurements      bool
	addonSelfUpdate   bool
	mqttRaw           bool
	webhookInbound    bool
	adminPersistence  bool
	basicAuth         bool
	bearerAuth        bool
	pairing           bool
	occuliteToken     bool
	occuliteSSO       bool
	haIngress         bool
}

func (r runtimeCapabilityDetector) HasMQTTDiscovery() bool     { return r.mqtt }
func (r runtimeCapabilityDetector) HasMatterBridge() bool      { return r.matter }
func (r runtimeCapabilityDetector) HasOIDC() bool              { return r.oidc }
func (r runtimeCapabilityDetector) HasCCUAuth() bool           { return r.ccuAuth }
func (r runtimeCapabilityDetector) HasSupervisedRestart() bool { return r.supervisedRestart }
func (r runtimeCapabilityDetector) HasMCP() bool               { return r.mcp }
func (r runtimeCapabilityDetector) HasMCPWrite() bool          { return r.mcp && r.mcpWrite }
func (r runtimeCapabilityDetector) HasAlarm() bool             { return r.alarm }
func (r runtimeCapabilityDetector) HasMQTTRaw() bool           { return r.mqttRaw }
func (r runtimeCapabilityDetector) HasWebhookInbound() bool    { return r.webhookInbound }
func (r runtimeCapabilityDetector) HasAdminPersistence() bool  { return r.adminPersistence }
func (r runtimeCapabilityDetector) HasMeasurements() bool      { return r.measurements }
func (r runtimeCapabilityDetector) HasAddonSelfUpdate() bool   { return r.addonSelfUpdate }
func (r runtimeCapabilityDetector) HasBasicAuth() bool         { return r.basicAuth }
func (r runtimeCapabilityDetector) HasBearerAuth() bool        { return r.bearerAuth }
func (r runtimeCapabilityDetector) HasPairing() bool           { return r.pairing }
func (r runtimeCapabilityDetector) HasOcculiteToken() bool     { return r.occuliteToken }
func (r runtimeCapabilityDetector) HasOcculiteSSO() bool       { return r.occuliteSSO }
func (r runtimeCapabilityDetector) HasHAIngress() bool         { return r.haIngress }

// splitListenPort returns the TCP port from a Go net.Listen-style
// address (":8119", "0.0.0.0:8119", "[::]:8119"). Reports ok=false
// for addresses without a numeric port (e.g. Unix sockets, malformed
// strings) so the caller can degrade gracefully.
func splitListenPort(addr string) (int, bool) {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil || portStr == "" {
		return 0, false
	}
	var p int
	if _, err := fmt.Sscanf(portStr, "%d", &p); err != nil {
		return 0, false
	}
	if p <= 0 || p > 65535 {
		return 0, false
	}
	return p, true
}

// wsAllowedOrigins returns the list of origins the WebSocket handler
// should accept when CSRF protection is active. When CSRF is disabled
// (pure API-token setups without browser sessions) the list is empty
// and the handler skips the Origin check entirely. When CSRF is
// enabled the daemon derives the self-origin from its REST listen
// address so the embedded SPA — served on the same host:port — can
// always connect, and any CORS allowed-origins are appended as well.
func wsAllowedOrigins(cfg *config.Config) []string {
	if !cfg.North.REST.CSRFIsEnabled() {
		return nil
	}
	origins := make([]string, 0, 2)
	if port, ok := splitListenPort(cfg.North.REST.Listen); ok {
		origins = append(
			origins,
			fmt.Sprintf("http://localhost:%d", port),
			fmt.Sprintf("https://localhost:%d", port),
		)
	}
	origins = append(origins, cfg.North.REST.CORS...)
	return origins
}

// buildOpenAPIValidator loads the OpenAPI spec from the configured
// path and returns a ready validator, or nil when the file is missing
// or fails to parse. Failures are logged but never abort the daemon —
// a missing spec must not take the REST surface offline; operators
// see the warning and can either supply the spec or flip
// OpenAPIValidate off.
func buildOpenAPIValidator(cfg *config.Config, logger *slog.Logger) *middleware.OpenAPIValidator {
	path := cfg.North.REST.OpenAPISpecPath
	if path == "" {
		path = "assets/openapi.yaml"
	}
	specBytes, err := os.ReadFile(path)
	if err != nil {
		logger.Warn("openapi.spec.read",
			slog.String("path", path),
			slog.String("err", err.Error()),
			slog.String("hint", "set north.rest.openapi_spec_path to the deployed location"))
		return nil
	}
	v, err := middleware.NewOpenAPIValidator(middleware.OpenAPIValidatorConfig{
		Spec:     specBytes,
		Logger:   logger.With(slog.String("component", "openapi")),
		FailOpen: false,
	})
	if err != nil {
		logger.Warn("openapi.spec.parse",
			slog.String("path", path),
			slog.String("err", err.Error()))
		return nil
	}
	logger.Info("openapi.spec.loaded",
		slog.String("path", path))
	return v
}
