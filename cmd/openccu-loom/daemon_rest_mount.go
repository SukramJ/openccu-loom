// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/addonupdate"
	"github.com/SukramJ/openccu-loom/internal/alarm"
	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/build"
	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/channelflags"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/diagnostics"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/i18n"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	northbridge "github.com/SukramJ/openccu-loom/internal/north/bridge"
	discoverymdns "github.com/SukramJ/openccu-loom/internal/north/discovery/mdns"
	"github.com/SukramJ/openccu-loom/internal/north/filter"
	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/internal/north/measurements"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/internal/north/ui"
	"github.com/SukramJ/openccu-loom/internal/sbom"
	"github.com/SukramJ/openccu-loom/internal/security"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/warnings"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmlog"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// restMountDeps bundles every live subsystem the REST router needs. The fields
// mirror the variables the composition root builds before the REST phase; the
// helper assembles them into a [rest.Deps] and mounts the server. Splitting the
// REST phase out keeps the composition root's statement count under the funlen
// budget.
type restMountDeps struct {
	reg *central.Registry
	// instanceID is this installation's identity (sqlite.InstanceID),
	// served on /info and announced over mDNS. Empty without a database.
	instanceID string
	matter     matterWiring
	// measurementsProjection is the forwarder's side of a device's
	// projection, from the southbound phase that wires the forwarder.
	measurementsProjection *measurements.ProjectionPlane
	// discoveryProjection is the Home Assistant discovery side of a
	// device's projection, over the event bridge that announces.
	discoveryProjection *adapter.DiscoveryPlane
	// rawProjection is the raw MQTT side of a device's projection, over
	// the same event bridge.
	rawProjection *adapter.RawPlane
	reload        *reloadDeps

	// bootstrap is the server-rendered, no-JS diagnostic surface (/health,
	// /about), folded onto the REST listener (ADR 0044/0045). noUsers is the
	// first-run probe that gates the SPA onboarding endpoints. Both may be nil
	// (UI off / no durable store).
	bootstrap http.Handler
	noUsers   func(context.Context) bool

	// First-run onboarding stores, shared with the SPA setup endpoints
	// (GET /api/v1/setup/status, POST /api/v1/setup). May be nil (no durable
	// backend → setup reports not-required).
	sqUsers    *sqlitestore.UserStore
	sqCentrals *sqlitestore.CentralsStore
	sqSections *sqlitestore.ConfigSectionStore
	sqTokens   *sqlitestore.TokenStore
	// tokenPurger drops a subject's bearer tokens from every store that
	// can authenticate one — the durable table and the in-memory fallback
	// alike — when the account behind them changes role or is removed.
	tokenPurger handlers.TokenPurger
	// sessions backs the credential-change session-revocation hooks
	// (password change / user update / user delete).
	sessions *auth.SessionStore

	healthAdapter        *adapter.HealthAdapter
	healthTracker        *health.Tracker
	configAdapter        *adapter.ConfigAdapter
	devicesAdapter       *adapter.DevicesAdapter
	deviceAdminDomain    *adapter.DeviceAdminDomain
	ccuMaintenanceDomain *adapter.CCUMaintenanceDomain
	// addonUpdater backs the CCU add-on self-update surface (ADR 0057).
	// Nil when the platform capability check failed (see wireAddonUpdate)
	// — the REST GET then reports supported:false and the check/install
	// verbs answer 404, mirroring the SystemCCU-style always-mounted
	// handler pattern rather than an unmounted-route 404.
	addonUpdater   *addonupdate.Updater
	groupsDomain   *adapter.GroupsDomain
	deviceReloader *adapter.DeviceReloaderAdapter
	// firmwareRefresher backs POST /devices/firmware/refresh (a
	// stateless FirmwareDomain, like the one behind the WS
	// `firmware.refresh` command).
	firmwareRefresher *adapter.FirmwareDomain
	// rpcRecorder is the shared RPC session recorder, constructed once in the
	// composition root so the WS recording.* commands and these REST
	// /diagnostics/rpc-recording routes drive one instance (one auto-stop
	// timer, one status, one restart marker).
	rpcRecorder *adapter.RPCRecorderAdapter
	// editSessions is the shared edit-lock registry — backs both the
	// `/sessions/edit` endpoints and the strict MASTER/LINK paramset-write
	// gate, and is shared with the WS `paramset.put` enforcement.
	editSessions       *handlers.EditSessions
	dpWriterAdapter    *adapter.DataPointWriterAdapter
	customDPDispatcher *adapter.CustomDPDispatcher
	paramsetsDomain    *adapter.ParamsetsDomain
	// paramsetApplyDomain is nil when the paramset-description store is
	// unavailable; the apply routes then answer 503.
	paramsetApplyDomain *adapter.ParamsetApplyDomain
	configRepairDomain  *adapter.ConfigRepairDomain
	rssiMatrixDomain    *adapter.RSSIMatrixDomain
	// parameterDeterminer backs POST .../paramsets/{key}/determine (the
	// MASTER editor's "Determine" button). Shares the registry-resolved
	// backend path with the WS `paramset.determine` command.
	parameterDeterminer *adapter.ParameterDeterminerAdapter
	hubAdapter          *adapter.HubAdapter
	ifaceAdapter        *adapter.InterfacesAdapter
	incidents           handlers.IncidentsReader
	// reports is the CCU diagnostic report service (ADR 0098); nil when
	// the daemon keeps no reports.
	reports *diagnosis.Reports
	// warningsSvc backs GET /warnings (+ per-user silences) and the MCP
	// list_warnings tool; the concrete type serves both narrow views.
	warningsSvc *warnings.Aggregator
	// deviceFirmwareCheck learns every stored and deleted firmware file.
	deviceFirmwareCheck *adapter.FirmwareCheck
	// onPairingChange is told when a pairing request arrives or is
	// decided, beside the WebSocket broadcast: a pending request is a
	// warning, and whoever mirrors the warning list follows it from here.
	onPairingChange func()
	// alarm is the daemon-level alarm service backing the /alarm surface.
	// It may be a nil *alarm.Service (subsystem disabled or failed to
	// start); alarmPanelFrom converts that to a nil interface so the
	// routes stay unmounted rather than dispatching to a nil pointer.
	alarm *alarm.Service
	// security is the Security & Safety domain backing /security. Nil
	// when the persistence tier is unavailable.
	security               *security.Service
	sysStatusBuf           *handlers.SystemStatusBuffer
	visFilter              filter.VisibilitySet
	metricsReg             *metrics.Registry
	uiSchemaAdapter        *adapter.UISchemaAdapter
	linksDomain            *adapter.LinksDomain
	schedulesDomain        *adapter.SchedulesDomain
	centralLinksDomain     *adapter.CentralLinksDomain
	definitionExportDomain *adapter.DefinitionExportDomain
	backupAdapter          *adapter.BackupAdapter
	roomFunctionAdmin      *adapter.RoomFunctionAdminDomain
	cacheResetSvc          handlers.CacheResetService

	auditBuf    *audit.Buffer
	auditRead   handlers.AuditService
	auditRec    audit.Recorder
	restAuth    *handlers.AuthDeps
	configSvc   handlers.ConfigAdminService
	userSvc     handlers.UserAdminService
	passwordSvc handlers.SelfPasswordService
	prefSvc     handlers.UserPreferencesService
	areaSvc     handlers.AreaAdmin
	tokenSvc    handlers.TokenAdminService
	centSvc     handlers.CentralAdminService
	discovery   *handlers.DiscoveryDeps

	translations *ccudata.Translations
	// catalogs is the daemon's own i18n catalogue, backing GET
	// /i18n/entities. The MQTT discovery plane already resolves its entity
	// names from it; this hands the same vocabulary to REST/WS consumers.
	catalogs *i18n.Catalogs

	mqttSup       *mqttSupervisor
	mqttAvailable bool

	restResolve func(http.Handler) http.Handler
	authMw      *auth.Middleware
	wsHandler   http.Handler
	// wsHub is the live WebSocket hub. A credential revocation has to
	// reach the open sockets too, not just the HTTP sessions — see
	// [restMountDeps.credentialRevoker].
	wsHub *ws.Hub

	levels            *hmlog.LevelRegistry
	liveFeed          *hmlog.LiveLog
	captureManager    *diagnostics.Manager
	restStatusMetrics *middleware.StatusMetrics

	visibilityUnIgnoreStore handlers.VisibilityUnIgnoreStore
	visibilityAdapter       *visibilityAdapter

	valuesCacheStore    *sqlitestore.ValuesCacheStore
	recordingOverrides  *measurements.RecordingOverrides
	channelFlagsStore   *sqlitestore.ChannelFlagsStore
	channelFlagsOverlay *channelflags.Overlay
}

// channelFlagsWriterFrom boxes the durable channel-flags store into the
// handler interface, keeping a TRUE nil interface when the app database could
// not be opened.
//
// The route is mounted unconditionally and relies on
// `if store == nil { 503 }` to signal the degraded state. A nil pointer
// assigned straight into the interface field is non-nil there, so the guard
// never fires and the overlay (built unconditionally) cannot substitute for
// it: the handler reaches the store's nil-receiver Set, which reports success
// without writing, and answers 200 while the operator's hide/lock choice is
// lost on the next restart.
func channelFlagsWriterFrom(s *sqlitestore.ChannelFlagsStore) handlers.ChannelFlagsWriter {
	if s == nil {
		return nil
	}
	return s
}

// mdnsHealthComponent is the /health component for the mDNS advertiser.
// Only recorded when discovery.mdns is enabled: an operator who switched
// it off is not missing anything, and a component that reports on a
// disabled feature makes the payload harder to read, not easier.
const mdnsHealthComponent = "discovery.mdns"

// mountRESTServer stands up the REST router + server (and the optional mDNS
// advertiser) when REST is enabled, and returns a teardown that stops the mDNS
// advertiser at daemon exit. When REST is disabled it is a no-op returning a
// no-op teardown.
func mountRESTServer(ctx context.Context, cfg *config.Config, logger *slog.Logger, northBridges *northbridge.Registry, d restMountDeps) (teardown func()) { //nolint:funlen // length is dominated by the flat rest.Deps assembly literal, not control flow
	teardown = func() {}
	if !cfg.North.REST.IsEnabled() {
		return teardown
	}

	var openapiValidator *middleware.OpenAPIValidator
	if cfg.North.REST.OpenAPIValidateEnabled() {
		openapiValidator = buildOpenAPIValidator(cfg, logger) //nolint:contextcheck // NewOpenAPIValidator/Validate uses context.Background() internally; non-owned code
	}
	// Shared live central-config resolver (see ccu_auth_wiring.go): reads the
	// persisted centrals store — the same table a runtime central-adopt
	// writes to — falling back to the boot-time cfg.Centrals snapshot when
	// no store is available. Both the icon proxy and the system-CCU listing
	// need the same by-name lookup, so a single instance is built here.
	centralResolve := newCCUAuthCentralResolver(cfg, d.sqCentrals)
	// Read-only view on live daemon internals: per-interface reliability,
	// the event-bus tap, and the per-central metrics snapshots the
	// diagnostics dump renders.
	introspect := adapter.NewIntrospectAdapter(d.reg)
	// RPC session recorder (XML/JSON-RPC replay capture) — the shared
	// instance built in the composition root and also driven by the WS
	// recording.* commands. A nil dep (tests that mount REST directly) falls
	// back to a fresh instance so this route always has a non-nil recorder.
	// Resume a recording that was running before a restart, then expose it.
	rpcRecorder := d.rpcRecorder
	if rpcRecorder == nil {
		rpcRecorder = adapter.NewRPCRecorderAdapter(d.reg, cfg.DataDir)
	}
	if resumed := rpcRecorder.ResumeFromMarker(ctx); len(resumed) > 0 {
		logger.Info("diagnostics.rpc_recording.resumed", slog.Any("centrals", resumed))
	}
	// One provider snapshots the boot config and serves both the
	// restart-pending banner and the changed-settings overview. The
	// baseline is the *assembled* effective config at boot (not the raw
	// YAML cfg): the overview compares it against the same assembly per
	// request, so YAML-only fields the effective view derives elsewhere
	// (e.g. locale) don't read as spurious changes on a clean start.
	//
	// configSvc is nil whenever the app database could not be opened
	// (missing / read-only data dir, failed migration, migration-lock
	// timeout): openLoomDB logs and returns nil, and boot deliberately
	// continues in the degraded, REST-only mode every neighbouring consumer
	// is guarded for. Dereferencing it here took the whole daemon down on the
	// boot goroutine instead — a nil interface dispatches no method — so the
	// baseline falls back to the raw config, which is what a daemon without a
	// config store has anyway.
	bootBaseline := cfg
	if d.configSvc != nil {
		if eff, err := d.configSvc.Effective(ctx); err == nil && eff != nil && eff.Config != nil {
			bootBaseline = eff.Config
		}
	}
	restartState := newRestartPendingProvider(bootBaseline, d.configSvc)
	// How many CCUs this daemon serves, read live rather than captured:
	// a CCU adopted at runtime widens two shipped surface defaults,
	// because Home Assistant addresses one CCU per config entry and
	// therefore cannot own the config surface of the ones it has no
	// entry for.
	centralCounter := func() int {
		if d.visibilityAdapter == nil {
			return 0
		}
		return len(d.visibilityAdapter.Names())
	}
	// TLS: when cert+key are configured, build a hot-reloading cert
	// provider. A pair that does not load is replaced by a temporary
	// certificate there, so a bad one neither locks the operator out nor
	// turns HTTPS off.
	var tlsReloader *rest.CertReloader
	var tlsCertSvc handlers.TLSCertService
	if cfg.North.REST.TLSEnabled() {
		tlsReloader = rest.NewCertReloader(cfg.North.REST.TLSCertFile, cfg.North.REST.TLSKeyFile, logger)
		tlsCertSvc = tlsReloader
	}
	// One per-IP budget for every credential-verification path: the login
	// POST, and the Basic verification the resolver runs on any route. The
	// resolver has to hold it too, not just the guard in front of the
	// handlers — the password KDF sits inside the resolver, so a throttle
	// that only reads the bucket afterwards never stops the work.
	proxies, err := config.ParseTrustedProxies(cfg.North.REST.Auth.TrustedProxies)
	if err != nil {
		// Validation refuses such a list before it gets here. Without it an
		// attempt counts for the direct peer.
		logger.Warn("rest.trusted_proxies.invalid", slog.String("err", err.Error()))
	}
	loginLimiter := middleware.NewLoginRateLimiter(proxies...)
	pairingSvc := buildPairingService(cfg, d.sqTokens, d.auditRec, tlsReloader, d.wsHub, d.warningsSvc, d.onPairingChange, logger)
	if d.authMw != nil {
		d.authMw.BasicThrottle = loginLimiter
	}
	// Probe and client pairing for adding a system, shared by the admin
	// routes and the first-run wizard. The box's administrator sees this
	// daemon under its mDNS instance name.
	onboarding := adapter.NewLiteOnboarding(cfg.North.Discovery.MDNS.ResolveInstanceName(), d.catalogs, cfg.Locale, logger)
	// One reloader, two callers: the admin endpoint an operator can hit
	// directly, and the config-section save below.
	mqttReload := newMQTTReloadAdapter(d.mqttSup, d.reload, cfg, logger)
	// The trust values the two passthrough resolvers are built from, read
	// again here for the login-path capabilities; quiet, because the
	// resolver wiring already logged their posture.
	quiet := slog.New(slog.DiscardHandler)
	occuliteTrust := buildOcculiteSSOTrust(cfg, quiet)
	ingressTrust := buildIngressTrust(cfg, quiet)

	deps := rest.Deps{
		Logger:                  logger,
		StartedAt:               time.Now(),
		Health:                  d.healthAdapter,
		Config:                  d.configAdapter,
		Devices:                 d.devicesAdapter,
		Projection:              newDeviceProjector(d.devicesAdapter, d.reg, d.matter.projection, d.measurementsProjection, d.discoveryProjection, d.rawProjection, handlers.NewDataPointListingPlane(d.visFilter)),
		DeviceAdmin:             d.deviceAdminDomain,
		DeviceReplacer:          d.deviceAdminDomain,
		FirmwareRefresher:       firmwareRefresherFrom(d.firmwareRefresher),
		DeviceInstallMode:       d.deviceAdminDomain,
		InstallModeSearch:       d.deviceAdminDomain,
		DeviceCommunicationTest: d.deviceAdminDomain,
		DeviceTeam:              d.deviceAdminDomain,
		DeviceIcons:             newDeviceIconProxy(d.reg, centralResolve),
		RefreshDevices:          d.devicesAdapter,
		Reloader:                d.deviceReloader,
		DPWriter:                d.dpWriterAdapter,
		CustomDPWriter:          d.customDPDispatcher,
		Paramsets:               d.paramsetsDomain,
		ParamsetApply:           paramsetApplyServiceOrNil(d.paramsetApplyDomain),
		ConfigRepair:            d.configRepairDomain,
		RSSIMatrix:              d.rssiMatrixDomain,
		ConfigExport:            adapter.NewConfigExportDomain(d.reg, d.paramsetsDomain),
		ConfigChannelMeta:       d.devicesAdapter,
		ParameterDeterminer:     d.parameterDeterminer,
		Hub:                     d.hubAdapter,
		Taxonomy:                registryTaxonomy{reg: d.reg},
		WebhookInboundEnabled:   cfg.North.Webhook.Inbound.Enabled,
		WebhookInboundToken:     cfg.North.Webhook.Inbound.Token,
		SysvarRefresh:           adapter.NewSysvarFetchAdapter(d.reg),
		Interfaces:              d.ifaceAdapter,
		Incidents:               d.incidents,
		Diagnoses:               d.reg,
		DiagnosticReports:       diagnosticReportsFrom(d.reports),
		IncidentsAdmin:          incidentsClearerFrom(d.incidents),
		Alarm:                   alarmPanelFrom(d.alarm),
		Security:                securityDomainFrom(d.security),
		AlarmCodes:              alarmCodeAdminFrom(d.alarm),
		SystemStatus:            d.sysStatusBuf,
		Labels:                  adapter.NewParameterLabelAdapter(d.translations, cfg.Locale),
		EntityNames:             entityNameCatalogueFrom(d.catalogs),
		DataPointVis:            d.visFilter,
		Metrics:                 d.metricsReg,
		UISchema:                d.uiSchemaAdapter,
		Links:                   d.linksDomain,
		Schedules:               d.schedulesDomain,
		CentralLinks:            d.centralLinksDomain,
		DefinitionExport:        d.definitionExportDomain,
		Audit:                   d.auditRead,
		Auth:                    d.restAuth,
		ConfigAdmin:             d.configSvc,
		CentralCounter:          centralCounter,
		// Where a browser can reach this daemon's Config UI, for clients
		// that want to link a person there. Same source and same
		// restart-required reasoning as the config.cgi hint file written
		// in daemon.go, so the two can never name different addresses.
		ConfigUIURL:       cfg.North.REST.ConfigUIURL(),
		Deployment:        deploymentInfo(deploymentKind()),
		InstanceID:        d.instanceID,
		RestartPending:    restartState,
		ConfigChanges:     restartState,
		UserAdmin:         d.userSvc,
		SelfPassword:      d.passwordSvc,
		SessionRevoker:    d.credentialRevoker(),
		TokenPurger:       d.tokenPurger,
		TokenSockets:      d.tokenSocketRevoker(),
		CredentialWatch:   d.credentialWatch(),
		Preferences:       d.prefSvc,
		Areas:             d.areaSvc,
		RoomFunctionAdmin: d.roomFunctionAdmin,
		TaxonomyAdmin:     adapter.NewTaxonomyAdmin(d.reg).SetAuditRecorder(d.auditRec),
		TLSCert:           tlsCertSvc,
		TokenAdmin:        d.tokenSvc,
		CentralAdmin:      d.centSvc,
		Discovery:         d.discovery,
		MQTTReload:        mqttReload,
		// Same reloader the admin endpoint drives, reached from the config
		// save instead: a section the operator edits in the SPA never
		// produces a file-watcher event, so without this the only way to
		// make a north.mqtt edit real was to restart or to know about
		// POST /admin/mqtt/reload.
		SectionApplier:  newSectionApplier(mqttReload, matterLabelSection{deps: d.reload, logger: logger}, logger),
		OIDC:            buildOIDCRest(cfg, logger, d.restAuth), //nolint:contextcheck // test callers outside owned set prevent ctx signature; discovery uses its own timeout
		SPAHandler:      ui.SPAHandler(),
		EditorComponent: editorComponent(logger),
		Bootstrap:       d.bootstrap,
		Setup: &handlers.SetupService{
			Users: d.sqUsers,
			// The live-adopt decorator, not the raw store: the wizard's CCU
			// must come up immediately, exactly as an admin-created one does.
			Centrals:        d.centSvc,
			Sections:        d.sqSections,
			Required:        d.noUsers,
			FirstRunAllowed: cfg.Bootstrap.FirstRunSetupAllowed,
			Onboarding:      onboarding,
			Audit:           d.auditRec,
		},
		Onboarding:      onboarding,
		LoginRateLimit:  loginLimiter,
		Backup:          d.backupAdapter,
		BackupUpload:    d.backupAdapter,
		PreUpdateBackup: d.backupAdapter,
		CacheReset:      d.cacheResetSvc,
		EditSessions:    d.editSessions,
		WSHandler:       d.wsHandler,
		SBOM:            sbom.Embedded{},
		Warnings:        d.warningsSvc,
		Pairing:         pairingSvc,
		AuthResolve:     d.restResolve,
		AuthRequire:     d.authMw.Require,
		RequireOperator: func(next http.Handler) http.Handler {
			return d.authMw.RequireRole(auth.RoleOperator, next)
		},
		RequireAdmin: func(next http.Handler) http.Handler {
			return d.authMw.RequireRole(auth.RoleAdmin, next)
		},
		SystemCCU:           newSystemCCUAdapter(d.reg, centralResolve),
		CCUReboot:           d.ccuMaintenanceDomain,
		CCUPosition:         d.ccuMaintenanceDomain,
		CCUHostActions:      d.ccuMaintenanceDomain,
		FirmwareDownload:    d.ccuMaintenanceDomain,
		DeviceFirmwareFiles: adapter.NewFirmwareFilesDomain(d.reg, d.auditRec, d.deviceFirmwareCheck),
		AddonUpdate:         addonUpdateServiceFrom(d.addonUpdater),
		Groups:              newGroupsAdapter(d.groupsDomain),
		GroupsWriter:        newGroupsAdapter(d.groupsDomain),
		RateLimit:           buildRateLimitConfig(cfg),
		Capabilities: runtimeCapabilityDetector{
			mqtt:              d.mqttAvailable,
			matter:            cfg.North.Matter.Enabled,
			oidc:              cfg.North.REST.Auth.OIDC.Enabled && cfg.North.REST.Auth.OIDC.Issuer != "",
			ccuAuth:           ccuAuthEnabled(cfg.North.REST.Auth.CCU),
			supervisedRestart: detectSupervisedRestart(),
			mcp:               cfg.North.MCP.Enabled,
			mcpWrite:          cfg.North.MCP.AllowWrites,
			// Mirrors the Deps.Alarm mount condition above: the token
			// tracks whether the /alarm routes exist, not whether the
			// engine is armed/healthy.
			alarm: d.alarm != nil,
			// Mirrors the condition that mounts /measurements/recording:
			// the overlay exists and forwarding is switched on.
			measurements: d.recordingOverrides != nil && cfg.North.Measurements.IsEnabled(),
			// Each of the four below mirrors the condition that mounts the
			// surface it names, read from the same value the mount reads —
			// not from a second source that could drift away from it.
			mqttRaw:          cfg.North.MQTT.Enabled && cfg.North.MQTT.RawEnabled,
			webhookInbound:   cfg.North.Webhook.Inbound.Enabled,
			adminPersistence: d.sqUsers != nil,
			// addonSelfUpdate mirrors wireAddonUpdate's capability gate
			// (add-on build + firmware installer present) — d.addonUpdater
			// is only non-nil when that check passed.
			addonSelfUpdate: d.addonUpdater != nil,
			// The login paths: the config gates the resolver chain reads, and
			// the passthroughs' own activity conditions on the trust values the
			// chain was built from.
			basicAuth:     cfg.North.REST.Auth.BasicAuthEnabled(),
			bearerAuth:    cfg.North.REST.Auth.BearerAuthEnabled(),
			pairing:       cfg.North.REST.Auth.Pairing.IsEnabled(),
			occuliteToken: occuliteTrust.AcceptsTokens(),
			occuliteSSO:   occuliteTrust.Active(),
			haIngress:     ingressTrust.Active(),
		},
		CORS:       buildCORS(cfg),
		Idempotent: true,
		// When the daemon hosts exactly one central, capture its
		// name in the REST request scope so every slog record
		// carries `central_name` automatically. Multi-central
		// setups leave the field empty and rely on per-handler
		// SetCentralName resolution.
		CentralName:      singleCentralName(d.reg),
		OpenAPIValidator: openapiValidator,
		// The node page family's API (go-fabric-ui): the options
		// wireMatterRuntime built over the node facade and loom's exposure
		// provider. The zero value (bridge disabled) mounts the family as
		// disabled — GET /node/status answers enabled false.
		NodeUI: d.matter.nodeUI,
		IsAdmin: func(r *http.Request) bool {
			id, ok := auth.IdentityFrom(r.Context())
			return ok && id.HasRole(auth.RoleAdmin)
		},
		NodeAllowedHosts:    nodeAllowedHosts(cfg, os.Hostname),
		NodeAllowHost:       nodeAllowHost(cfg, deploymentKind()),
		MatterAuditRecorder: d.auditRec,
		// Visibility / un-ignore surface — notes/concepts/ui/unignore-concept.md.
		VisibilityUnIgnoreStore:     d.visibilityUnIgnoreStore,
		VisibilityCentralLister:     d.visibilityAdapter,
		VisibilityCandidateProvider: d.visibilityAdapter,
		VisibilityRegistryLoader:    d.visibilityAdapter,
		// Diagnostics surface wiring (ADR 0017).
		LogLevels: d.levels,
		// HealthExtras goes through the multi-tracker adapter
		// (daemon-global + every per-central tracker) so the
		// diagnostics dump sees all client details, gauges, and
		// per-central scores regardless of which tracker the
		// producer wrote into.
		HealthExtras:    d.healthAdapter,
		Capture:         d.captureManager,
		LogFeed:         d.liveFeed,
		LogDefaultLevel: d.levels,
		RPCRecorder:     rpcRecorder,
		Introspect:      introspect,
		RSSIInfo:        adapter.NewRSSIInfoDomain(d.reg),
		AuditRecorder:   d.auditRec,
		StatusMetrics:   d.restStatusMetrics,
		// Which CCUs the dump scores, read live rather than captured:
		// the router is mounted once, so a snapshot of the registry
		// taken here would keep scoring the boot-time set forever — a
		// CCU adopted at runtime would never appear in a support dump
		// and a removed one would never leave it.
		KnownCentrals: d.reg.Names,
		HealthGauges:  d.healthAdapter.Gauges,
		// The per-CCU aggregators the boot wiring stands up leave the
		// daemon here — the diagnostics dump is their only reader.
		CentralMetrics: introspect.MetricsSnapshots,
		StartupCapture: handlers.NewStartupCaptureFileService(cfg.DataDir),
		// Mount /system/restart only when a supervisor will
		// bring the daemon back up. On bare-metal dev runs the
		// endpoint stays unmounted (404), so the SPA's button
		// — which we also disable client-side via the
		// `system.restart.supervised.v1` capability — fails closed.
		EnableRestartEndpoint: detectSupervisedRestart(),
		ValuesCache:           newValuesCacheHandlerAdapter(d.valuesCacheStore),
		RecordingOverrides:    newRecordingOverrideAdapter(d.recordingOverrides, cfg.North.Measurements.IsEnabled()),
		ChannelFlags:          channelFlagsWriterFrom(d.channelFlagsStore),
		ChannelFlagsOverlay:   d.channelFlagsOverlay,
		DeviceLookup:          newDeviceLookupAdapter(d.reg),
		DeviceCentrals:        deviceCentralsOf(d.reg),
		WiringManifest:        d.reg.Manifest(),
		CSRFEnabled:           cfg.North.REST.CSRFIsEnabled(),
		CSRFSecure:            cookiesSecure(cfg),
	}
	// Fail fast if the composition root ever stops wiring the auth chain:
	// the router's role shims fall through to an open pass-through when
	// AuthRequire is nil, which must never happen in a served build.
	if err := deps.AssertAuthWired(); err != nil {
		logger.Error("rest.auth_not_wired — refusing to serve", slog.String("err", err.Error()))
		return func() {}
	}
	// go-fabric-ui's node event streams (GET /node/stream) end when their
	// client leaves, their node goes away, a write fails, or this channel
	// closes; closing it as the server
	// begins its shutdown ends them and removes their node observers, so a
	// connected stream does not hold the graceful shutdown until its
	// deadline.
	nodeStreamsDone := make(chan struct{})
	deps.NodeUI.Done = nodeStreamsDone
	router := rest.NewRouter(deps)
	var topHandler http.Handler = router
	if cfg.North.MCP.Enabled {
		topHandler = mountMCP(cfg, d, router, loginLimiter, logger)
	}
	restServer := rest.NewServer(cfg.North.REST.Listen, topHandler, logger)
	restServer.RegisterOnShutdown(sync.OnceFunc(func() { close(nodeStreamsDone) }))
	if tlsReloader != nil {
		restServer.EnableTLS(tlsReloader)
		if ingressTrust.Active() {
			restServer.ServePlainTo(ingressTrust.TrustedCIDR)
		}
	}
	// The REST/HTTP surface is a PhaseLate bridge.Service: it starts last
	// (after the router — incl. the MCP mount — is assembled) and, being
	// registered after the webhook, stops first in the reverse-order StopAll.
	// See ADR 0047.
	northBridges.Register(rest.NewService(restServer, logger))

	// A failed advertiser is recorded on /health: its only other symptom is
	// that clients no longer discover this daemon.
	if cfg.North.Discovery.MDNS.IsEnabled() {
		recordMDNS := func(healthy bool, note string) {
			if d.healthTracker != nil {
				d.healthTracker.Record(mdnsHealthComponent, health.Sample{Healthy: healthy, Note: note})
			}
		}
		self := mdnsSelf{kind: deploymentKind(), tls: tlsReloader != nil, loginPaths: handlers.LoginPaths(deps.Capabilities), instanceID: d.instanceID}
		var (
			adv discoverymdns.Advertiser
			err error
		)
		loopbackOnly := listenIsLoopbackOnly(cfg.North.REST.Listen)
		if !loopbackOnly {
			adv, err = startMDNSAdvertiser(ctx, cfg, self, d.reg, logger)
		}
		switch {
		case loopbackOnly:
			// Nobody on the network can reach a loopback listener, so an
			// announcement would only send clients to an address that
			// refuses them — or, for a client that follows a CCU serial,
			// away from the daemon that does serve it.
			logger.Info("discovery.mdns.skipped", slog.String("reason", "rest listener bound to loopback only"),
				slog.String("listen", cfg.North.REST.Listen))
			recordMDNS(true, "not announced: the REST listener is bound to loopback only")
		case err != nil:
			logger.Warn("discovery.mdns.start_failed", slog.String("err", err.Error()))
			recordMDNS(false, "advertiser start failed: "+err.Error())
		case adv == nil:
			// startMDNSAdvertiser returns (nil, nil) when the listen
			// address carries no usable port. Recorded rather than
			// skipped: from the operator's side this is indistinguishable
			// from a working advertiser — mDNS is on, nothing is
			// announced, and without this the daemon says nothing at all.
			recordMDNS(false, "no usable listen port to advertise")
		default:
			recordMDNS(true, "")
			// Re-announce the TXT bundle when serials resolve or the
			// central set changes (ADR 0058) — the hub-ready pipeline
			// invokes this slot.
			refresh := func() {
				if err := adv.UpdateTXT(mdnsTXT(cfg, self, len(d.reg.Names()), mdnsCCUIdentities(d.reg))); err != nil {
					logger.Debug("discovery.mdns.txt_refresh_failed", slog.String("err", err.Error()))
				}
			}
			d.reload.SetMDNSTXTRefresh(refresh)
			teardown = func() {
				d.reload.SetMDNSTXTRefresh(nil)
				if err := adv.Stop(); err != nil {
					logger.Warn("discovery.mdns.stop_failed", slog.String("err", err.Error()))
				}
			}
		}
	}
	return teardown
}

// incidentsClearerFrom narrows the wired IncidentsReader down to the
// optional handlers.IncidentsClearer surface DELETE /incidents needs.
// *adapter.IncidentsStoreReader (the concrete type behind d.incidents)
// implements both, so REST's bulk clear empties the store REST and MCP
// read; a reader that only satisfies IncidentsReader (e.g. a future
// non-SQLite-backed implementation) simply leaves the route unmounted
// (nil → 404).
func incidentsClearerFrom(r handlers.IncidentsReader) handlers.IncidentsClearer {
	c, _ := r.(handlers.IncidentsClearer)
	return c
}

// firmwareRefresherFrom converts the concrete FirmwareDomain into the
// handler port, returning a genuinely nil interface for a nil pointer so
// the router leaves the refresh route unmounted (a non-nil interface
// wrapping a nil pointer would dispatch and panic).
func firmwareRefresherFrom(d *adapter.FirmwareDomain) handlers.FirmwareRefresher {
	if d == nil {
		return nil
	}
	return d
}

// paramsetApplyServiceOrNil converts the concrete multi-apply domain into
// the shared service port, returning a genuinely nil interface for a nil
// pointer so the apply routes answer 503 instead of dispatching into a
// non-nil interface that wraps a nil pointer and panics.
func paramsetApplyServiceOrNil(d *adapter.ParamsetApplyDomain) interfaces.ParamsetApplyService {
	if d == nil {
		return nil
	}
	return d
}

// alarmPanelFrom converts the concrete alarm service into the handler
// facade, returning a genuinely nil interface when the service is a nil
// pointer so the router leaves the /alarm routes unmounted (a non-nil
// interface wrapping a nil pointer would dispatch and panic).
func alarmPanelFrom(s *alarm.Service) handlers.AlarmPanel {
	if s == nil {
		return nil
	}
	return s
}

// entityNameCatalogueFrom converts *i18n.Catalogs into the handler port,
// mapping a nil pointer to a genuinely nil interface so the handler's
// nil check fires instead of a typed-nil method call.
func entityNameCatalogueFrom(c *i18n.Catalogs) handlers.EntityNameCatalogue {
	if c == nil {
		return nil
	}
	return c
}

// securityDomainFrom converts *security.Service into the handler
// facade, mapping a nil pointer to a genuinely nil interface so the
// router leaves /security unmounted rather than dispatching into a nil
// receiver.
func securityDomainFrom(s *security.Service) handlers.SecurityDomain {
	if s == nil {
		return nil
	}
	return s
}

// addonUpdateServiceFrom converts *addonupdate.Updater into
// handlers.AddonUpdateService, mapping a nil pointer to a genuinely
// nil interface. Without this a nil *Updater assigned directly to the
// interface field would produce a non-nil interface wrapping a nil
// pointer — GetAddonUpdate's `if svc == nil` guard would then miss it
// and Status() would panic on the nil receiver.
func addonUpdateServiceFrom(u *addonupdate.Updater) handlers.AddonUpdateService {
	if u == nil {
		return nil
	}
	return u
}

// alarmCodeAdminFrom converts the alarm service into the /alarm/codes CRUD
// facade: a store-backed adapter that maps the wire DTOs onto the
// argon2id-hashed alarm-code store (notes/concepts/alarm-concept.md §11). A nil
// service or store yields a genuinely nil interface: without a store the codes
// routes serve 503, without the service they are not mounted.
func alarmCodeAdminFrom(s *alarm.Service) handlers.AlarmCodeAdmin {
	if s == nil || s.Stores() == nil || s.Stores().Codes == nil {
		return nil
	}
	return handlers.NewAlarmCodeStoreAdmin(s.Stores().Codes).OnChange(s.NotifyCodesChanged)
}

// credentialRevoker resolves the revoker the credential-change handlers
// (user update, user delete, self-service password change) call. It is the
// session store plus the WebSocket teardown: a socket captures its identity
// at the upgrade and gates every later command on that snapshot, so a role
// change or an account deletion that stops at the session map leaves the
// old role live on the command plane until the client happens to reconnect.
func (d restMountDeps) credentialRevoker() handlers.SessionRevoker {
	if d.sessions == nil {
		return nil
	}
	return ws.RevokeWithSockets(d.sessions, d.wsHub)
}

// credentialWatch resolves what ends the log tail and the event-bus tap with
// the credential they were opened with: the hub [restMountDeps.credentialRevoker]
// and [restMountDeps.tokenSocketRevoker] already tell about every revocation.
func (d restMountDeps) credentialWatch() rest.CredentialWatch {
	if d.wsHub == nil {
		return nil
	}
	return d.wsHub
}

// tokenSocketRevoker resolves the teardown DELETE
// /auth/tokens/v2/{fingerprint} runs after the token row is gone. REST
// re-resolves the credential per request and refuses immediately; a socket
// resolved it once at the upgrade, so without this the revoked token keeps
// dispatching commands under its connect-time role. A nil hub yields a
// genuinely nil interface so the handler skips the hook instead of calling
// through a nil pointer.
func (d restMountDeps) tokenSocketRevoker() handlers.TokenSocketRevoker {
	if d.wsHub == nil {
		return nil
	}
	return d.wsHub
}

// mountMCP wraps the REST router so the configured MCP path serves the
// Streamable-HTTP MCP handler behind the same auth chain as REST, while
// every other path falls through to the REST router. The MCP server is
// read-only unless North.MCP.AllowWrites is also set. See ADR 0025.
//
// The mount sits on a bare http.ServeMux ahead of the chi router (below),
// so it inherits none of rest.NewRouter's r.Use(...) chain — in
// particular auth.GuardBasicAuth and middleware.RateLimit, which exist
// precisely to throttle credential-guessing and abusive request volume on
// every credential-accepting path, not only the login endpoint. Without
// wrapping them here explicitly, an unauthenticated caller could probe
// Basic-auth credentials against the MCP path at whatever rate the CPU
// allows, with none of the per-IP throttling every other route enforces.
// loginLimiter is the SAME instance the REST router's Deps.LoginRateLimit
// wires, so the brute-force budget is genuinely shared across both
// surfaces rather than each getting its own independent allowance.
func mountMCP(cfg *config.Config, d restMountDeps, router http.Handler, loginLimiter *middleware.LoginRateLimiter, logger *slog.Logger) http.Handler {
	// http.ServeMux answers a malformed pattern with a panic while
	// registering it, and the value reaching us here has been persisted, so
	// a panic would repeat on every subsequent boot with the SPA that could
	// correct it never coming up. Refuse the mount and keep REST serving:
	// the operator loses the MCP surface and keeps the daemon.
	if err := cfg.North.MCP.ValidateMountPath(); err != nil {
		logger.Error("north.mcp.mount.rejected",
			slog.String("path", cfg.North.MCP.MountPath()),
			slog.String("err", err.Error()),
			slog.String("effect", "MCP is not served this run; REST is unaffected"))
		return router
	}
	// The MCP tool set is a projection of the same domain REST serves, so it
	// carries the same role requirement. With AllowWrites the set includes
	// set_datapoint and the alarm arm / disarm / silence controls, which REST
	// mounts With(op) — gating only on Require would let a viewer token drive
	// the entire write surface, since the mcp package deliberately holds no
	// privilege path of its own and trusts whatever this mount wraps it in.
	// Read-only is the default posture and is legitimately viewer-level.
	mcpRole := auth.RoleViewer
	if cfg.North.MCP.AllowWrites {
		mcpRole = auth.RoleOperator
	}
	// Resolve must wrap the role gate: the gate only checks the identity the
	// resolve chain put into the context — without it every request,
	// credentialed or not, is rejected with 401 (the MCP mount sits
	// outside the REST router's own middleware stack).
	mcpInner := d.authMw.RequireRole(mcpRole, mcp.Handler(mcp.Deps{
		Centrals:      d.reg,
		Devices:       d.devicesAdapter,
		Projection:    newDeviceProjector(d.devicesAdapter, d.reg, d.matter.projection, d.measurementsProjection, d.discoveryProjection, d.rawProjection, handlers.NewDataPointListingPlane(d.visFilter)),
		Writer:        d.dpWriterAdapter,
		Paramsets:     d.paramsetsDomain,
		ParamsetApply: paramsetApplyServiceOrNil(d.paramsetApplyDomain),
		ConfigRepair:  d.configRepairDomain,
		ConfigCache:   d.deviceAdminDomain,
		RSSIMatrix:    d.rssiMatrixDomain,
		RFInterface:   d.deviceAdminDomain,
		Health:        d.healthAdapter,
		Hubs:          d.reg,
		Features:      d.reg,
		Taxonomy:      registryTaxonomy{reg: d.reg},
		ChannelTypes:  adapter.NewParameterLabelAdapter(d.translations, cfg.Locale),
		Audit:         d.auditRec,
		Incidents:     d.incidents,
		Diagnoses:     d.reg,
		Warnings:      d.warningsSvc,
		Alarm:         mcpAlarmSeam(d),
		AlarmControl:  mcpAlarmControlSeam(d),
		Security:      mcpSecuritySeam(d),
		// The shared edit-lock registry REST and WS gate MASTER/LINK writes
		// on, so an assistant's write_paramset obeys the same lock a human
		// editor's open session holds.
		EditLocks:   d.editSessions,
		AllowWrites: cfg.North.MCP.AllowWrites,
		Version:     build.Version,
		// The three read-only status seams REST already serves. They are
		// wired from the same fields the REST mount above uses, so an
		// assistant answering "is the bridge paired", "when was the last
		// backup" or "is an update pending" reads exactly what the operator
		// sees in the UI rather than a second, drifting projection.
		Matter: d.matter.status,
		// The node's diagnostic reports, through the source the node routes
		// serve (fabricui.NodeReports), so both surfaces answer alike.
		MatterDiagnostics: d.matter.diagnostics,
		// The CCU diagnostic reports, through the service the REST
		// routes serve.
		DiagnosticReports: mcpDiagnosticReportsFrom(d.reports),
		Backups:           d.backupAdapter,
		AddonUpdate:       addonUpdateServiceFrom(d.addonUpdater),
		// The fleet read seams, built from the same daemon values the REST
		// router receives. Only the read half of each facade is handed over:
		// reconnect, un-ignore writes and schedule writes stay out.
		Groups:     newGroupsAdapter(d.groupsDomain),
		Areas:      d.areaSvc,
		Interfaces: d.ifaceAdapter,
		Visibility: d.visibilityUnIgnoreStore,
		Links:      d.linksDomain,
		Schedules:  d.schedulesDomain,
	}))
	mcpInner = refuseCrossSite(mcpInner)
	// Rebuild the same two request-volume guards rest.NewRouter mounts —
	// see the doc comment above for why the MCP path needs its own copy.
	// Order mirrors the router: RateLimit closest to the handler,
	// GuardBasicAuth outside it, behind Resolve and the login record.
	if rl := buildRateLimitConfig(cfg); rl != nil {
		mcpInner = middleware.RateLimit(*rl)(mcpInner)
	}
	if loginLimiter != nil {
		mcpInner = auth.GuardBasicAuth(loginLimiter)(mcpInner)
	}
	// The router's own login record does not see this path either. The log is
	// the router's, so one visit over both is one login.
	if d.restAuth != nil && d.restAuth.Logins != nil {
		mcpInner = middleware.AuditVisits(d.restAuth.Logins)(mcpInner)
	}
	mcpHandler := d.restResolve(mcpInner)
	path := cfg.North.MCP.MountPath()
	mux := http.NewServeMux()
	mux.Handle(path, mcpHandler)
	mux.Handle(path+"/", mcpHandler)
	mux.Handle("/", router)
	logger.Info("north.mcp.enabled",
		slog.String("path", path),
		slog.Bool("allow_writes", cfg.North.MCP.AllowWrites))
	return mux
}

// appDBServices constructs the main-app-DB-backed REST services
// (per-user preferences, areas). Both return nil when persistence is
// disabled so their routes drop.
func appDBServices(auditDB *sql.DB) (handlers.UserPreferencesService, handlers.AreaAdmin) {
	if auditDB == nil {
		return nil, nil
	}
	// *sqlitestore.AreaStore satisfies handlers.AreaAdmin directly — no
	// adapter needed.
	return sqlitestore.NewUserPreferencesStore(auditDB),
		sqlitestore.NewAreaStore(auditDB)
}

// --- MCP alarm / security seams ---------------------------------------

// mcpAlarmSeam projects the alarm service onto the MCP read port. A nil
// service (subsystem disabled) yields a nil port, which leaves the
// alarm tools unregistered rather than advertising tools that answer
// "not configured" to every call.
func mcpAlarmSeam(d restMountDeps) mcp.AlarmReader {
	if d.alarm == nil {
		return nil
	}
	return &mcpAlarmAdapter{svc: d.alarm}
}

// mcpAlarmControlSeam projects the write half. It is only consulted
// when AllowWrites is set; the nil-service rule is the same.
func mcpAlarmControlSeam(d restMountDeps) mcp.AlarmController {
	if d.alarm == nil {
		return nil
	}
	return &mcpAlarmAdapter{svc: d.alarm}
}

// mcpSecuritySeam projects the Security & Safety domain.
func mcpSecuritySeam(d restMountDeps) mcp.SecurityReader {
	if d.security == nil {
		return nil
	}
	return d.security
}

// mcpAlarmAdapter satisfies both MCP alarm ports over the engine.
type mcpAlarmAdapter struct{ svc *alarm.Service }

func (a *mcpAlarmAdapter) Zones() []engine.ZoneSnapshot { return a.svc.Engine().Zones() }

func (a *mcpAlarmAdapter) TriggeredMotionSensors(zoneID string) []engine.TriggeredMotionSensor {
	return a.svc.Engine().TriggeredMotionSensors(zoneID)
}

// alarmSourceMCP tags the journal and audit trail so an operator can
// tell an assistant-driven arm from one a person performed. It
// deliberately does not carry the `-operator` suffix that marks the
// REST session as a break-glass surface: an assistant must not bypass
// a required code.
const alarmSourceMCP = "mcp"

func (a *mcpAlarmAdapter) Arm(ctx context.Context, zoneID string, mode hmenum.AlarmMode) error {
	_, err := a.svc.Engine().Arm(ctx, zoneID, engine.ArmRequest{
		Mode:   mode,
		Source: alarmSourceMCP,
	})
	return err
}

func (a *mcpAlarmAdapter) Disarm(ctx context.Context, zoneID string) error {
	return a.svc.Engine().Disarm(ctx, zoneID, "", alarmSourceMCP)
}

func (a *mcpAlarmAdapter) ResetMotion(ctx context.Context, zoneID string) (reset, failed int) {
	res := a.svc.Engine().ResetTriggeredMotion(ctx, zoneID, "", alarmSourceMCP)
	return res.Reset, res.Failed
}

// editorComponent loads the device editor's web-component bundle from the
// embedded SPA. A build without it (a development binary whose SPA was not
// compiled) serves no manifest; the interface stays nil so the handler
// sees the absence instead of a nil pointer inside a non-nil interface.
func editorComponent(logger *slog.Logger) handlers.EditorComponentSource {
	comp, err := ui.LoadEditorComponent()
	if err != nil {
		if !errors.Is(err, ui.ErrEditorComponentNotBuilt) {
			logger.Error("ui.editor_component.unreadable", slog.String("err", err.Error()))
		}
		return nil
	}
	return comp
}

// diagnosticReportsFrom is svc as the REST surface: nil when there is no
// service, so the routes stay unmounted rather than holding a typed nil.
func diagnosticReportsFrom(svc *diagnosis.Reports) handlers.DiagnosticReportsService {
	if svc == nil {
		return nil
	}
	return svc
}

// mcpDiagnosticReportsFrom is svc as the MCP surface; nil leaves the tools
// unregistered.
func mcpDiagnosticReportsFrom(svc *diagnosis.Reports) mcp.DiagnosticReports {
	if svc == nil {
		return nil
	}
	return svc
}

// refuseCrossSite answers 403 to a request a browser sends for a page of
// another site, unless an API token signed it in: a browser attaches no token
// by itself. The MCP mount needs it, as it lies outside the router and its
// CSRF check.
func refuseCrossSite(next http.Handler) http.Handler {
	guarded := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if nodeTokenAuthenticated(r) {
			next.ServeHTTP(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}
