// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/channelflags"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	"github.com/SukramJ/openccu-loom/internal/north/filter"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// Deps bundles every collaborator the REST router needs.
//
// Nil-field semantics — three distinct behaviours depending on the field:
//
//  1. Nil → route not mounted (HTTP 404 from the chi.NotFound handler).
//     The route is entirely absent from the mux tree, so clients get a
//     clean 404 rather than a method-specific error. Examples:
//     Devices (omits the device reads), Links (omits /devices/{addr}/links),
//     Backup (omits all /backups routes).
//
//  2. Nil → 503 service_unready. The route IS mounted but the handler
//     inspects the field internally and writes a 503 Problem+JSON body.
//     Used where the OpenAPI spec documents the endpoint as always-present
//     but optionally wired. Examples: NodeUI.Node (every node route but
//     GET /node/status, which answers 200 with `enabled: false`),
//     ConfigExport (GET and POST /config/export|import),
//     ChannelFlags (PUT .../channels/{no}/flags).
//
//  3. Nil → silent no-op / fallback. The field modifies cross-cutting
//     behaviour rather than gating a route. A nil value activates a safe
//     default so existing callers keep working. Examples:
//     DataPointVis (nil means "expose everything"),
//     ConfigChannelMeta (nil causes the export handler to omit model/channel_type),
//     MatterAuditRecorder (nil silently skips the audit append).
type Deps struct {
	Logger    *slog.Logger
	StartedAt time.Time
	Health    handlers.HealthReader
	Config    handlers.ConfigReader
	// SBOM hands out the build-time software bill of materials
	// (internal/sbom). The route mounts regardless; a nil source or a
	// build without an embedded archive answers 404, which the Licenses
	// page reports as "this build carries no SBOM".
	SBOM handlers.SBOMSource
	// Warnings backs the operator warning list (GET /warnings) and its
	// per-user silences. Nil serves an empty list and refuses silences
	// with 503.
	Warnings handlers.WarningsPort
	// Pairing backs the client token pairing (ADR 0076): three
	// unauthenticated protocol routes for the asking client, and the
	// admin card's list/approve/reject. Nil answers the protocol routes
	// with pairing_off and the card with an empty list.
	Pairing     handlers.PairingService
	Devices     handlers.DeviceIndex
	DeviceAdmin handlers.DeviceAdmin
	// Projection answers GET /devices/{addr}/projection. Nil leaves the
	// route unmounted.
	Projection handlers.DeviceProjector
	// Onboarding backs the probe and client-pairing routes under
	// /centrals and /setup. Nil leaves them unmounted.
	Onboarding handlers.CentralOnboarding
	// Taxonomy backs GET /taxonomy: every central's enum trees.
	Taxonomy handlers.TaxonomySource
	// DeviceReplacer backs the guided device-replace workflow
	// (GET /devices/{addr}/replace-candidates + POST
	// /devices/{addr}/replace). Nil leaves those routes unmounted.
	DeviceReplacer handlers.DeviceReplacePort
	// FirmwareRefresher backs POST /devices/firmware/refresh (force
	// re-read of per-device firmware data from every CCU). Nil leaves
	// the route unmounted.
	FirmwareRefresher handlers.FirmwareRefresher
	// DeviceInstallMode opens a targeted (per-device / serial) pairing
	// window at POST /devices/{addr}/install-mode. Nil disables the route.
	DeviceInstallMode handlers.DeviceInstallModePort
	// InstallModeSearch triggers a wired-bus device scan at POST
	// /install-mode/search. Nil serves the route as 503.
	InstallModeSearch handlers.DeviceSearchPort
	// DeviceCommunicationTest runs the per-device communication test at
	// POST /devices/{addr}/test. Nil leaves the route unmounted.
	DeviceCommunicationTest handlers.DeviceCommunicationTestPort
	// DeviceTeam backs channel team assignment
	// (GET .../channels/{no}/team-candidates + PUT .../channels/{no}/team).
	// Nil leaves those routes unmounted.
	DeviceTeam handlers.DeviceTeamPort
	// DeviceIcons proxies device-type icon images from the CCU for the
	// device list. Optional — nil answers 404 (SPA uses a glyph).
	DeviceIcons handlers.DeviceIconProxy
	// CustomDPWriter drives POST .../cdps/{name}/{operation}.
	// Nil disables the mutating endpoint (list/get remain available).
	CustomDPWriter handlers.CustomDPWriter
	// RefreshDevices re-reads the device list of every interface and brings
	// in the devices the model misses. Optional — nil disables
	// `POST /devices/refresh`.
	RefreshDevices handlers.RefreshDevicesService
	// Reloader re-pulls a single device's or channel's config from its
	// CCU. Optional — nil disables `POST /devices/{addr}/reload` and
	// `POST /devices/{addr}/channels/{no}/reload`. The same adapter
	// backs the WS reload commands.
	Reloader  handlers.ReloaderService
	DPWriter  handlers.DataPointWriter
	Paramsets handlers.ParamsetService
	// ParamsetApply backs GET /devices/{addr}/paramsets/{key}/apply-targets
	// and POST /devices/{addr}/paramsets/{key}/apply-to — applying one
	// channel's MASTER values to description-identical channels. Nil keeps
	// both routes mounted (beside the paramset routes) answering 503.
	ParamsetApply handlers.ParamsetApplyService
	// ConfigRepair backs POST /devices/{addr}/config/repair — rebuilding a
	// device's stored MASTER configuration from its own paramset
	// descriptions. The route does not depend on DeviceAdmin; nil keeps it
	// mounted answering 503.
	ConfigRepair handlers.DeviceConfigRepairService
	// ParameterDeterminer backs
	// POST /devices/{addr}/channels/{no}/paramsets/{key}/determine — the
	// MASTER editor's "Determine" button, which has the device establish one
	// parameter itself (a calibration run) and needs the operator role. Nil disables the route (404); shares
	// the domain call with the WS `paramset.determine` command.
	ParameterDeterminer handlers.ParameterDeterminer
	// WebhookInboundEnabled mounts the inbound webhook routes
	// (POST /webhook/value, POST /webhook/program) when true; off means the
	// routes are not mounted (404). Restart-required (mirrors north.mcp).
	WebhookInboundEnabled bool
	// WebhookInboundToken is the optional inbound bearer token accepted in
	// addition to the normal operator auth chain on the inbound webhook routes.
	WebhookInboundToken string
	// DataPointVis is the outbound visibility filter for the
	// GET .../data-points endpoint. Nil means "expose everything"
	// (backward-compatible with un-wired call sites). See ADR 0005.
	DataPointVis filter.VisibilitySet
	Hub          handlers.HubIndex
	// SysvarRefresh backs POST /sysvars/fetch — force re-pull the CCU
	// sysvar catalogue into the hub model. Nil disables the route (404).
	SysvarRefresh handlers.SysvarRefreshService
	Interfaces    handlers.InterfaceIndex
	Incidents     handlers.IncidentsReader
	// Diagnoses backs GET /diagnoses, the open set of every central's
	// diagnoses (ADR 0098). Nil leaves the route unmounted.
	Diagnoses handlers.DiagnosesReader
	// DiagnosticReports backs /diagnostic-reports, the kept CCU diagnostic
	// reports (ADR 0098). Admin-gated: the full variant names every
	// identifier. Nil leaves the routes unmounted.
	DiagnosticReports handlers.DiagnosticReportsService
	// IncidentsAdmin backs DELETE /incidents, the bulk clear across every
	// registered central. Admin-gated, following the published contract
	// (assets/openapi.yaml declares the route `openIdConnect: [admin]` —
	// see the mount site below). REST is the only clear path; the
	// WebSocket API has no incidents command since wsapi 3.0. Nil
	// disables the route (404).
	IncidentsAdmin handlers.IncidentsClearer
	// Alarm backs the /alarm surface (the alarm-panel engine + output
	// drivers + config stores). Nil leaves every /alarm route unmounted
	// (the alarm subsystem is disabled or failed to come up).
	Alarm handlers.AlarmPanel
	// Security is the Security & Safety domain. Nil unmounts the
	// surface; the domain needs persistence for its fault ledger.
	Security handlers.SecurityDomain
	// AlarmCodes backs the /alarm/codes CRUD surface (the argon2id-hashed
	// alarm-code store, notes/concepts/alarm-concept.md §11). The routes mount
	// whenever Alarm is set; a nil AlarmCodes serves them as 503 so the
	// contract is present even before the codes facade is wired.
	AlarmCodes handlers.AlarmCodeAdmin
	Labels     handlers.ParameterLabeler
	// EntityNames backs GET /i18n/entities: the daemon's own entity-naming
	// vocabulary, so a REST/WebSocket consumer renders the same words the
	// MQTT discovery plane publishes instead of keeping its own copy.
	// Nil serves an empty catalogue rather than a 404 — a consumer that
	// finds no entry falls back to its own token either way.
	EntityNames handlers.EntityNameCatalogue
	Metrics     *metrics.Registry
	// UISchema produces the data-driven rendering descriptor the SPA
	// consumes at /api/v1/devices/{addr}/channels/{no}/ui-schema.
	UISchema handlers.UISchemaService
	// Links backs the direct-link (Direktverknüpfung) endpoints:
	//   GET    /api/v1/links
	//   GET    /api/v1/devices/{addr}/links
	//   POST   /api/v1/devices/{addr}/links
	//   POST   /api/v1/devices/{addr}/links/test
	//   PATCH  /api/v1/devices/{addr}/links
	//   DELETE /api/v1/devices/{addr}/links?sender=…&receiver=…
	//   GET    /api/v1/devices/{addr}/channels/{no}/linkable-channels
	Links handlers.LinksService
	// Schedules drives the climate-schedule endpoints: reading, writing and
	// switching the profile per channel and per device, copying a schedule or a
	// profile, and the overview GET /api/v1/schedules.
	Schedules handlers.ScheduleService
	// SystemStatus backs GET /api/v1/system/status — a bounded ring
	// buffer of recent SystemStatusChangedEvents. Nil disables the
	// endpoint (the route is not mounted). Wire via
	// [handlers.SystemStatusBuffer.Subscribe] after the event bus is
	// live.
	SystemStatus handlers.SystemStatusReader
	// Audit feeds the change-history view: GET /api/v1/audit.
	Audit handlers.AuditService
	// RecordingOverrides feeds the per-datapoint recording toggle:
	// GET/PUT /api/v1/measurements/recording. Nil while measurement
	// forwarding is disabled (the default).
	RecordingOverrides handlers.RecordingOverrideService
	// ChannelFlags + ChannelFlagsOverlay back the per-channel operator
	// override endpoints: GET/PUT
	// /api/v1/devices/{addr}/channels/{no}/flags. Both nil when there is no
	// durable DB; the routes stay mounted and PUT answers 503.
	ChannelFlags        handlers.ChannelFlagsWriter
	ChannelFlagsOverlay *channelflags.Overlay
	// Auth exposes login/logout/me endpoints at /api/v1/auth for the SPA. Nil
	// leaves the endpoints unmounted.
	Auth *handlers.AuthDeps

	// ConfigAdmin backs the live-edit config endpoints (`GET|PUT|DELETE
	// /config/sections/{section}`, `GET /config/effective`, `DELETE
	// /config/fields/{path}`, `/ui/surfaces`, `/ui/editor-component`). Nil
	// leaves them unmounted; GET /config/schema stays.
	ConfigAdmin handlers.ConfigAdminService
	// SectionApplier hands a saved section to the subsystem it configures
	// so the change takes effect without a restart. Nil means every save
	// answers `applied: false`.
	SectionApplier handlers.SectionApplier
	// CentralCounter reports how many CCUs the daemon serves. Two shipped
	// surface defaults depend on it: Home Assistant addresses one CCU per
	// config entry, so on a multi-CCU daemon it cannot own the config
	// surface of the CCUs it has no entry for. Nil reads as one.
	CentralCounter handlers.CentralCounter
	// ConfigUIURL is the externally-reachable Config-UI address
	// (`north.rest.public_url` + the SPA mount) served by `GET /info`, so
	// a client can link a human at a UI it may not be able to address
	// itself. Empty when no public URL is configured. Captured at boot:
	// the field is restart-required, so this process serves under the
	// boot value whatever the database says later.
	ConfigUIURL string
	// Deployment is the daemon's resolved deployment, served on /info
	// (ADR 0081).
	Deployment handlers.DeploymentInfo
	// InstanceID is this installation's identity, served on /info and
	// announced over mDNS (ADR 0058). Empty without a database.
	InstanceID string
	// RestartPending backs GET /system/restart-pending — whether a saved
	// restart-required config change is staged but not yet active.
	RestartPending handlers.RestartPendingProvider
	// ConfigChanges backs GET /system/config-changes — config fields that
	// differ from the running boot config (what changed since start).
	ConfigChanges handlers.ConfigChangesProvider

	// UserAdmin backs the SQLite-backed `/users` CRUD. Nil keeps
	// the legacy in-memory `/auth/users` read-only path active.
	UserAdmin handlers.UserAdminService

	// SelfPassword backs the self-service password change at
	// PATCH /auth/me/password. Nil disables the route.
	SelfPassword handlers.SelfPasswordService

	// SessionRevoker invalidates a subject's server-side sessions when a
	// credential changes (password reset, role change, deletion). Nil skips
	// the revocation hook; wired to the *auth.SessionStore in production.
	SessionRevoker handlers.SessionRevoker

	// TokenPurger deletes a subject's bearer tokens on account deletion.
	// Nil skips the purge; wired to the *sqlite.TokenStore in production.
	TokenPurger handlers.TokenPurger

	// TokenSockets closes the WebSocket connections a revoked bearer token
	// opened, so both token-revocation routes — DELETE
	// /auth/tokens/v2/{fingerprint} and the legacy DELETE
	// /auth/tokens/{id} — end the token's command plane too. Nil skips the
	// teardown; wired to the *ws.Hub in production.
	TokenSockets handlers.TokenSocketRevoker

	// CredentialWatch ends the responses that stay open — the log tail and
	// the event-bus tap — with the credential they were opened with. Nil
	// leaves them running until the client hangs up; wired to the *ws.Hub in
	// production.
	CredentialWatch CredentialWatch

	// Preferences backs per-user UI state (the start route) at
	// /me/preferences/{key}. Nil disables those routes.
	Preferences handlers.UserPreferencesService

	// Areas backs the operator-defined area (room grouping) CRUD at
	// /areas, incl. full-set room-assignment replace at
	// /areas/{id}/rooms. Nil disables those routes. Distinct from the
	// alarm engine's own "area" partitions (Alarm field above).
	Areas handlers.AreaAdmin

	// RoomFunctionAdmin backs room/function entity CRUD at /rooms and
	// /functions (create/rename/delete). Nil disables those routes;
	// the read-only GET /rooms + GET /functions stay available.
	RoomFunctionAdmin handlers.RoomFunctionAdmin
	// TaxonomyAdmin backs node CRUD at /taxonomy/{central}/{enum}/nodes.
	TaxonomyAdmin handlers.TaxonomyNodeAdmin

	// TLSCert backs the runtime certificate upload at
	// POST /admin/tls/certificate. Nil when TLS is not enabled.
	TLSCert handlers.TLSCertService

	// TokenAdmin backs the SQLite-backed `/auth/tokens` CRUD.
	TokenAdmin handlers.TokenAdminService

	// CentralAdmin backs the SQLite-backed `/centrals` CRUD.
	CentralAdmin handlers.CentralAdminService
	// Discovery backs the SSDP CCU-discovery endpoints
	// (`/api/v1/centrals/discovered*`). Nil leaves them
	// unmounted.
	Discovery *handlers.DiscoveryDeps

	// MQTTReload backs POST /admin/mqtt/reload. Nil disables the
	// route — operators on builds without the supervisor (tests,
	// MQTT-disabled deployments) get a clean 404 rather than a 500.
	MQTTReload handlers.MQTTReloadService
	// CacheReset backs POST /admin/cache/clear — the scoped
	// clear-caches + readiness-gated re-pull operation (ADR 0042).
	// Nil disables the route (404) when south-bound never came up.
	CacheReset handlers.CacheResetService
	// OIDC mounts /api/v1/auth/oidc/{start,callback} when configured.
	// The flow drops the same session cookie as Login(), so the rest
	// of the SPA needs no further wiring. Nil = OIDC disabled.
	OIDC *handlers.OIDCDeps
	// SPAHandler serves the Svelte SPA under /app/*. Same-origin with
	// /api/v1/* is essential — the SPA relies on session cookies, and
	// cross-origin requests would need CORS gymnastics. Mounting here
	// keeps the auth boundary simple.
	SPAHandler http.Handler

	// EditorComponent is the device editor's web-component bundle that an
	// embedding integration loads (ADR 0089). Nil in a build without the
	// bundle; GET /api/v1/ui/editor-component then answers 404.
	EditorComponent handlers.EditorComponentSource
	// Bootstrap serves the minimal server-rendered diagnostic surface
	// (/about, the no-JS /health and /ui assets) on the SAME listener as the
	// SPA, so SPA-down diagnosis works through one port / HA Ingress
	// (ADR 0044). Login, onboarding and OIDC live in the SPA. Nil disables
	// those routes.
	Bootstrap http.Handler
	// Setup backs the first-run onboarding endpoints
	// (`GET /api/v1/setup/status`, `POST /api/v1/setup`). Nil disables them
	// (status reports not-required, finalize returns 503).
	Setup *handlers.SetupService
	// LoginRateLimit guards POST /api/v1/auth/login against per-IP brute-force
	// sweeps. Nil disables the speed-bump (used by test fixtures).
	LoginRateLimit *middleware.LoginRateLimiter
	Backup         handlers.BackupService
	// CentralLinks toggles CCU click-event forwarding for press-event
	// channels. Nil disables the endpoint trio
	// (`GET|POST|DELETE /api/v1/devices/{addr}/central-links`).
	CentralLinks handlers.CentralLinksService
	// DefinitionExport backs the device-definition export endpoint:
	//   GET /api/v1/devices/{addr}/export-definition
	// It produces an anonymised zip whose JSON members are byte-compatible
	// with the Python reference's export_device_definition. Nil disables the endpoint
	// (returns 503).
	DefinitionExport handlers.DeviceDefinitionExportService
	// ConfigExport backs the channel configuration export/import endpoints:
	//   GET  /api/v1/devices/{addr}/channels/{no}/config/export
	//   POST /api/v1/devices/{addr}/channels/{no}/config/import
	// Both fields may be nil independently; nil disables the respective
	// endpoint (returns 503).
	ConfigExport handlers.ConfigExportService
	// ConfigChannelMeta resolves device/channel metadata for the export
	// endpoint. Nil causes the handler to fall back to the URL params only
	// (model and channel_type fields will be empty in the snapshot).
	ConfigChannelMeta handlers.ChannelInfoReader
	// EditSessions backs the per-resource edit-lock endpoints
	// (`POST/DELETE /api/v1/sessions/edit`). Nil leaves them unmounted, and
	// writes are not checked for a lock.
	EditSessions *handlers.EditSessions
	WSHandler    http.Handler
	AuthResolve  func(http.Handler) http.Handler
	AuthRequire  func(http.Handler) http.Handler
	// Capabilities lets `GET /info` surface the runtime feature set
	// (MQTT discovery on, Matter bridge wired, OIDC configured).
	// Nil emits the always-on capabilities only.
	Capabilities handlers.CapabilityDetector
	// SystemCCU backs `GET /api/v1/system/ccu` — per-central CCU
	// metadata (model, version, serial, configured interfaces). Nil
	// returns an empty entries array.
	SystemCCU handlers.SystemCCUReader
	// CCUReboot backs `POST /api/v1/system/ccu/{central}/reboot` — an
	// admin-only reboot of one CCU host. Nil serves the route as 503.
	CCUReboot handlers.CCURebootPort
	// CCUPosition backs `PUT /api/v1/system/ccu/{central}/position` — an
	// admin-only write of a CCU's astro reference position. Nil serves
	// the route as 503.
	CCUPosition handlers.CCUPositionPort
	// CCUHostActions backs the admin-only host power and boot-mode routes
	// under `/api/v1/system/ccu/{central}/`. Nil serves them as 503.
	CCUHostActions handlers.CCUHostActionPort
	// BackupUpload backs `POST /api/v1/backups/upload` — importing an
	// externally-supplied .sbk. Nil serves the route as 503.
	BackupUpload handlers.BackupUploader
	// PreUpdateBackup backs the optional `backup_first` flag on
	// `POST /api/v1/system/update/install`. Nil rejects that flag with
	// 503 rather than silently updating without a backup.
	PreUpdateBackup handlers.PreUpdateBackupPort
	// FirmwareDownload backs `POST /api/v1/system/firmware/download` — an
	// admin-only trigger that has one CCU fetch a firmware image onto the
	// central. Nil serves the route as 503.
	FirmwareDownload handlers.FirmwareDownloadPort
	// AddonUpdate backs the CCU add-on self-update surface (ADR 0057):
	// `GET /api/v1/system/addon-update` (always 200; nil reports a
	// minimal supported:false body) plus the operator-gated
	// `POST …/check` and `POST …/install` (nil/unsupported answers 404).
	// Wired only on platforms where the capability probe passed (add-on
	// build + firmware installer present).
	AddonUpdate handlers.AddonUpdateService
	// Groups backs `GET /api/v1/groups` — the read-only heating-group
	// listing (one entry per central; `?central=` scopes to one). Nil
	// serves the route as 503.
	Groups handlers.GroupsReader
	// DeviceFirmwareFiles backs `/api/v1/device-firmware/{central}`:
	// the device firmware files a CCU stores. Nil leaves the routes
	// answering 503.
	DeviceFirmwareFiles handlers.DeviceFirmwareFiles
	// GroupsWriter backs heating-group administration: create / edit
	// / delete plus the suitable-members and types read helpers, through the
	// target central's heating-group port (a CCU's jpages proxy, an
	// openccu-lite box's groups API). Nil serves those routes as 503.
	GroupsWriter handlers.GroupsWriter
	// RateLimit, when non-nil, installs the per-identity REST
	// rate limiter before the auth-require gate. Nil disables it.
	RateLimit *middleware.RateLimitConfig
	// RequireOperator wraps mutations that an operator-grade user is
	// allowed to perform (paramset writes, link CRUD, schedule edits,
	// sysvar writes, device pairing / install mode, firmware update).
	// Nil falls back to AuthRequire (any authenticated user); when
	// AuthRequire is also nil the wrap is a pass-through that exists
	// only for tests — production refuses to mount such a router via
	// [Deps.AssertAuthWired] (called from the composition root).
	RequireOperator func(http.Handler) http.Handler
	// RequireAdmin gates dangerous operations (delete device, backup
	// trigger, cache clear, interface reconnect, user/token/central CRUD).
	// Nil falls back to AuthRequire; when that is also nil the same
	// test-only pass-through and [Deps.AssertAuthWired] rule applies.
	RequireAdmin func(http.Handler) http.Handler
	CORS         *middleware.CORSConfig
	Idempotent   bool
	// WriteTimeout bounds every request via [middleware.Timeout] (a
	// context deadline the handler chain observes), not the raw
	// [http.Server.WriteTimeout] — [NewServer] takes only the handler,
	// so the TCP-level timeouts are fixed constants in server.go.
	WriteTimeout time.Duration
	// CentralName is the scope this REST router is bound to. When set,
	// every request enriches its [hmreqctx.RequestContext] with the name
	// so log records and domain calls carry the central tag. Leave
	// empty in multi-central setups where handlers resolve the central
	// per-request.
	CentralName string
	// OpenAPIValidator, when non-nil, gates requests through the
	// kin-openapi validator. Mounted inside the /api/v1 subtree only —
	// the SPA and static mounts are not described by the spec —
	// downstream of [middleware.Logger], so the rejection path still
	// produces a logged record. Build via
	// [middleware.NewOpenAPIValidator] in the composition root.
	OpenAPIValidator *middleware.OpenAPIValidator
	// NodeUI are go-fabric-ui's options for the node page family's API,
	// mounted under /api/v1/node by [fabricui.Mount] (go-fabric-ui's
	// embedding guide, docs/embedding in that repository): the node facade,
	// loom's exposure provider, the
	// reassemble hook and the event source. The composition root fills
	// them; the router sets Prefix and Admin itself (Admin from
	// [Deps.IsAdmin]), so a value set here is overwritten. The zero value
	// mounts the family as disabled: GET /node/status answers
	// `enabled: false`, every other node route 503 service_unready.
	NodeUI fabricui.Options
	// IsAdmin answers whether the request's identity holds the admin role.
	// It is the per-request form of [Deps.RequireAdmin] for a handler that
	// gates its own writes (fabricui's node routes). Nil admits nobody,
	// unless no auth chain is wired at all (RequireAdmin and AuthRequire
	// both nil — the test fallback the role gates share), where it admits
	// everybody.
	IsAdmin func(*http.Request) bool
	// NodeAllowedHosts are the DNS names besides loopback names and IP
	// addresses under which go-fabric-ui serves the node routes
	// (fabricui.Options.AllowedHosts); every other name answers 403
	// host_not_allowed there, its defence against DNS rebinding. Entries
	// are bare host names; the composition root derives them from the
	// configuration.
	NodeAllowedHosts []string
	// NodeAllowHost admits a request under a name NodeAllowedHosts does
	// not list, from what only a trusted proxy produces
	// (fabricui.Options.AllowHost) — Home Assistant's Ingress, which hands
	// on the browser's own Host. Nil admits by name only.
	NodeAllowHost func(*http.Request) bool
	// MatterAuditRecorder is the write side of the audit ledger the
	// visibility mutation handlers append to. Same buffer as the read-side
	// [Deps.Audit] in production; nil = audit-disabled (test).
	MatterAuditRecorder audit.Recorder

	// VisibilityUnIgnoreStore backs the `/visibility/unignore*` REST
	// surface (see notes/concepts/ui/unignore-concept.md). Nil disables the
	// endpoints with 503 service_unready.
	VisibilityUnIgnoreStore handlers.VisibilityUnIgnoreStore
	// VisibilityCentralLister returns the names of every central the
	// daemon manages; the visibility handlers iterate over it to
	// gather per-central candidate lists and persisted patterns.
	VisibilityCentralLister handlers.VisibilityCentralLister
	// VisibilityCandidateProvider yields the per-central candidate set
	// of hidden parameter names. Backed by an adapter that wraps each
	// central's [*central.QueryFacade].
	VisibilityCandidateProvider handlers.VisibilityCandidateProvider
	// VisibilityRegistryLoader applies fresh un-ignore lists to the
	// live visibility decider + re-runs the suppression marks on every
	// affected device. Nil disables PUT (503).
	VisibilityRegistryLoader handlers.VisibilityRegistryLoader

	// LogLevels backs the diagnostics log-levels endpoint trio
	// (`GET|PUT|DELETE /api/v1/diagnostics/log-levels`). Wire with the
	// daemon's [*hmlog.LevelRegistry]. Nil disables the endpoints
	// (not mounted).
	LogLevels handlers.LogLevelsService
	// HealthExtras complements [Deps.Health] with the numeric Score
	// and the IsAvailable/IsDegraded/IsFailed flags used by the
	// diagnostics dump. The same *health.Tracker satisfies both
	// interfaces; passing nil leaves the diagnostics block to derive
	// flags from the overall status alone.
	HealthExtras handlers.HealthExtras
	// Capture backs the `/diagnostics/capture/*` endpoints. Wire with
	// the daemon's [*diagnostics.Manager]. Nil disables the endpoints
	// (not mounted).
	Capture handlers.CaptureService
	// LogFeed backs the log-viewer endpoints (`/diagnostics/logs` backfill/
	// download + `/diagnostics/logs/stream` SSE tail). Nil disables them.
	LogFeed handlers.LogFeedService
	// LogDefaultLevel backs the log-viewer level dropdown
	// (`/diagnostics/log-level`). Nil disables it.
	LogDefaultLevel handlers.LogDefaultLevelService
	// RPCRecorder backs the `/diagnostics/rpc-recording*` endpoints — the
	// XML/JSON-RPC session recorder for deterministic replay. Nil leaves
	// them unmounted.
	RPCRecorder handlers.RPCRecorderService
	// Introspect backs the live-introspection diagnostics endpoints
	// (`GET /diagnostics/reliability`, `GET /diagnostics/eventbus/tap`).
	// Read-only; nil disables them.
	Introspect handlers.DiagnosticsIntrospectService
	// WiringManifest backs `GET /diagnostics/wiring` — the seams the
	// running daemon declared as it wired them (ADR 0065).
	// *central.Registry satisfies it through Manifest().
	WiringManifest handlers.WiringManifestReader
	// RSSIInfo backs `GET /diagnostics/rssi` — per-device RSSI_DEVICE /
	// RSSI_PEER readings from the in-memory device model (the pairwise
	// matrix is [Deps.RSSIMatrix]). Read-only; nil disables the endpoint.
	RSSIInfo handlers.RSSIMatrixService
	// RSSIMatrix backs `GET /diagnostics/rssi/matrix` and
	// `GET /diagnostics/rssi/receiver-proposal` — the BidCos-RF daemon's
	// pairwise reception matrix read live, and the best-gateway dry run
	// derived from it. Read-only; nil disables both endpoints.
	RSSIMatrix interfaces.RSSIMatrixService
	// AuditRecorder is the daemon-wide audit sink the diagnostics
	// endpoints append override / capture events to. Same buffer as
	// [Deps.MatterAuditRecorder] in production wiring; the separate
	// field documents the call-site intent without coupling the two
	// audit domains in code.
	AuditRecorder audit.Recorder
	// StartupCapture persists the next-boot capture config that the
	// Settings UI exposes as a toggle. Wired in production by the
	// daemon's composition root via
	// [handlers.NewStartupCaptureFileService]. Nil disables both the
	// GET and PUT endpoints.
	StartupCapture handlers.StartupCaptureService
	// EnableRestartEndpoint, when true, mounts
	// `POST /api/v1/system/restart` and lets an admin trigger a
	// graceful shutdown via the SPA. False keeps the endpoint
	// unmounted so deployments nothing restarts cannot accidentally
	// take themselves offline.
	EnableRestartEndpoint bool
	// StatusMetrics receives the per-response status-code counts the
	// `rest.5xx` / `rest.4xx` health gauges read. Nil disables the
	// middleware (no metrics emitted).
	StatusMetrics *middleware.StatusMetrics
	// ValuesCache backs `/admin/values-cache/stats` and the reset
	// endpoints. Wired in production with the daemon's persistent
	// VALUES cache store. Nil leaves the endpoints returning 503.
	//
	// A typed nil pointer boxed into this interface is NOT nil and defeats
	// both the handler guard and every other nil check on it, so the
	// composition root's constructor returns this interface type rather than
	// its concrete adapter.
	ValuesCache handlers.ValuesCacheService
	// DeviceLookup resolves a bare device address to its (central,
	// interface) tuple so the per-device values-cache reset works in
	// multi-CCU deployments. Nil leaves that one endpoint returning 503;
	// the global reset still works.
	DeviceLookup handlers.DeviceLookup
	// DeviceCentrals backs the `?central=` binding of every
	// `/devices/{addr}` route ([middleware.DeviceCentral]):
	// `(*central.Registry)` satisfies it. Nil answers 503 to a request
	// that names a central instead of serving it from whichever CCU holds
	// the address first.
	DeviceCentrals middleware.DeviceCentralLocator
	// KnownCentrals returns the CCU scope names whose per-central health
	// score the diagnostics dump should publish. It is a func rather than
	// a slice because the router is built once and the CCU set is not
	// fixed — `(*central.Registry).Names` satisfies it directly and keeps
	// a runtime adopt or removal visible in the next dump. Nil, or an
	// empty result, disables the `central_scores` block in the
	// diagnostics envelope.
	KnownCentrals func() []string
	// HealthGauges, when set, returns the daemon's current
	// pull-gauge readings (event_bus / audit / scheduler / rest /
	// ws). `(*health.Tracker).Gauges` satisfies this directly.
	HealthGauges func() map[string]float64
	// CentralMetrics, when set, returns the typed metrics snapshot of
	// every central, keyed by central name, for the `metrics` block of
	// the diagnostics dump. The daemon composition root fills this
	// from the per-CCU aggregators; nil omits the block.
	CentralMetrics func(ctx context.Context) map[string]metrics.MetricsSnapshot
	// CSRFEnabled mounts auth.CSRFMiddleware in the chain when true.
	// The double-submit cookie/header guard protects mutating REST
	// endpoints against cross-site request forgery. Disabled by
	// default for backward compatibility.
	CSRFEnabled bool
	// CSRFSecure passes the Secure flag to the CSRF cookie. Set true
	// behind HTTPS/TLS terminators.
	CSRFSecure bool
}

// NewRouter builds the `/api/v1` router from d.
func NewRouter(d Deps) *chi.Mux { //nolint:gocognit,gocyclo,funlen // composition/wiring: long sequential setup
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.StartedAt.IsZero() {
		d.StartedAt = time.Now()
	}
	if d.WriteTimeout == 0 {
		d.WriteTimeout = 30 * time.Second
	}

	r := chi.NewRouter()
	// First middleware by contract: route on the percent-decoded path so
	// every chi.URLParam yields decoded values (see decodedPathRouting).
	r.Use(decodedPathRouting)
	r.Use(middleware.RequestID)
	r.Use(middleware.SecurityHeaders)
	r.Use(middleware.ReqContextWithCentral(d.CentralName))
	r.Use(middleware.Logger(d.Logger))
	r.Use(middleware.Recover(d.Logger))
	r.Use(timeoutExceptStreaming(d.WriteTimeout))
	if d.StatusMetrics != nil {
		r.Use(middleware.StatusCounter(d.StatusMetrics))
	}
	if d.CORS != nil {
		r.Use(middleware.CORS(*d.CORS))
	}
	if d.AuthResolve != nil {
		r.Use(d.AuthResolve)
	}
	// After the identity resolver, before any handler: every change-log row a
	// request writes names its principal and the X-On-Behalf-Of assertion.
	r.Use(middleware.AuditActor(d.Logger))
	if d.Auth != nil && d.Auth.Logins != nil {
		r.Use(middleware.AuditVisits(d.Auth.Logins))
	}
	if d.Idempotent {
		// Mounted after AuthResolve so the cache key can incorporate the
		// resolved identity (see middleware.Idempotency doc comment) —
		// otherwise two different users sharing an Idempotency-Key value
		// on the same method+path would replay each other's response.
		r.Use(middleware.Idempotency())
	}
	if d.CSRFEnabled {
		r.Use(auth.CSRFMiddleware(d.CSRFSecure, isClientPairingMutation))
	}

	// Mount the SPA before the NotFound handler so an unknown /app/*
	// path falls through to SPAHandler's index.html (client-side
	// routing) rather than triggering the REST 404.
	if d.SPAHandler != nil {
		// Root → SPA. Behind Home Assistant Ingress the Supervisor strips
		// its proxy prefix before the request reaches us and passes it in
		// X-Ingress-Path; echo it back so the browser lands on
		// <prefix>/app/. A bare "/app/" would resolve against the Home
		// Assistant origin and bypass the Ingress proxy.
		r.Get("/", func(w http.ResponseWriter, req *http.Request) {
			prefix := safeIngressPrefix(req)
			// Root → SPA. The SPA probes /api/v1/setup/status on boot and
			// renders the onboarding wizard itself when the daemon has no
			// authentication source yet, so first-run no longer needs a
			// server-side redirect here.
			target := "/app/"
			if prefix != "" {
				target = prefix + "/app/"
			}
			// target is either the constant "/app/" or a validated local
			// absolute path (safeIngressPrefix rejects scheme/host forms), so
			// this cannot redirect to a foreign origin.
			http.Redirect(w, req, target, http.StatusFound) //nolint:gosec // G710: target validated to a local path
		})
		// Same Ingress reasoning for the slash-less form: a bare "/app/" here
		// would send the browser to the Home Assistant origin and out of the
		// add-on panel — permanently, since the redirect is a 301.
		r.Handle("/app", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, safeIngressPrefix(req)+"/app/", http.StatusMovedPermanently) //nolint:gosec // G710: prefix validated to a local path
		}))
		r.Handle("/app/*", http.StripPrefix("/app/", d.SPAHandler))
	}

	// Server-rendered diagnostic surface (/about + a no-JS /health for the
	// case where the SPA bundle fails to load, plus its /ui/assets CSS). None
	// of these overlap with /api/v1, /app or the root /, and they run
	// unauthenticated by design.
	if d.Bootstrap != nil {
		for _, p := range []string{"/about", "/health", "/ui"} {
			r.Handle(p, d.Bootstrap)
			r.Handle(p+"/*", d.Bootstrap)
		}
	}

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		problem.Write(w, http.StatusNotFound,
			problem.New(problem.TypeNotFound, req, "Route not found", req.URL.Path))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		problem.Write(w, http.StatusMethodNotAllowed,
			problem.New(problem.TypeBadRequest, req, "Method not allowed", req.Method))
	})

	r.Route("/api/v1", func(r chi.Router) {
		// Throttle per-source HTTP Basic credential guessing across the whole
		// API, not just POST /auth/login: a Basic header that fails
		// verification is charged against the same per-IP bucket the login
		// limiter uses, so a guessing sweep on GET /auth/me — or any other
		// route — costs an attacker exactly what the login route costs them.
		// Sharing that bucket is deliberate: it is one credential space, and
		// two buckets would simply hand a sweep twice the attempts.
		//
		// Scoped to /api/v1 rather than the whole mux. Above this line sit the
		// SPA mount, /app/*, /about, /health and the UI bootstrap — one page
		// load is dozens of asset requests, and a browser that once answered a
		// Basic challenge and now holds a stale credential would charge the
		// bucket once per asset. The source is locked out of login before the
		// page has finished rendering, by its own cached header rather than by
		// anything an attacker did. Mounted after Resolve so the guard reads
		// the identity Resolve attached — a valid credential costs nothing,
		// only failures charge.
		if d.LoginRateLimit != nil {
			r.Use(auth.GuardBasicAuth(d.LoginRateLimit))
		}
		// The per-identity request limiter is scoped to /api/v1 for the
		// reason spelled out above: every unauthenticated caller shares
		// one "anonymous" bucket, and on the whole mux that bucket also
		// covers the SPA mount and the no-JS /health probe. One source
		// sweeping any path at more than the configured rate would then
		// turn other users' login-page assets — dozens of requests per
		// page load — and the documented external health probe into 429s,
		// which is an availability hit no rate limit is meant to buy.
		// Mounted after Resolve so an authenticated caller draws from
		// their own bucket rather than the shared one.
		if d.RateLimit != nil {
			r.Use(middleware.RateLimit(*d.RateLimit))
		}

		// OpenAPI request validation runs only inside the /api/v1
		// subtree — the SPA mount, /app/*, and any future static-
		// asset routes are not described by the spec and would
		// otherwise be rejected with "Route not found in OpenAPI spec".
		if d.OpenAPIValidator != nil {
			r.Use(d.OpenAPIValidator.Middleware())
		}
		r.Get("/info", handlers.Info(d.StartedAt, d.Capabilities, d.ConfigUIURL, d.Deployment, d.InstanceID))
		r.Get("/health", handlers.Health(d.Health))

		// Auth endpoints stay outside the AuthRequire group — a logged-
		// out SPA must be able to POST credentials to /auth/login.
		// `/auth/me` is the probe the SPA uses on startup to decide
		// whether to show the login page; it returns 401 when there
		// is no active session.
		if d.Auth != nil {
			// The brute-force speed-bump of the login form. Basic credentials
			// draw on the same limiter through GuardBasicAuth above, and
			// changing one's own password counts there as well. Nil limiter ⇒
			// plain handler (test fixtures).
			login := handlers.Login(d.Auth, d.LoginRateLimit)
			if d.LoginRateLimit != nil {
				r.With(d.LoginRateLimit.Middleware()).Post("/auth/login", login)
			} else {
				r.Post("/auth/login", login)
			}
			r.Post("/auth/logout", handlers.Logout(d.Auth, d.SessionRevoker))
			r.Get("/auth/me", handlers.Me())
		}
		// Routes that ask for no credential but start work or keep state, each
		// time they are called, have the login's kind of speed bump with a
		// budget of their own per route. POST /setup closes itself with its
		// first success and has none.
		// They must not draw on the one of the logins: a web page can make a
		// visitor's browser send them, and would use up that visitor's
		// attempts.
		limited := func(h http.HandlerFunc) http.Handler {
			if d.LoginRateLimit == nil {
				return h
			}
			return d.LoginRateLimit.WithOwnBudget().Middleware()(h)
		}
		// First-run onboarding. Unauthenticated: no admin exists yet when the
		// wizard runs. POST /setup hard-gates itself on the first-run probe.
		r.Get("/setup/status", handlers.SetupStatus(d.Setup))
		r.Post("/setup", handlers.Setup(d.Setup))
		if d.Onboarding != nil {
			// The wizard identifies and pairs its system before any admin
			// exists. Each route gates itself on the first-run state.
			r.Method(http.MethodPost, "/setup/probe", limited(handlers.SetupProbeCentral(d.Onboarding, d.Setup)))
			r.Method(http.MethodPost, "/setup/pairing", limited(handlers.SetupStartCentralPairing(d.Onboarding, d.Setup)))
			r.Get("/setup/pairing/{id}", handlers.SetupCentralPairingStatus(d.Onboarding, d.Setup))
			r.Delete("/setup/pairing/{id}", handlers.SetupCancelCentralPairing(d.Onboarding, d.Setup))
		}
		// Client token pairing (ADR 0076): an external client asks
		// unauthenticated and its request only ever becomes a credential
		// through a code an administrator types. The POST mints
		// server-side state, so it is limited, after the refusal of web
		// pages; the poll and withdraw authenticate with the request's own
		// poll secret and are throttled by the protocol itself.
		r.Method(http.MethodPost, "/pairing", handlers.RefuseWebPages(limited(handlers.StartPairing(d.Pairing))))
		r.Get("/pairing/{id}", handlers.PollPairing(d.Pairing))
		r.Post("/pairing/{id}/confirm", handlers.ConfirmPairing(d.Pairing))
		r.Delete("/pairing/{id}", handlers.WithdrawPairing(d.Pairing))
		if d.OIDC != nil {
			// The start route is pre-auth and mints server-held state on
			// every call, so it is limited. The callback consumes state instead
			// of creating it and needs no limiter.
			r.Method(http.MethodGet, "/auth/oidc/start", limited(handlers.OIDCStart(d.OIDC)))
			r.Get("/auth/oidc/callback", handlers.OIDCCallback(d.OIDC))
		}

		// Permission shorthands. When a specific role middleware isn't
		// wired it falls back to the blanket AuthRequire (any authenticated
		// user). The final pass-through fallback exists only for tests that
		// build a router without an auth chain; production is protected by
		// [AssertAuthWired], called from the composition root, which refuses
		// to start a router whose auth middleware is nil.
		op := d.RequireOperator
		if op == nil {
			op = d.AuthRequire
		}
		if op == nil {
			op = func(h http.Handler) http.Handler { return h }
		}
		admin := d.RequireAdmin
		if admin == nil {
			admin = d.AuthRequire
		}
		if admin == nil {
			admin = func(h http.Handler) http.Handler { return h }
		}
		bound := endWithCredential(d.CredentialWatch, d.sessions(), d.AuthResolve, boxRecheckInterval)
		// Every `/devices/{addr}` route takes the central binding; it runs
		// after the role check so a caller without the role learns nothing
		// about which CCU holds an address.
		dc := middleware.DeviceCentral(d.DeviceCentrals)

		// Protected routes require auth when the dependency is wired.
		// The pairing admin card: the list carries the codes to compare,
		// so it is admin-gated like the token CRUD beneath it.
		r.With(admin).Get("/pairing-requests", handlers.ListPairingRequests(d.Pairing))
		r.With(admin).Post("/pairing-requests/{id}/approve", handlers.ApprovePairing(d.Pairing, d.AuditRecorder))
		r.With(admin).Post("/pairing-requests/{id}/reject", handlers.RejectPairing(d.Pairing, d.AuditRecorder))
		if d.Auth != nil {
			r.With(admin).Get("/auth/users", handlers.ListUsers(d.Auth))
			r.With(admin).Get("/auth/sessions", handlers.ListSessions(d.sessions()))
			r.With(admin).Delete("/auth/sessions", handlers.EndSessions(d.SessionRevoker, d.AuditRecorder))
			r.With(admin).Get("/auth/tokens", handlers.ListTokens(d.Auth))
			r.With(admin).Post("/auth/tokens", handlers.CreateToken(d.Auth))
			r.With(admin).Delete("/auth/tokens/{id}", handlers.DeleteToken(d.Auth, d.TokenSockets))
		}
		// Inbound webhook: external systems POST to set a value or run a
		// program. Mounted OUTSIDE the AuthRequire group (like /auth/login)
		// because the InboundWebhookAuth middleware is the full gate — it
		// admits an operator identity (resolved by the global AuthResolve) OR
		// the configured inbound bearer token, so a header-only caller is not
		// pre-rejected by the blanket AuthRequire. Only mounted when enabled
		// (restart-required). These are real device writes / program runs.
		if d.WebhookInboundEnabled {
			inboundAuth := handlers.InboundWebhookAuth(d.WebhookInboundToken)
			r.With(inboundAuth).Post("/webhook/value", handlers.WebhookInboundValue(d.DPWriter, d.DeviceCentrals, d.AuditRecorder))
			r.With(inboundAuth).Post("/webhook/program", handlers.WebhookInboundProgram(d.Hub))
		}

		r.Group(func(pr chi.Router) {
			if d.AuthRequire != nil {
				pr.Use(d.AuthRequire)
			}
			if d.Config != nil {
				pr.Get("/config", handlers.Config(d.Config))
			}
			// Mounts regardless of d.SBOM: the handler answers 404 for a
			// build without an embedded archive, and the distinction
			// "dev build" vs "wrong path" is carried in the problem body.
			pr.Get("/sbom", handlers.SBOM(d.SBOM))
			// Operator warnings + per-user silences. Mounts regardless;
			// a nil service degrades as the field's doc comment says.
			pr.Get("/warnings", handlers.ListWarnings(d.Warnings))
			pr.Put("/warnings/{id}/silence", handlers.SilenceWarning(d.Warnings, d.AuditRecorder))
			pr.Delete("/warnings/{id}/silence", handlers.UnsilenceWarning(d.Warnings, d.AuditRecorder))
			// Device-type icon proxy. The artwork itself is not sensitive,
			// but the route answers differently for a known and an unknown
			// address, so serving it pre-auth turned it into an
			// unauthenticated existence oracle for the whole device
			// inventory. The SPA renders it from an <img> tag, which carries
			// the same-origin session cookie the rest of the SPA
			// authenticates with; a bearer-only client has to fetch the
			// image itself rather than hand the URL to the browser.
			// Nil proxy → 404 (SPA falls back to a generic glyph).
			pr.With(dc).Get("/devices/{addr}/icon", handlers.GetDeviceIcon(d.DeviceIcons))
			// UI telemetry — fire-and-forget endpoint for toggle /
			// view-selector events (ADR 0016); the SPA does not call
			// it. It sits in
			// this authenticated group: the payload is
			// per-installation rather than per-user, but a caller still
			// has to be authenticated.
			pr.Post("/ui/event", handlers.PostUIEvent())
			// Self-service password change for the logged-in local user.
			// Any authenticated role; the handler verifies the current
			// password and preserves the role.
			if d.SelfPassword != nil {
				var throttle auth.BasicAuthThrottle
				if d.LoginRateLimit != nil {
					throttle = d.LoginRateLimit
				}
				pr.Patch("/auth/me/password",
					handlers.ChangeOwnPassword(d.SelfPassword, d.AuditRecorder, d.SessionRevoker, throttle, d.logins()))
			}
			// Per-user preferences (the start route). Any
			// authenticated role; scoped to the caller's subject.
			if d.Preferences != nil {
				pr.Get("/me/preferences/{key}", handlers.GetPreference(d.Preferences))
				pr.Put("/me/preferences/{key}", handlers.PutPreference(d.Preferences))
				pr.Delete("/me/preferences/{key}", handlers.DeletePreference(d.Preferences))
			}
			if d.Areas != nil {
				// Read-only list is available to any authenticated caller;
				// the write routes are operator-gated further down
				// alongside the /rooms admin block.
				pr.Get("/areas", handlers.ListAreas(d.Areas))
			}
			if d.Devices != nil {
				pr.Post("/devices/values:batch", handlers.ValuesBatch(d.Devices, d.Labels, d.DataPointVis))
				pr.Get("/rooms", handlers.ListRooms(d.Devices))
				pr.Get("/taxonomy", handlers.GetTaxonomy(d.Taxonomy))
				pr.Get("/functions", handlers.ListFunctions(d.Devices))
				pr.Get("/devices", handlers.ListDevices(d.Devices))
				pr.With(dc).Get("/devices/{addr}", handlers.GetDevice(d.Devices, d.Labels))
				if d.Projection != nil {
					pr.With(dc).Get("/devices/{addr}/projection", handlers.GetDeviceProjection(d.Projection))
				}
				pr.With(dc).Get("/devices/{addr}/channels", handlers.ListChannels(d.Devices, d.Labels))
				pr.With(dc).Get("/devices/{addr}/channels/{no}", handlers.GetChannel(d.Devices, d.Labels))
				pr.With(dc).Get("/devices/{addr}/channels/{no}/event-groups", handlers.ListEventGroups(d.Devices))
				pr.With(dc).Get("/devices/{addr}/channels/{no}/data-points", handlers.ListDataPoints(d.Devices, d.Labels, d.DataPointVis))
				pr.With(dc).Get("/devices/{addr}/channels/{no}/data-points/{param}", handlers.GetDataPoint(d.Devices, d.Labels))
				pr.With(op, dc).Put("/devices/{addr}/channels/{no}/data-points/{param}/value",
					handlers.PutDataPointValue(d.Devices, d.DPWriter))
				// Per-channel operator overrides: hidden / locked. Always
				// mounted; PutChannelFlags returns 503 when there is no durable
				// store/overlay, GetChannelFlags reads the live channel.
				pr.With(dc).Get("/devices/{addr}/channels/{no}/flags",
					handlers.GetChannelFlags(d.Devices))
				pr.With(op, dc).Put("/devices/{addr}/channels/{no}/flags",
					handlers.PutChannelFlags(d.Devices, d.ChannelFlags, d.ChannelFlagsOverlay, d.AuditRecorder))
				// Custom data points.
				pr.With(dc).Get("/devices/{addr}/cdps",
					handlers.ListCustomDataPoints(d.Devices, d.Labels))
				pr.With(dc).Get("/devices/{addr}/cdps/{name}",
					handlers.GetCustomDataPoint(d.Devices))
				pr.With(op, dc).Post("/devices/{addr}/cdps/{name}/{operation}",
					handlers.InvokeCustomDataPoint(d.Devices, d.CustomDPWriter))
				// Calculated data points.
				pr.With(dc).Get("/devices/{addr}/channels/{no}/calc-dps",
					handlers.ListCalculatedDataPoints(d.Devices, d.Labels))
				pr.With(dc).Get("/devices/{addr}/channels/{no}/calc-dps/{name}",
					handlers.GetCalculatedDataPoint(d.Devices, d.Labels))
				// Week-profile metadata (read-only; full schedule data via schedule routes).
				pr.With(dc).Get("/devices/{addr}/channels/{no}/week_profile",
					handlers.GetWeekProfile(d.Devices))
				// Write half of the schedule_enabled map: toggle one target
				// channel's week-program participation.
				pr.With(op, dc).Put("/devices/{addr}/channels/{no}/week_profile/channel-locks/{key}",
					handlers.PutWeekProfileChannelLock(d.Devices, d.AuditRecorder))
			}
			if d.ParameterDeterminer != nil {
				// Have the device establish one parameter itself (the MASTER
				// editor's "Determine" button). It starts a calibration run,
				// so it takes the role of a paramset write; it sends no value,
				// so it takes no edit-lock token.
				pr.With(op, dc).Post("/devices/{addr}/channels/{no}/paramsets/{key}/determine",
					handlers.DetermineParameter(d.ParameterDeterminer))
			}
			if d.UISchema != nil {
				pr.With(dc).Get("/devices/{addr}/channels/{no}/ui-schema", handlers.UISchemaHandler(d.UISchema))
			}
			// Export and import are always mounted so the spec-documented
			// 503 service_unready response is reachable when the backend
			// is not wired. A nil ConfigExport makes both handlers return
			// 503 via their internal nil-guard.
			pr.With(dc).Get("/devices/{addr}/channels/{no}/config/export",
				handlers.ExportChannelConfig(d.ConfigExport, d.ConfigChannelMeta))
			pr.With(op, dc).Post("/devices/{addr}/channels/{no}/config/import",
				handlers.ImportChannelConfig(d.ConfigExport, d.EditSessions))
			// A nil DefinitionExport makes the handler return 503 via its
			// internal nil-guard.
			pr.With(dc).Get("/devices/{addr}/export-definition",
				handlers.ExportDeviceDefinition(d.DefinitionExport))
			if d.Links != nil {
				pr.Get("/links", handlers.ListAllLinks(d.Links))
				pr.With(dc).Get("/devices/{addr}/links", handlers.ListLinks(d.Links))
				pr.With(op, dc).Post("/devices/{addr}/links/test", handlers.TestLinkAtDevice(d.Links))
				pr.With(op, dc).Post("/devices/{addr}/links", handlers.AddLink(d.Links))
				pr.With(op, dc).Patch("/devices/{addr}/links", handlers.UpdateLink(d.Links))
				pr.With(op, dc).Delete("/devices/{addr}/links", handlers.RemoveLink(d.Links))
				pr.With(dc).Get("/devices/{addr}/channels/{no}/linkable-channels",
					handlers.LinkableChannels(d.Links))
			}
			if d.Schedules != nil {
				pr.With(dc).Get("/devices/{addr}/channels/{no}/schedule",
					handlers.GetSchedule(d.Schedules))
				pr.With(op, dc).Put("/devices/{addr}/channels/{no}/schedule",
					handlers.PutSchedule(d.Schedules))
				pr.With(op, dc).Post("/devices/{addr}/channels/{no}/schedule/active-profile",
					handlers.PostActiveProfile(d.Schedules))
				// Device-level convenience routes resolve the schedule
				// Channel automatically.
				pr.With(dc).Get("/devices/{addr}/schedule",
					handlers.GetScheduleAuto(d.Schedules))
				pr.With(op, dc).Put("/devices/{addr}/schedule",
					handlers.PutScheduleAuto(d.Schedules))
				pr.With(op, dc).Post("/devices/{addr}/schedule/active-profile",
					handlers.PostActiveProfileAuto(d.Schedules))
				// Fleet-wide schedule overview — the counterpart to
				// GET /links. Read-only, so no operator gate.
				pr.Get("/schedules", handlers.ListSchedules(d.Schedules))
				// Copy the whole device schedule to another device
				// (channels auto-resolved on both sides).
				pr.With(op, dc).Post("/devices/{addr}/schedules/copy",
					handlers.PostCopySchedule(d.Schedules))
				// Copy a single climate profile from the source channel /
				// profile to a target channel / profile.
				pr.With(op, dc).Post("/devices/{addr}/channels/{no}/week_profile/copy",
					handlers.PostCopyProfile(d.Schedules))
			}
			if d.Audit != nil {
				// The change-log can expose subjects, device addresses and
				// operator actions across every central, so it is admin-only —
				// a viewer / operator identity must not read it.
				pr.With(admin).Get("/audit", handlers.ListAudit(d.Audit, d.Devices))
				// One device's history, for whoever may change the device.
				pr.With(op, dc).Get("/devices/{addr}/audit", handlers.ListDeviceAudit(d.Audit, d.Devices))
			}
			if d.RecordingOverrides != nil {
				pr.Get("/measurements/recording", handlers.GetRecordingOverride(d.RecordingOverrides))
				pr.With(op).Put("/measurements/recording", handlers.PutRecordingOverride(d.RecordingOverrides, d.AuditRecorder))
			}
			if d.DeviceAdmin != nil {
				pr.With(admin, dc).Delete("/devices/{addr}", handlers.DeleteDevice(d.DeviceAdmin))
				pr.With(op, dc).Patch("/devices/{addr}", handlers.PatchDevice(d.DeviceAdmin))
				pr.With(op, dc).Patch("/devices/{addr}/channels/{no}", handlers.PatchChannel(d.DeviceAdmin))
				pr.With(op, dc).Post("/devices/{addr}/accept", handlers.AcceptInboxDevice(d.DeviceAdmin))
				pr.With(op, dc).Post("/devices/{addr}/release", handlers.ReleaseDevice(d.DeviceAdmin))
				pr.With(op, dc).Post("/devices/{addr}/firmware/update", handlers.UpdateDeviceFirmware(d.DeviceAdmin))
				pr.With(admin, dc).Post("/devices/{addr}/config/restore", handlers.RestoreDeviceConfig(d.DeviceAdmin))
				pr.With(admin, dc).Post("/devices/{addr}/config/cache-clear", handlers.ClearDeviceConfigCache(d.DeviceAdmin))
				pr.With(admin, dc).Post("/devices/{addr}/rf-interface", handlers.AssignRFInterface(d.DeviceAdmin))
			}
			// Mounted on its own dep, not DeviceAdmin: the handler answers
			// 503 for a nil service, and gating it on an unrelated facade
			// would silently drop the route when only DeviceAdmin is absent.
			pr.With(admin, dc).Post("/devices/{addr}/config/repair", handlers.RepairDeviceConfig(d.ConfigRepair))
			if d.DeviceReplacer != nil {
				pr.With(dc).Get("/devices/{addr}/replace-candidates", handlers.GetDeviceReplaceCandidates(d.DeviceReplacer))
				pr.With(admin, dc).Post("/devices/{addr}/replace", handlers.PostDeviceReplace(d.DeviceReplacer))
			}
			if d.DeviceCommunicationTest != nil {
				pr.With(op, dc).Post("/devices/{addr}/test", handlers.TestDeviceCommunication(d.DeviceCommunicationTest))
			}
			if d.DeviceTeam != nil {
				pr.With(dc).Get("/devices/{addr}/channels/{no}/team-candidates", handlers.GetDeviceTeamCandidates(d.DeviceTeam))
				pr.With(op, dc).Put("/devices/{addr}/channels/{no}/team", handlers.SetDeviceChannelTeam(d.DeviceTeam))
			}
			if d.FirmwareRefresher != nil {
				pr.With(op).Post("/devices/firmware/refresh", handlers.RefreshFirmwareData(d.FirmwareRefresher))
			}
			if d.DeviceInstallMode != nil {
				pr.With(op, dc).Post("/devices/{addr}/install-mode", handlers.PostDeviceInstallMode(d.DeviceInstallMode))
			}
			// Always mounted (admin): when TLS is not configured the
			// handler returns the documented 503 "TLS not enabled" via its
			// nil-service guard, rather than a 404 from an absent route.
			pr.With(admin).Post("/admin/tls/certificate", handlers.UploadTLSCertificate(d.TLSCert, d.AuditRecorder))
			// Room / function (Gewerk) entity CRUD. CCU writes, so
			// operator-gated; the read-only GET /rooms + /functions
			// stay open above.
			if d.RoomFunctionAdmin != nil {
				pr.With(op).Post("/rooms", handlers.CreateRoom(d.RoomFunctionAdmin, d.AuditRecorder))
				pr.With(op).Patch("/rooms/{name}", handlers.RenameRoom(d.RoomFunctionAdmin, d.AuditRecorder))
				pr.With(op).Delete("/rooms/{name}", handlers.DeleteRoom(d.RoomFunctionAdmin, d.AuditRecorder))
				pr.With(op).Post("/functions", handlers.CreateFunction(d.RoomFunctionAdmin, d.AuditRecorder))
				pr.With(op).Patch("/functions/{name}", handlers.RenameFunction(d.RoomFunctionAdmin, d.AuditRecorder))
				pr.With(op).Delete("/functions/{name}", handlers.DeleteFunction(d.RoomFunctionAdmin, d.AuditRecorder))
			}
			if d.TaxonomyAdmin != nil {
				pr.With(op).Post("/taxonomy/{central}/{enum}/nodes", handlers.CreateTaxonomyNode(d.TaxonomyAdmin))
				pr.With(op).Patch("/taxonomy/{central}/{enum}/nodes", handlers.UpdateTaxonomyNode(d.TaxonomyAdmin))
				pr.With(op).Delete("/taxonomy/{central}/{enum}/nodes", handlers.DeleteTaxonomyNode(d.TaxonomyAdmin))
			}
			// Area (room grouping) entity CRUD + room-assignment replace.
			// Local SQLite writes, so operator-gated; the read-only GET
			// /areas stays open above.
			if d.Areas != nil {
				pr.With(op).Post("/areas", handlers.CreateArea(d.Areas, d.AuditRecorder))
				pr.With(op).Put("/areas/{id}", handlers.PutArea(d.Areas, d.AuditRecorder))
				pr.With(op).Delete("/areas/{id}", handlers.DeleteArea(d.Areas, d.AuditRecorder))
				pr.With(op).Put("/areas/{id}/rooms", handlers.PutAreaRooms(d.Areas, d.AuditRecorder))
			}
			if d.RefreshDevices != nil {
				pr.With(op).Post("/devices/refresh", handlers.RefreshDevices(d.RefreshDevices))
			}
			if d.Reloader != nil {
				pr.With(op, dc).Post("/devices/{addr}/reload", handlers.ReloadDevice(d.Reloader))
				pr.With(op, dc).Post("/devices/{addr}/channels/{no}/reload",
					handlers.ReloadChannel(d.Reloader))
			}
			if d.CentralLinks != nil {
				pr.With(dc).Get("/devices/{addr}/central-links", handlers.GetCentralLinksStatus(d.CentralLinks))
				pr.With(op, dc).Post("/devices/{addr}/central-links", handlers.CreateCentralLinks(d.CentralLinks))
				pr.With(op, dc).Delete("/devices/{addr}/central-links", handlers.DeleteCentralLinks(d.CentralLinks))
			}
			if d.Incidents != nil {
				pr.Get("/incidents", handlers.ListIncidents(d.Incidents))
			}
			if d.Diagnoses != nil {
				pr.Get("/diagnoses", handlers.ListDiagnoses(d.Diagnoses))
			}
			if d.DiagnosticReports != nil {
				pr.With(admin).Get("/diagnostic-reports", handlers.ListDiagnosticReports(d.DiagnosticReports))
				pr.With(admin).Post("/diagnostic-reports", handlers.CutDiagnosticReport(d.DiagnosticReports))
				pr.With(admin).Get("/diagnostic-reports/{report}", handlers.GetDiagnosticReport(d.DiagnosticReports))
			}
			if d.IncidentsAdmin != nil {
				// Admin-gated to match the published contract: assets/openapi.yaml
				// declares DELETE /incidents `openIdConnect: [admin]`. Clearing
				// the incident history is irreversible, so enforcement follows the
				// spec.
				pr.With(admin).Delete("/incidents", handlers.DeleteIncidents(d.IncidentsAdmin, d.AuditRecorder))
			}
			if d.Alarm != nil {
				// Alarm-panel surface: reads authenticate, every mutation
				// gates on the operator role (mirrors the alarm_panel WS
				// command roles). Nil Alarm leaves the whole tree unmounted.
				pr.Get("/alarm/state", handlers.AlarmState(d.Alarm))
				pr.Get("/alarm/zones", handlers.ListAlarmZones(d.Alarm))
				pr.With(op).Post("/alarm/zones", handlers.CreateAlarmZone(d.Alarm, d.AuditRecorder))
				pr.Get("/alarm/zones/{id}", handlers.GetAlarmZone(d.Alarm))
				pr.With(op).Put("/alarm/zones/{id}", handlers.PutAlarmZone(d.Alarm, d.AuditRecorder))
				pr.With(op).Delete("/alarm/zones/{id}", handlers.DeleteAlarmZone(d.Alarm, d.AuditRecorder))
				pr.Get("/alarm/zones/{id}/sensors", handlers.ListAlarmZoneSensors(d.Alarm))
				pr.With(op).Put("/alarm/zones/{id}/sensors", handlers.PutAlarmZoneSensors(d.Alarm, d.AuditRecorder))
				pr.Get("/alarm/zones/{id}/outputs", handlers.ListAlarmZoneOutputs(d.Alarm))
				pr.With(op).Put("/alarm/zones/{id}/outputs", handlers.PutAlarmZoneOutputs(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/zones/{id}/arm", handlers.ArmAlarmZone(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/zones/{id}/disarm", handlers.DisarmAlarmZone(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/zones/{id}/silence", handlers.SilenceAlarmZone(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/zones/{id}/acknowledge", handlers.AcknowledgeAlarmZone(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/silence-all", handlers.SilenceAllAlarmZones(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/zones/{id}/reset-motion", handlers.ResetAlarmZoneMotion(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/reset-motion", handlers.ResetAllAlarmMotion(d.Alarm, d.AuditRecorder))
				pr.Get("/alarm/triggered-motion", handlers.ListAlarmTriggeredMotion(d.Alarm))
				pr.Get("/alarm/zones/{id}/readiness", handlers.GetAlarmZoneReadiness(d.Alarm))
				pr.Get("/alarm/journal", handlers.ListAlarmJournal(d.Alarm))
				pr.Get("/alarm/incidents", handlers.ListAlarmIncidents(d.Alarm))
				pr.Get("/alarm/incidents/{id}", handlers.GetAlarmIncident(d.Alarm))
				pr.Get("/alarm/panels", handlers.ListAlarmPanels(d.Alarm))
				pr.With(op).Post("/alarm/zones/{id}/walktest/start", handlers.StartAlarmWalkTest(d.Alarm, d.AuditRecorder))
				pr.With(op).Post("/alarm/zones/{id}/walktest/stop", handlers.StopAlarmWalkTest(d.Alarm, d.AuditRecorder))
				pr.Get("/alarm/zones/{id}/walktest", handlers.GetAlarmWalkTestStatus(d.Alarm))
				pr.Get("/alarm/output-candidates", handlers.ListAlarmOutputCandidates(d.Alarm, d.Labels))
				pr.Get("/alarm/sensor-candidates", handlers.ListAlarmSensorCandidates(d.Alarm, d.Labels))
				pr.Get("/alarm/remote-key-candidates", handlers.ListAlarmRemoteKeyCandidates(d.Alarm))
				pr.With(op).Post("/alarm/outputs/{id}/test", handlers.TestAlarmOutput(d.Alarm, d.AuditRecorder))
				// Alarm codes: reads and writes both require the operator
				// role — codes are security material, so even the list is
				// not viewer-open (notes/concepts/alarm-concept.md §11/§16). A nil
				// AlarmCodes serves these as 503.
				pr.With(op).Get("/alarm/codes", handlers.ListAlarmCodes(d.AlarmCodes))
				pr.With(op).Post("/alarm/codes", handlers.CreateAlarmCode(d.AlarmCodes, d.AuditRecorder))
				pr.With(op).Get("/alarm/codes/{id}", handlers.GetAlarmCode(d.AlarmCodes))
				pr.With(op).Put("/alarm/codes/{id}", handlers.PutAlarmCode(d.AlarmCodes, d.AuditRecorder))
				pr.With(op).Delete("/alarm/codes/{id}", handlers.DeleteAlarmCode(d.AlarmCodes, d.AuditRecorder))
			}
			// The Security & Safety domain mounts independently of the
			// alarm engine: it reports hazards and faults with or without
			// one.
			if d.Security != nil {
				pr.Get("/security", handlers.GetSecuritySnapshot(d.Security))
				pr.Get("/security/classes/{class}", handlers.GetSecurityClass(d.Security))
				pr.Get("/security/faults", handlers.ListSecurityFaults(d.Security))
				pr.With(op).Post("/security/faults/{id}/acknowledge",
					handlers.AcknowledgeSecurityFault(d.Security, d.AuditRecorder))
				pr.Get("/security/sources", handlers.ListSecuritySources(d.Security))
				pr.With(op).Put("/security/sources/{ref}",
					handlers.PutSecuritySourceOverride(d.Security, d.AuditRecorder))
			}
			if d.SystemStatus != nil {
				pr.Get("/system/status", handlers.ListSystemStatus(d.SystemStatus))
			}
			// The entity-name catalogue is plain daemon vocabulary: no
			// central, no device, nothing installation-specific, so it sits
			// outside every domain group and needs no role beyond a session.
			pr.Get("/i18n/entities", handlers.EntityNames(d.EntityNames))
			pr.Get("/system/ccu", handlers.SystemCCU(d.SystemCCU))
			// The feature catalog is shipped data like the entity names:
			// nothing installation-specific, so a session is enough.
			pr.Get("/system/feature-catalog", handlers.FeatureCatalog())
			// Reboot one CCU host. Admin-gated like DELETE /devices; the
			// handler serves 503 when d.CCUReboot is nil (bridge unwired).
			pr.With(admin, middleware.CentralScope).Post("/system/ccu/{central}/reboot", handlers.PostCCUReboot(d.CCUReboot, d.AuditRecorder))
			// Astro reference position. Admin-gated: it moves every
			// sunrise/sunset time the CCU computes, for its own programs
			// as well as the weekly profiles this daemon edits.
			pr.With(admin, middleware.CentralScope).Put("/system/ccu/{central}/position", handlers.PutCCUPosition(d.CCUPosition, d.AuditRecorder))
			// Host power and boot mode. All three take the CCU out of
			// normal service, so they sit next to the reboot: admin-gated,
			// audited, and confirmed in the UI before dispatch.
			pr.With(admin, middleware.CentralScope).Post("/system/ccu/{central}/poweroff", handlers.PostCCUPoweroff(d.CCUHostActions, d.AuditRecorder))
			pr.With(admin, middleware.CentralScope).Post("/system/ccu/{central}/safe-mode", handlers.PostCCUSafeMode(d.CCUHostActions, d.AuditRecorder))
			pr.With(admin, middleware.CentralScope).Post("/system/ccu/{central}/recovery-mode", handlers.PostCCURecoveryMode(d.CCUHostActions, d.AuditRecorder))
			// The device firmware files a CCU stores. Admin-gated throughout,
			// like the WebUI page they stand for.
			pr.With(admin, middleware.CentralScope).Get("/device-firmware/{central}", handlers.ListDeviceFirmwareFiles(d.DeviceFirmwareFiles))
			pr.With(admin, middleware.CentralScope).Post("/device-firmware/{central}", handlers.UploadDeviceFirmwareFile(d.DeviceFirmwareFiles))
			pr.With(admin, middleware.CentralScope).Get("/device-firmware/{central}/downloads", handlers.ListDeviceFirmwareOffers(d.DeviceFirmwareFiles))
			pr.With(admin, middleware.CentralScope).Post("/device-firmware/{central}/downloads", handlers.DownloadDeviceFirmwareFile(d.DeviceFirmwareFiles))
			pr.With(admin, middleware.CentralScope).Delete("/device-firmware/{central}/{id}", handlers.DeleteDeviceFirmwareFile(d.DeviceFirmwareFiles))
			pr.With(admin, middleware.CentralScope).Get("/device-firmware/{central}/{id}/changelog", handlers.GetDeviceFirmwareChangelog(d.DeviceFirmwareFiles))
			pr.With(admin).Post("/system/firmware/download", handlers.PostSystemFirmwareDownload(d.FirmwareDownload, d.AuditRecorder))
			// Add-on self-update (ADR 0057). GET always answers 200 (a nil
			// d.AddonUpdate reports supported:false) — mounted unconditionally
			// so the SPA can distinguish "unsupported platform" from "old
			// daemon / misrouted proxy" without a 404. The check/install
			// verbs answer 404 themselves when unsupported.
			pr.Get("/system/addon-update", handlers.GetAddonUpdate(d.AddonUpdate))
			pr.With(op).Post("/system/addon-update/check", handlers.PostAddonUpdateCheck(d.AddonUpdate))
			pr.With(op).Post("/system/addon-update/install", handlers.PostAddonUpdateInstall(d.AddonUpdate, d.AuditRecorder))
			// Read-only heating-group listing (one entry per central).
			pr.Get("/groups", handlers.ListGroups(d.Groups))
			// Heating-group administration through the central's
			// heating-group port.
			// The type / suitable-member helpers are reads; create / edit /
			// delete are admin-gated and audited.
			pr.Get("/groups/types", handlers.ListGroupTypes(d.GroupsWriter))
			pr.Get("/groups/suitable-members", handlers.ListSuitableMembers(d.GroupsWriter))
			pr.With(admin).Post("/groups", handlers.CreateGroup(d.GroupsWriter))
			pr.With(admin).Put("/groups/{id}", handlers.UpdateGroup(d.GroupsWriter))
			pr.With(admin).Delete("/groups/{id}", handlers.DeleteGroup(d.GroupsWriter))
			// Persistent "restart required" status for the SPA banner.
			pr.Get("/system/restart-pending", handlers.GetRestartPending(d.RestartPending))
			// Config fields changed since the daemon started.
			pr.Get("/system/config-changes", handlers.GetConfigChanges(d.ConfigChanges))
			if d.LogLevels != nil {
				pr.Get("/diagnostics/log-levels", handlers.ListLogLevels(d.LogLevels))
				pr.With(admin).Put("/diagnostics/log-levels/{path}", handlers.PutLogLevel(d.LogLevels, d.AuditRecorder))
				pr.With(admin).Delete("/diagnostics/log-levels/{path}", handlers.DeleteLogLevel(d.LogLevels, d.AuditRecorder))
			}
			if d.LogDefaultLevel != nil {
				pr.Get("/diagnostics/log-level", handlers.GetDefaultLogLevel(d.LogDefaultLevel))
				pr.With(admin).Put("/diagnostics/log-level", handlers.PutDefaultLogLevel(d.LogDefaultLevel, d.AuditRecorder))
			}
			if d.LogFeed != nil {
				pr.With(admin).Get("/diagnostics/logs", handlers.ListLogs(d.LogFeed))
				pr.With(admin, bound).Get("/diagnostics/logs/stream", handlers.StreamLogs(d.LogFeed))
			}
			if d.Introspect != nil {
				pr.With(admin).Get("/diagnostics/reliability", handlers.DiagnosticsReliability(d.Introspect))
				pr.With(admin, bound).Get("/diagnostics/eventbus/tap", handlers.DiagnosticsEventBusTap(d.Introspect))
			}
			if d.RSSIInfo != nil {
				pr.With(admin).Get("/diagnostics/rssi", handlers.DiagnosticsRSSI(d.RSSIInfo))
			}
			if d.RSSIMatrix != nil {
				pr.With(admin).Get("/diagnostics/rssi/matrix", handlers.DiagnosticsRSSIMatrix(d.RSSIMatrix))
				pr.With(admin).Get("/diagnostics/rssi/receiver-proposal", handlers.ReceiverProposalHandler(d.RSSIMatrix))
			}
			// Mounted unconditionally: an empty list is the answer this
			// endpoint exists to be able to give (ADR 0065), so a nil
			// reader must not turn into a 404 that reads as "this daemon
			// does not have the feature".
			pr.With(admin).Get("/diagnostics/wiring", handlers.DiagnosticsWiring(d.WiringManifest))
			// Composite diagnostics dump — single artefact for support /
			// agent escalation. Anonymises by default; pass
			// ?anonymize=0 explicitly for raw output.
			diagDeps := handlers.DiagnosticsDeps{
				Health:         d.Health,
				HealthExt:      d.HealthExtras,
				Interfaces:     d.Interfaces,
				Incidents:      d.Incidents,
				SystemStatus:   d.SystemStatus,
				LogLevels:      d.LogLevels,
				KnownCentrals:  d.KnownCentrals,
				HealthGauges:   d.HealthGauges,
				CentralMetrics: d.CentralMetrics,
			}
			pr.With(admin).Get("/diagnostics", handlers.Diagnostics(diagDeps))
			if d.StartupCapture != nil {
				pr.With(admin).Get("/system/startup-capture", handlers.GetStartupCapture(d.StartupCapture))
				pr.With(admin).Put("/system/startup-capture", handlers.PutStartupCapture(d.StartupCapture, d.AuditRecorder))
			}
			if d.EnableRestartEndpoint {
				pr.With(admin).Post("/system/restart", handlers.Restart(d.AuditRecorder))
			}
			if d.Capture != nil {
				pr.With(admin).Post("/diagnostics/capture", handlers.StartCapture(d.Capture, d.AuditRecorder))
				pr.With(admin).Get("/diagnostics/capture", handlers.ListCaptures(d.Capture))
				pr.With(admin).Get("/diagnostics/capture/{id}", handlers.GetCapture(d.Capture))
				pr.With(admin).Post("/diagnostics/capture/{id}/stop", handlers.StopCapture(d.Capture, d.AuditRecorder))
				pr.With(admin).Get("/diagnostics/capture/{id}/download", handlers.DownloadCapture(d.Capture))
			}
			if d.RPCRecorder != nil {
				pr.With(admin).Post("/diagnostics/rpc-recording", handlers.StartRPCRecording(d.RPCRecorder, d.AuditRecorder))
				pr.With(admin).Post("/diagnostics/rpc-recording/stop", handlers.StopRPCRecording(d.RPCRecorder, d.AuditRecorder))
				pr.With(admin).Get("/diagnostics/rpc-recording", handlers.ListRPCRecordings(d.RPCRecorder))
				pr.With(admin, middleware.CentralScope).Get("/diagnostics/rpc-recording/{central}/download", handlers.DownloadRPCRecording(d.RPCRecorder))
			}
			if d.Metrics != nil {
				pr.Get("/metrics", handlers.MetricsHandler(d.Metrics))
			}
			// Values-cache endpoints — mounted unconditionally, each handler
			// answering 503 service_unready while its dependency is nil, so
			// `persistence.values_cache.enabled: false` surfaces as the
			// documented "cache feature disabled" response
			// (assets/openapi.yaml) rather than as a 404 indistinguishable
			// from a wrong URL. Same rationale as the node routes below.
			pr.With(admin).Get("/admin/values-cache/stats", handlers.GetValuesCacheStats(d.ValuesCache))
			pr.With(admin).Post("/admin/values-cache/reset", handlers.ResetValuesCacheGlobal(d.ValuesCache))
			pr.With(admin, dc).Post("/devices/{addr}/values-cache/reset", handlers.ResetValuesCacheDevice(d.ValuesCache, d.DeviceLookup))

			// The node page family's API (go-fabric-ui): status, fabrics,
			// pairing, endpoints, sessions, mDNS, compatibility, the trace,
			// the exposure selection, maintenance and the event stream under
			// /node/…. fabricui gates its own routes, every write and the
			// reads that are not for everybody (GET /node/pairing, which hands
			// out a passcode, among them), through Options.Admin — the per-request form of the admin gate
			// above — and answers 503 service_unready for a route whose
			// dependency the composition root left nil, so a disabled bridge
			// surfaces cleanly rather than as 404. The handler's own SSE
			// stream (GET /node/stream) is mounted for the contract's sake;
			// loom's SPA reads the same events from the WebSocket hub, which
			// the composition root feeds from Options.Events, because the
			// request timeout above would end a stream after one period.
			pr.Mount("/node", nodeUIHandler(d))
			// Visibility / un-ignore endpoints — power-user surface that
			// promotes otherwise-hidden parameters to first-class data
			// points. See notes/concepts/ui/unignore-concept.md.
			pr.Get("/visibility/unignore", handlers.ListVisibilityUnIgnore(d.VisibilityCentralLister, d.VisibilityUnIgnoreStore))
			pr.With(admin).Put("/visibility/unignore", handlers.UpdateVisibilityUnIgnore(d.VisibilityUnIgnoreStore, d.VisibilityRegistryLoader, d.MatterAuditRecorder))
			pr.Get("/visibility/unignore/candidates", handlers.ListVisibilityUnIgnoreCandidates(d.VisibilityCentralLister, d.VisibilityCandidateProvider, d.Labels))
			if d.Backup != nil {
				pr.With(admin).Post("/backups", handlers.TriggerBackup(d.Backup))
				// The listing is admin-gated like every other backup route:
				// it names each archive's id, size, timestamp and owning CCU,
				// which enumerates the fleet's backup history and hands any
				// authenticated user the id a download or restore addresses.
				pr.With(admin).Get("/backups", handlers.ListBackups(d.Backup))
				// Where the archives live. Admin-gated with the rest of the
				// surface: it names a filesystem path on the host.
				pr.With(admin).Get("/backups/storage", handlers.BackupStorageInfo(d.Backup))
				// Importing an operator-supplied archive. Admin-gated like
				// the trigger: what is imported here can later overwrite a
				// CCU's entire configuration.
				pr.With(admin).Post("/backups/upload", handlers.UploadBackup(d.BackupUpload, d.AuditRecorder))
				// How a triggered backup is going. The trigger answers before
				// the archive exists and names this address.
				pr.With(admin).Get("/backups/{id}", handlers.GetBackup(d.Backup))
				pr.With(admin).Get("/backups/{id}/download", handlers.DownloadBackup(d.Backup))
				// Deleting a stored archive. Admin-gated and audited: it is
				// unrecoverable, and the archive may be the only copy of a
				// CCU's configuration the daemon holds.
				pr.With(admin).Delete("/backups/{id}", handlers.DeleteBackup(d.Backup, d.AuditRecorder))
				pr.With(admin).Post("/backups/{id}/restore", handlers.RestoreBackup(d.Backup))
			}
			if d.Paramsets != nil {
				pr.With(dc).Get("/devices/{addr}/paramsets/{key}", handlers.GetParamset(d.Paramsets))
				pr.With(op, dc).Put("/devices/{addr}/paramsets/{key}", handlers.PutParamset(d.Paramsets, d.EditSessions))
				pr.With(dc).Get("/devices/{addr}/paramsets/{key}/apply-targets", handlers.GetParamsetApplyTargets(d.ParamsetApply))
				pr.With(op, dc).Post("/devices/{addr}/paramsets/{key}/apply-to", handlers.ApplyParamsetToChannels(d.ParamsetApply, d.EditSessions))
				pr.With(dc).Get("/devices/{addr}/link-ps/{peer}", handlers.GetLinkParamset(d.Paramsets))
				pr.With(op, dc).Put("/devices/{addr}/link-ps/{peer}", handlers.PutLinkParamset(d.Paramsets, d.EditSessions))
			}
			if d.Hub != nil {
				pr.Get("/programs", handlers.ListPrograms(d.Hub))
				pr.Get("/programs/{id}", handlers.GetProgram(d.Hub))
				pr.With(op).Post("/programs/{id}/execute", handlers.ExecuteProgram(d.Hub))
				pr.With(op).Patch("/programs/{id}", handlers.SetProgramEnabled(d.Hub))
				pr.With(admin).Delete("/programs/{id}", handlers.DeleteProgram(d.Hub))
				pr.Get("/sysvars", handlers.ListSysvars(d.Hub))
				pr.With(op).Post("/sysvars", handlers.CreateSysvar(d.Hub))
				pr.Get("/sysvars/{name}", handlers.GetSysvar(d.Hub))
				pr.Get("/sysvars/{name}/usage", handlers.GetSysvarUsage(d.Hub))
				pr.With(op).Put("/sysvars/{name}", handlers.PutSysvar(d.Hub))
				pr.With(op).Patch("/sysvars/{name}", handlers.PatchSysvar(d.Hub))
				pr.With(op).Delete("/sysvars/{name}", handlers.DeleteSysvar(d.Hub))
				if d.SysvarRefresh != nil {
					// Force re-pull the sysvar catalogue from the CCU.
					pr.With(op).Post("/sysvars/fetch", handlers.FetchSysvars(d.SysvarRefresh))
				}
				pr.Get("/inbox", handlers.ListInbox(d.Hub))
				// Aggregated hub-singleton snapshot so a client hub coordinator
				// can be built from a single fetch (alarm/service messages,
				// inbox, update, metrics, connectivity, install-mode).
				pr.Get("/hub/data-points", handlers.GetHubDataPoints(d.Hub))
				pr.Get("/alarm-messages", handlers.ListAlarmMessages(d.Hub))
				pr.With(op).Post("/alarm-messages/ack-all", handlers.AckAllAlarmMessages(d.Hub))
				pr.With(op).Post("/alarm-messages/{id}/ack", handlers.AckAlarmMessage(d.Hub))
				pr.Get("/service-messages", handlers.ListServiceMessages(d.Hub))
				// Operator-tier, like its unsuppress sibling: the suppressed
				// list is the record of which faults an operator chose to
				// silence, and the published contract has always declared it
				// operator-scoped.
				pr.With(op).Get("/service-messages/suppressed", handlers.ListSuppressedServiceMessages(d.Hub))
				pr.With(op).Post("/service-messages/ack-all", handlers.AckAllServiceMessages(d.Hub))
				pr.With(op).Post("/service-messages/unsuppress", handlers.UnsuppressServiceMessage(d.Hub))
				pr.With(op).Post("/service-messages/{id}/ack", handlers.AckServiceMessage(d.Hub))
				pr.With(op).Post("/service-messages/{id}/disable", handlers.DisableServiceMessage(d.Hub))
			}
			if d.Hub != nil {
				// Hub singletons for external clients: system-update info,
				// hub metrics, per-interface install mode.
				pr.Get("/system/update", handlers.GetSystemUpdate(d.Hub))
				pr.With(admin).Post("/system/update/install", handlers.PostSystemUpdateInstall(d.Hub, d.PreUpdateBackup, d.AuditRecorder))
				pr.Get("/system/metrics", handlers.GetHubMetrics(d.Hub))
				pr.Get("/install-mode/interfaces", handlers.GetInstallModeInterfaces(d.Hub))
				pr.With(op).Post("/install-mode/interfaces", handlers.PostInstallModeInterface(d.Hub))
				pr.With(op).Post("/install-mode/search", handlers.PostInstallModeSearch(d.InstallModeSearch))
			}
			if d.Interfaces != nil {
				pr.Get("/interfaces", handlers.ListInterfaces(d.Interfaces))
				pr.Get("/interfaces/{id}", handlers.GetInterface(d.Interfaces))
				pr.With(admin).Post("/interfaces/{id}/reconnect", handlers.ReconnectInterface(d.Interfaces))
			}
			pr.Get("/snapshot", handlers.Snapshot(handlers.SnapshotDeps{
				Devices:    d.Devices,
				Hub:        d.Hub,
				Interfaces: d.Interfaces,
				Labels:     d.Labels,
			}))

			// Live-edit config endpoints. ConfigAdmin / UserAdmin /
			// TokenAdmin / CentralAdmin gate independently — the SPA
			// disables individual editors when the matching service
			// is nil (the schema endpoint is always available so the
			// Settings page can render at least the read-only view).
			pr.Get("/config/schema", handlers.GetConfigSchema())
			if d.ConfigAdmin != nil {
				// The reads are admin-gated like the writes: the assembled
				// config names every CCU host, the broker URL, the OIDC
				// issuer and the callback ports. Secrets are masked, the
				// topology they describe is not.
				pr.With(admin).Get("/config/effective", handlers.GetEffectiveConfig(d.ConfigAdmin))
				pr.With(admin).Get("/config/sections/{section}", handlers.GetConfigSection(d.ConfigAdmin))
				pr.With(admin).Put("/config/sections/{section}", handlers.PutConfigSection(d.ConfigAdmin, d.AuditRecorder, d.SectionApplier))
				pr.With(admin).Delete("/config/sections/{section}", handlers.DeleteConfigSection(d.ConfigAdmin, d.AuditRecorder))
				// Per-field reset: revert a single config field to its default.
				pr.With(admin).Delete("/config/fields/{path}", handlers.ResetConfigField(d.ConfigAdmin, d.AuditRecorder))
				// Surface profiles. The GET is open to every authenticated
				// identity because the navigation itself reads it; only the
				// editor's write needs admin.
				pr.Get("/ui/surfaces", handlers.GetUISurfaces(d.ConfigAdmin, d.CentralCounter))
				pr.Get("/ui/editor-component", handlers.GetEditorComponent(d.EditorComponent))
				pr.With(admin).Put("/ui/surfaces",
					handlers.PutUISurfaces(d.ConfigAdmin, d.AuditRecorder, d.CentralCounter))
			}
			if d.UserAdmin != nil {
				pr.With(admin).Get("/users", handlers.ListUsersV2(d.UserAdmin))
				pr.With(admin).Post("/users", handlers.CreateUser(d.UserAdmin, d.AuditRecorder))
				pr.With(admin).Patch("/users/{subject}", handlers.UpdateUser(d.UserAdmin, d.AuditRecorder, d.SessionRevoker, d.TokenPurger))
				pr.With(admin).Delete("/users/{subject}", handlers.DeleteUser(d.UserAdmin, d.AuditRecorder, d.SessionRevoker, d.TokenPurger))
			}
			if d.TokenAdmin != nil {
				pr.With(admin).Get("/auth/tokens/v2", handlers.ListTokensV2(d.TokenAdmin))
				pr.With(admin).Post("/auth/tokens/v2", handlers.CreateTokenAdmin(d.TokenAdmin, d.AuditRecorder))
				pr.With(admin).Delete("/auth/tokens/v2/{fingerprint}",
					handlers.DeleteTokenAdmin(d.TokenAdmin, d.AuditRecorder, d.TokenSockets))
			}
			if d.CentralAdmin != nil {
				pr.Get("/centrals", handlers.ListCentrals(d.CentralAdmin))
				// Discovery routes register the static `discovered` segment
				// before the `{name}` param so chi resolves them unambiguously.
				if d.Discovery != nil {
					// Admin-tier like the ignore/unignore siblings below. Every
					// field these two return is a CCU network coordinate —
					// serial, host, suggested host — so masking them for a
					// viewer would leave an empty list rather than a narrowed
					// one, and the only thing the list is for is adding a CCU,
					// which is an admin action anyway.
					pr.With(admin).Get("/centrals/discovered", handlers.ListDiscoveredCCUs(d.Discovery))
					pr.With(admin).Get("/centrals/discovered/ignored", handlers.ListIgnoredCCUs(d.Discovery))
					pr.With(admin).Post("/centrals/discovered/{serial}/ignore", handlers.IgnoreDiscoveredCCU(d.Discovery))
					pr.With(admin).Delete("/centrals/discovered/{serial}/ignore", handlers.UnignoreDiscoveredCCU(d.Discovery))
				}
				pr.Get("/centrals/{name}", handlers.GetCentral(d.CentralAdmin))
				if d.Onboarding != nil {
					pr.With(admin).Post("/centrals/probe", handlers.ProbeCentral(d.Onboarding))
					pr.With(admin).Post("/centrals/pairing", handlers.StartCentralPairing(d.Onboarding))
					pr.With(admin).Get("/centrals/pairing/{id}", handlers.CentralPairingStatus(d.Onboarding))
					pr.With(admin).Delete("/centrals/pairing/{id}", handlers.CancelCentralPairing(d.Onboarding))
				}
				pr.With(admin).Post("/centrals", handlers.CreateCentral(d.CentralAdmin, d.AuditRecorder, d.Onboarding))
				pr.With(admin).Put("/centrals/{name}", handlers.UpdateCentral(d.CentralAdmin, d.AuditRecorder, d.Onboarding))
				pr.With(admin).Delete("/centrals/{name}", handlers.DeleteCentral(d.CentralAdmin, d.AuditRecorder))
			}
			if d.MQTTReload != nil {
				pr.With(admin).Post("/admin/mqtt/reload", handlers.MQTTReload(d.MQTTReload, d.AuditRecorder))
			}
			if d.CacheReset != nil {
				pr.With(admin).Post("/admin/cache/clear", handlers.ClearCache(d.CacheReset))
			}
			if d.EditSessions != nil {
				pr.With(op).Post("/sessions/edit", handlers.OpenEditSession(d.EditSessions))
				pr.With(op).Post("/sessions/edit/heartbeat", handlers.HeartbeatEditSession(d.EditSessions))
				pr.With(op).Post("/sessions/edit/take-over", handlers.ForceCloseEditSession(d.EditSessions, d.AuditRecorder))
				pr.With(op).Delete("/sessions/edit", handlers.CloseEditSession(d.EditSessions))
			}
			if d.WSHandler != nil {
				// The connection asks the box about its credential itself, so
				// the wrapper does not.
				pr.With(endWithCredential(d.CredentialWatch, d.sessions(), d.AuthResolve, 0)).Handle("/events", d.WSHandler)
			}
		})
	})
	return r
}

// streamingPaths are the long-lived responses this router serves: the
// server-sent-event log tail, which writes for as long as an operator keeps
// the Logs view open, the NDJSON event-bus tap, which streams for the
// window the caller asked for (up to five minutes), and the NDJSON fleet
// snapshot (selected by `Accept: application/x-ndjson`), which flushes one line per interface / device /
// channel / data point / room / function / program / sysvar and can run
// well past the router-wide deadline for a large multi-CCU fleet on a
// slow or throttled connection (mobile, HA Ingress). The exemption is
// path-based like its siblings, so it also covers the plain (non-NDJSON)
// JSON snapshot response on the same path — harmless, since a normal
// response still completes on its own regardless of the deadline. The
// WebSocket route is the last of them: hijacking takes the connection off the
// server's own timeouts, but the connection ends with the request context (see
// [endWithCredential]) and so with a deadline on it.
var streamingPaths = map[string]struct{}{
	"/api/v1/diagnostics/logs/stream":  {},
	"/api/v1/diagnostics/eventbus/tap": {},
	"/api/v1/snapshot":                 {},
	"/api/v1/events":                   {},
}

// unboundedSuffixes exempt whole route families whose path carries a
// variable segment, so no exact entry in [streamingPaths] can name them.
//
// The definition export is not a stream but is unbounded for the same
// reason: it issues one getParamsetDescription per (channel, paramset)
// to the CCU, serialised, so a device with dozens of channels needs far
// more than the router-wide write timeout. Cutting it mid-way leaves the
// caller with nothing and the CCU with the radio cost already paid.
var unboundedSuffixes = []string{
	"/export-definition",
}

// isUnbounded reports whether path names a response the router-wide
// request deadline must not bound.
func isUnbounded(path string) bool {
	if _, ok := streamingPaths[path]; ok {
		return true
	}
	for _, suffix := range unboundedSuffixes {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// timeoutExceptStreaming applies the router-wide request deadline everywhere
// except the routes [isUnbounded] names.
//
// [middleware.Timeout] puts the deadline on r.Context(), and the streaming
// handler returns as soon as that context is done — so the blanket timeout
// cut a perfectly healthy live tail after d and left the browser's EventSource
// reconnecting (and re-sending its original backfill cursor) on a loop. A
// streaming response is bounded by the client hanging up, which still cancels
// the request context; it is not a request that can be given a deadline.
func timeoutExceptStreaming(d time.Duration) func(http.Handler) http.Handler {
	timeout := middleware.Timeout(d)
	return func(next http.Handler) http.Handler {
		timed := timeout(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isUnbounded(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			timed.ServeHTTP(w, r)
		})
	}
}

// clientPairingPath is where the client token pairing (ADR 0076) is mounted.
const clientPairingPath = "/api/v1/pairing"

// isClientPairingMutation reports the client-pairing mutations the CSRF
// guard lets through: the anonymous ask (POST /pairing) and the program's
// confirmation (POST /pairing/{id}/confirm) and withdrawal
// (DELETE /pairing/{id}). A program that pairs is not a browser and
// holds no CSRF cookie, so the double-submit check refused it outright.
//
// None of them rides an ambient credential, which is what the guard
// defends. A page on another site can make a browser send the ask, but cannot
// read the answer without CORS, so it never learns the poll secret or the
// code — and nothing becomes a credential until an administrator types that
// code. The other two authenticate with the poll secret in their own
// Authorization header, which a browser does not attach cross-site without a
// preflight. The admin side (/pairing-requests) stays guarded.
func isClientPairingMutation(r *http.Request) bool {
	id, ok := strings.CutPrefix(r.URL.Path, clientPairingPath+"/")
	switch r.Method {
	case http.MethodPost:
		if r.URL.Path == clientPairingPath {
			return true
		}
		var confirm bool
		id, confirm = strings.CutSuffix(id, "/confirm")
		ok = ok && confirm
	case http.MethodDelete:
	default:
		return false
	}
	return ok && id != "" && !strings.Contains(id, "/")
}

// safeIngressPrefix returns the Home Assistant Ingress proxy prefix from the
// X-Ingress-Path header (e.g. "/api/hassio_ingress/<token>"), or "" when the
// header is absent or not a local absolute path. It rejects scheme-relative
// ("//host") and backslash ("/\") forms so the value can be used to build a
// redirect target without becoming an open redirect to a foreign origin.
// The byte loop is the same guard the remote proxy applies (ingressBase in
// internal/remoteproxy/proxy.go): a browser removes TAB, CR and LF from a
// URL before resolving it, so "/<TAB>/host" is "//host" again, and the raw
// header value reaches the Location header unparsed because url.Parse
// rejects control bytes and the redirect then skips its own cleaning.
func safeIngressPrefix(r *http.Request) string {
	p := r.Header.Get("X-Ingress-Path")
	if p == "" || !strings.HasPrefix(p, "/") {
		return ""
	}
	if strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return ""
	}
	for i := range len(p) {
		if c := p[i]; c <= ' ' || c == 0x7f || c == '\\' || c == '?' || c == '#' {
			return ""
		}
	}
	return strings.TrimRight(p, "/")
}

// AssertAuthWired reports an error when d has no auth enforcement wired —
// AuthRequire is the blanket gate every protected route depends on, and a
// nil value would leave the router's role shims falling through to an
// open pass-through. The composition root calls this before serving so a
// mis-wired production build fails fast instead of silently exposing write
// routes to anonymous callers (the router's own pass-through fallback
// exists only for auth-less unit tests).
func (d Deps) AssertAuthWired() error {
	if d.AuthRequire == nil {
		return errors.New("rest: AuthRequire middleware is not wired — refusing to serve with no auth gate")
	}
	return nil
}

// nodeUIHandler mounts go-fabric-ui's node routes ([NodeAPI]) under the
// same prefix the chi group serves, so the two route tables agree on the
// full path (fabricui registers patterns with the prefix spelled out;
// chi's Mount hands the request through with its path intact). Admin is
// the router's: [Deps.IsAdmin], or the test fallback when no auth chain
// is wired.
//
// invariant: fabricui.Mount fails only on a malformed prefix or a pattern
// registered twice on the mux, both programming errors of this function.
func nodeUIHandler(d Deps) http.Handler {
	o := d.NodeUI
	o.Prefix = "/api/v1"
	o.Admin = d.IsAdmin
	if o.Admin == nil {
		open := d.RequireAdmin == nil && d.AuthRequire == nil
		o.Admin = func(*http.Request) bool { return open }
	}
	o.AllowedHosts = d.NodeAllowedHosts
	o.AllowHost = d.NodeAllowHost
	h, err := NodeAPI(o)
	if err != nil {
		panic(err)
	}
	return forwardedHost(d.NodeAllowedHosts, auditNodeWrites(d.AuditRecorder, h))
}

// forwardedHost hands go-fabric-ui the host the browser addressed when a
// reverse proxy rewrote Host to its upstream and named the original in
// X-Forwarded-Host. The module checks Host against its allowed names and an
// admin route's Origin against Host; behind such a proxy the browser's
// Origin never matches the upstream address, so every admin route — every
// node read since go-fabric-ui 0.10 — would answer 403. The WebSocket
// handler reads the header for its Origin check too, on any Host, because a
// page cannot set a header on that handshake. Here a cross-origin page
// cannot send the header without a CORS preflight the daemon refuses. A page
// that reached the daemon under a rebound name can, so the header counts only
// where Host is an address a proxy uses and such a page cannot have, see
// [upstreamHost]. With several proxies in a chain the first entry is the
// browser's.
func forwardedHost(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if xfh := r.Header.Get("X-Forwarded-Host"); xfh != "" && upstreamHost(r.Host, allowed) {
			host, _, _ := strings.Cut(xfh, ",")
			if host = strings.TrimSpace(host); host != "" {
				r2 := r.Clone(r.Context())
				r2.Host = host
				r = r2
			}
		}
		next.ServeHTTP(w, r)
	})
}

// upstreamHost reports whether host names this daemon in a way no public DNS
// name does: an IP address, a name without a dot (a container, localhost), a
// name in a zone the public DNS does not hold, or one of allowed.
func upstreamHost(host string, allowed []string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return true
	}
	for _, zone := range []string{".local", ".internal", ".home.arpa", ".localhost"} {
		if strings.HasSuffix(host, zone) {
			return true
		}
	}
	return slices.ContainsFunc(allowed, func(a string) bool { return strings.EqualFold(a, host) })
}
