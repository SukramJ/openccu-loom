// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package mcp exposes the OpenCCU-Loom domain to LLM agents over the
// Model Context Protocol, as a north-bound adapter (ADR 0025). It is a
// thin projection of the same domain the REST surface serves: every
// tool is scoped per central, reads are always available, and writes
// are registered only when the operator opts in twice (Enabled +
// AllowWrites). Authorization comes from the identity-resolve and
// role-gate middleware the composition root wraps the Streamable-HTTP
// handler in at its mount (daemon_rest_mount.go). It does not come from
// the REST listener as such — a mount that skips that wrapper is
// unauthenticated, which is why the wrapper and not the listener is
// named here. That mount gates the whole tool set at a single role, so
// the few tools whose REST twin is mounted With(admin) re-check the
// caller's role on the resolved identity themselves (callerIsAdmin).
package mcp

import (
	"context"
	"net/http"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/warnings"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// CentralLister enumerates the configured CCUs — the scoping dimension
// every central-touching tool names explicitly (ADR 0002).
type CentralLister interface {
	Names() []string
}

// DeviceLister is the read surface over the device model. It mirrors
// the REST DeviceIndex contract so both adapters project the same data.
type DeviceLister interface {
	Devices() []*device.Device
	Device(ctx context.Context, address string) (*device.Device, bool)
	// CentralOf returns the owning CCU name, or "" when the device is
	// unknown. It takes no binding: an address several CCUs repeat is
	// attributed to the first by name, so it labels listings and never
	// decides which device a call acts on.
	CentralOf(address string) string
	// HoldsDevice reports whether central is configured and whether it
	// holds the device behind address (device or channel address). It is
	// the check bindDeviceCentral runs before it binds a call.
	HoldsDevice(central, address string) (known, holds bool)
	// Released reports whether a device has finished onboarding.
	//
	// An assistant driving the daemon is a device consumer like any
	// other: a device the operator has accepted but not yet released is
	// listed here — it has to be, or there would be nothing to configure
	// — and acting on it as if it were in service is the mistake the
	// release step exists to prevent. True for a device that never
	// entered the onboarding wizard. A context bound to a central asks
	// that central alone.
	Released(ctx context.Context, address string) bool
}

// ValueWriter pushes a value to the CCU. Same contract as the REST
// DataPointWriter; only reached by the write-gated set_datapoint tool.
type ValueWriter interface {
	SetValue(
		ctx context.Context,
		address string,
		parameter hmenum.Parameter,
		value any,
		priority hmenum.CommandPriority,
	) error
}

// ParamsetService reads and writes device paramsets (MASTER / VALUES) and
// LINK paramsets keyed by a receiver/sender channel pair. The MASTER/VALUES
// half backs read_paramset / the gated write_paramset; the LINK half backs
// read_link_paramset / the gated write_link_paramset (ADR 0069). The
// production implementation, *adapter.ParamsetsDomain, already carries
// GetLinkParamset / PutLinkParamset — the same domain method the WS
// links.get_paramset / links.put_paramset handlers call — so no additional
// composition-root wiring is needed to light up the LINK half; it rides the
// existing Deps.Paramsets seam.
type ParamsetService interface {
	GetParamset(ctx context.Context, address string, key hmenum.ParamsetKey) (map[string]any, error)
	// PutParamset returns a nil report for VALUES and the post-write
	// read-back comparison for MASTER.
	PutParamset(ctx context.Context, address string, key hmenum.ParamsetKey, values map[string]any) (*interfaces.ParamsetWriteReport, error)
	// GetLinkParamset reads the LINK paramset on channelAddress keyed by
	// peerAddress. Unlike MASTER/VALUES, LINK has no fixed key string —
	// the CCU addresses it by the peer channel — so the pair is explicit.
	GetLinkParamset(ctx context.Context, channelAddress, peerAddress string) (map[string]any, error)
	// PutLinkParamset writes values to the LINK paramset on channelAddress
	// keyed by peerAddress, and reports the post-write read-back comparison.
	PutLinkParamset(ctx context.Context, channelAddress, peerAddress string, values map[string]any) (*interfaces.ParamsetWriteReport, error)
}

// HealthReader exposes the daemon's component-health view (CCU
// connectivity and subsystem status). Same contract as the REST
// HealthReader.
type HealthReader interface {
	Overall() health.Status
	Snapshot() []health.Component
	// Gauges returns the daemon's pull-gauge readings — the numeric side of
	// health that component status cannot express. An assistant diagnosing
	// "the UI feels slow" needs to tell the three latency legs apart
	// (ws.heartbeat_rtt_ms, mqtt.publish_ack_ms, the CCU's own), and a
	// component that is merely "available" says nothing about any of them.
	Gauges() map[string]float64
}

// EditLockVerifier reports whether `token` currently holds the edit
// lock for a resource `key`. It mirrors the strict edit-lock gate the
// REST `PUT /devices/{addr}/paramsets/{key}` handler (enforceEditLock)
// and the WS `paramset.put` command enforce for MASTER/LINK writes, so
// a configuration write over MCP obeys the same lock a human editor's
// open session is protected by. *handlers.EditSessions satisfies it.
// A nil verifier disables enforcement — a test-only escape hatch; the
// production mount is expected to wire the shared registry.
type EditLockVerifier interface {
	Verify(key, token string) bool
}

// EditLockManager extends [EditLockVerifier] with the operations
// open_edit_session / close_edit_session need to mint and release a
// lock. Without it, write_paramset's MASTER/LINK gate (which only ever
// consults Verify) has no MCP-side way to obtain the token it demands
// — every REST/WS session-open path is closed to an MCP-only client, so
// a MASTER write is permanently unreachable over this transport even
// though the REST and WS siblings can perform it. *handlers.EditSessions
// (internal/north/rest/handlers/session.go), the same registry REST and
// WS share, satisfies it — the production composition root wires the
// identical value it already passes as EditLocks, so no extra wiring is
// needed to light this up. A nil manager disables both the gate and the
// two session tools (test-only escape hatch).
// loom:reachable:reason="the declared type of Deps.EditLocks, which the composition root fills at cmd/openccu-loom/daemon_rest_mount.go with the shared *handlers.EditSessions registry; an interface reached through its implementation, which the analyzer's type heuristic cannot follow"
type EditLockManager interface {
	EditLockVerifier
	// Open acquires the lock for key on behalf of subject. The second
	// return is false when another live session already holds it.
	Open(key, subject string) (handlers.EditLock, bool)
	// Close releases the lock for key when token matches its current
	// holder. Returns false when the key is unheld or token does not
	// match — same semantics as [handlers.EditSessions.Close].
	Close(key, token string) bool
	// Held reports whether any live session currently holds key — same
	// semantics as [handlers.EditSessions.Held]. The multi-apply tool
	// refuses targets whose MASTER lock is held so a batch never writes
	// under someone's open edit session.
	Held(key string) bool
}

// HubResolver resolves a central's hub model by name — the seam the
// gated trigger_program tool uses to find and run a CCU program.
// *central.Registry satisfies it.
type HubResolver interface {
	HubFor(centralName string) *hub.Hub
}

// FeatureChecker reports whether a central offers a feature: nil when it
// does, a *hmerr.FeatureUnavailableError naming the reason when not.
// *central.Registry satisfies it.
type FeatureChecker interface {
	FeatureUnavailable(centralName string, k hmenum.Feature) error
}

// IncidentsReader projects the cross-central reliability incident journal —
// the same enriched, source-tagged list the REST GET /incidents handler
// serves. *adapter.IncidentsStoreReader satisfies it, so MCP and REST
// expose byte-identical incident data.
type IncidentsReader interface {
	Incidents() []hmapi.Incident
}

// DiagnosesReader reads the open diagnoses (ADR 0098) of the centrals ctx
// may see — the same open set REST GET /diagnoses serves.
// *central.Registry satisfies it.
type DiagnosesReader interface {
	OpenDiagnoses(ctx context.Context, central string) []hmevent.Diagnosis
}

// WarningsSource is the narrow facade list_warnings reads —
// *warnings.Aggregator satisfies it, so MCP and REST expose the same
// aggregate.
type WarningsSource interface {
	Active(ctx context.Context) []warnings.Warning
}

// AddonUpdateService is an alias for the narrow facade the REST addon
// self-update routes read and act through (internal/north/rest/handlers).
// get_addon_update_status only ever calls Status(); the write half
// (Check/InstallAsync) is intentionally not reached from MCP.
type AddonUpdateService = handlers.AddonUpdateService

// GroupsReader is an alias for the narrow facade GET /api/v1/groups
// reads through (internal/north/rest/handlers). It is already scoped
// to one method, so MCP reuses it directly rather than declaring a
// second copy — a daemon that wires REST's groups reader lights up
// list_groups for free.
type GroupsReader = handlers.GroupsReader

// AreaLister is the read half of [handlers.AreaAdmin] — list_areas
// needs the area roster and its room assignments, nothing else, so it
// depends on this narrower seam rather than the full CRUD facade.
// *sqlite.AreaStore satisfies it directly.
//
// loom:reachable:reason="the declared type of Deps.Areas, filled at cmd/openccu-loom/daemon_rest_mount.go with the same area service REST receives; an interface reached only by assignment, which the analyzer's type heuristic cannot follow"
type AreaLister interface {
	GetAll(ctx context.Context) ([]sqlite.AreaRow, error)
	ListAssignments(ctx context.Context) ([]sqlite.RoomAreaRow, error)
}

// InterfaceLister is the read half of [restapi.InterfaceIndex] —
// list_interfaces only ever calls Interfaces(). Reconnect is
// deliberately not projected here: it actuates the radio link, the
// same argument that keeps install-mode off the MCP surface.
//
// loom:reachable:reason="the declared type of Deps.Interfaces, filled at cmd/openccu-loom/daemon_rest_mount.go with the same interface index REST receives; an interface reached only by assignment, which the analyzer's type heuristic cannot follow"
type InterfaceLister interface {
	Interfaces() []hmapi.InterfaceState
}

// VisibilityLister is the read half of the un-ignore visibility store —
// list_hidden_parameters needs only the per-central pattern listing,
// not the write/candidate machinery the REST facade also carries.
// *sqlite.VisibilityUnIgnoreStore satisfies it directly.
//
// loom:reachable:reason="the declared type of Deps.Visibility, filled at cmd/openccu-loom/daemon_rest_mount.go with the un-ignore store; an interface reached only by assignment, which the analyzer's type heuristic cannot follow"
type VisibilityLister interface {
	List(ctx context.Context, centralName string) ([]sqlite.UnIgnoreEntry, error)
}

// LinkLister is the read seam list_links calls through — the same
// method the REST global links overview (GET /api/v1/links) uses.
//
// loom:reachable:reason="the declared type of Deps.Links, filled at cmd/openccu-loom/daemon_rest_mount.go with the links domain; an interface reached only by assignment, which the analyzer's type heuristic cannot follow"
type LinkLister interface {
	ListAllLinks(ctx context.Context, centralName, locale string) ([]hmapi.Link, error)
}

// ScheduleLister is the read seam list_schedules calls through — the
// fleet-wide schedule overview, the same method GET /api/v1/schedules
// uses.
//
// loom:reachable:reason="the declared type of Deps.Schedules, filled at cmd/openccu-loom/daemon_rest_mount.go with the schedules domain; an interface reached only by assignment, which the analyzer's type heuristic cannot follow"
type ScheduleLister interface {
	ListScheduleDevices(ctx context.Context) ([]hmapi.ScheduleDeviceSummary, error)
}

// BackupLister is the read half of [interfaces.BackupService] —
// list_backups needs nothing else, so it depends on this narrower seam
// rather than the full read/write facade. Any concrete backup service
// the composition root already wires for REST satisfies it directly.
//
// loom:reachable:reason="the Deps.Backups seam the composition root satisfies with *adapter.BackupAdapter; an interface reached only by assignment, which the analyzer's type heuristic cannot see used"
type BackupLister interface {
	List(ctx context.Context) ([]hmapi.BackupEntry, error)
}

// Deps is the wiring surface. Writer may be nil (no writes available).
// Audit may be nil (no change-log surface); when present it serves both
// the read tool (List) and records MCP-origin writes (Record).
type Deps struct {
	Centrals CentralLister
	Devices  DeviceLister
	// Projection backs get_device_projection: how one device stands on
	// the north-bound planes. Nil leaves the tool unregistered.
	Projection DeviceProjector
	Writer     ValueWriter
	Paramsets  ParamsetService
	// ParamsetApply backs list_paramset_apply_targets and the gated
	// apply_paramset_to_channels: applying one channel's MASTER values to
	// the channels whose stored MASTER description is identical — the same
	// domain service the REST apply-targets / apply-to routes call. Nil
	// leaves both tools unregistered.
	ParamsetApply interfaces.ParamsetApplyService
	// ConfigRepair backs repair_device_config — rebuilding a device's
	// stored MASTER configuration from its own descriptions, the same
	// domain service the REST config/repair route calls. Nil leaves the
	// tool unregistered.
	ConfigRepair interfaces.DeviceConfigRepairService
	// ConfigCache backs clear_device_config_cache — the BidCos
	// configuration-cache clear the REST config/cache-clear route serves.
	// Nil leaves the tool unregistered.
	ConfigCache ConfigCacheClearer
	// RSSIMatrix backs get_rssi_matrix and get_receiver_proposal — the
	// BidCos-RF pairwise reception matrix and the best-gateway dry run
	// the REST diagnostics/rssi/matrix and receiver-proposal routes
	// serve. Nil leaves both tools unregistered.
	RSSIMatrix interfaces.RSSIMatrixService
	// RFInterface backs assign_rf_interface — the BidCos-RF gateway
	// assignment the REST devices/{addr}/rf-interface route serves. Nil
	// leaves the tool unregistered.
	RFInterface RFInterfaceAssigner
	Health      HealthReader
	Hubs        HubResolver
	// Taxonomy backs get_taxonomy: every central's enum trees, the same
	// read the REST GET /taxonomy handler serves. Nil leaves the tool
	// unregistered.
	Taxonomy handlers.TaxonomySource
	// ChannelTypes names a channel type for the operator, the resolver the
	// REST device routes read their channel labels from. It fills
	// type_label in list_channels; nil leaves the field out.
	ChannelTypes ChannelTypeLabeler
	// Features lets the hub list tools report a central that does not
	// offer what they read, instead of an empty list. Nil reports none.
	Features  FeatureChecker
	Audit     audit.Recorder
	Incidents IncidentsReader
	// Diagnoses serves list_diagnoses. Nil leaves the tool unregistered.
	Diagnoses DiagnosesReader
	// Warnings serves the operator warning aggregate (list_warnings).
	// The tool reads the active set without per-user silences — an
	// assistant has no silence list of its own. Nil disables the tool.
	Warnings WarningsSource
	// EditLocks gates MASTER/LINK paramset writes through write_paramset
	// on holding the edit lock, exactly as the REST and WS siblings do,
	// and backs the open_edit_session / close_edit_session tools that
	// let an MCP-only client obtain that lock in the first place. Nil
	// disables enforcement and both session tools (test-only escape
	// hatch); the production composition root wires the shared
	// *handlers.EditSessions instance.
	EditLocks EditLockManager
	// Alarm / AlarmControl project the alarm system; Security projects
	// the Security & Safety domain. Each is optional: a nil seam leaves
	// its tools unregistered rather than advertising a tool that
	// cannot answer.
	Alarm        AlarmReader
	AlarmControl AlarmController
	Security     SecurityReader
	// Matter backs get_matter_status: the bridge's enabled/listening
	// state, commissioned-fabric and enabled-exposure counts, and
	// whether a commissioning window is currently open. Nil leaves the
	// tool unregistered rather than reporting a disabled bridge as if
	// it had been asked and answered "off".
	Matter MatterStatusReader
	// MatterDiagnostics backs the Matter diagnostic-report tools: the
	// reports the bridge keeps and the on-demand diagnoses. Nil leaves the
	// tools unregistered.
	MatterDiagnostics MatterDiagnostics
	// DiagnosticReports backs the CCU diagnostic-report tools (ADR 0098).
	// Nil leaves the tools unregistered.
	DiagnosticReports DiagnosticReports
	// Backups backs list_backups: the locally-stored CCU archives, the
	// same read the REST GET /backups handler serves. Nil leaves the
	// tool unregistered.
	Backups BackupLister
	// AddonUpdate backs get_addon_update_status: current/available
	// version and install-progress state for the CCU add-on
	// self-updater (ADR 0057). Nil leaves the tool unregistered — never
	// registered as "unsupported", which would be indistinguishable
	// from a real answer.
	AddonUpdate AddonUpdateService
	// Groups backs list_groups: the heating-group roster, the same read
	// the REST GET /groups handler serves. Nil leaves the tool
	// unregistered.
	Groups GroupsReader
	// Areas backs list_areas: operator-defined room groupings with
	// their assigned rooms. Nil leaves the tool unregistered.
	Areas AreaLister
	// Interfaces backs list_interfaces: per-interface connectivity and
	// radio-quality state (read-only; reconnect is not projected). Nil
	// leaves the tool unregistered.
	Interfaces InterfaceLister
	// Visibility backs list_hidden_parameters: the persisted un-ignore
	// patterns that promote otherwise-hidden parameters into the
	// visible surface. Nil leaves the tool unregistered.
	Visibility VisibilityLister
	// Links backs list_links: the global direct-link overview across
	// every configured central. Nil leaves the tool unregistered.
	Links LinkLister
	// Schedules backs list_schedules: the fleet-wide week-schedule
	// overview, the same read GET /schedules serves. Nil leaves the
	// tool unregistered.
	Schedules   ScheduleLister
	AllowWrites bool
	Version     string
}

// NewServer builds the MCP server and registers the tool set. Read
// tools are always registered (each gated on its own dependency being
// wired); write tools only when AllowWrites is set, and each still gates
// on its own dependency so a partial wiring never exposes a half-tool.
func NewServer(d Deps) *mcpsdk.Server {
	version := d.Version
	if version == "" {
		version = "0.0.0"
	}
	s := mcpsdk.NewServer(&mcpsdk.Implementation{
		Name:    "openccu-loom",
		Version: version,
	}, nil)
	registerReadTools(s, d)
	if d.AllowWrites {
		registerWriteTools(s, d)
	}
	return s
}

// Handler returns the Streamable-HTTP handler to mount on the REST
// listener (e.g. at /mcp). The server is built once and shared by every
// request.
//
// The transport runs stateless: each POST is served by its own short-lived
// session that is closed when the request completes. Two properties follow,
// and this adapter depends on both.
//
// Authorization is per request. The mount wraps this handler in the daemon's
// identity-resolve and role-gate middleware, so a tool handler's context is
// the calling request's context and the tools that re-check a role
// (callerIsAdmin) judge the caller. A retained session would instead hand
// every later call the context captured when the session was opened: an
// identity that has since been demoted, or that belongs to whoever first used
// the session id, would keep its old privileges for the session's lifetime.
//
// Nothing accumulates. Retained sessions are only released by an explicit
// DELETE, which a client that simply restarts never sends, so every
// reconnect would leave a session and its reader goroutine behind for the
// daemon's lifetime.
//
// The cost is that server-initiated traffic (GET event streams, sampling,
// elicitation) is unavailable — this adapter exposes plain
// request/response tools, so nothing here needs it.
//
// Every request is stamped as entering through the MCP surface, so a CCU
// write a tool makes names it.
func Handler(d Deps) http.Handler {
	srv := NewServer(d)
	return stampMCPSurface(mcpsdk.NewStreamableHTTPHandler(
		func(*http.Request) *mcpsdk.Server { return srv },
		&mcpsdk.StreamableHTTPOptions{Stateless: true},
	))
}

// stampMCPSurface marks every request as entering through the MCP surface
// and names the caller for the change log: the mount sits beside the REST
// router, whose middleware does that for every other request, so a change a
// domain records for a tool would otherwise carry no user.
func stampMCPSurface(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := hmreqctx.WithSurface(r.Context(), hmenum.SurfaceMCP)
		if subject := callerSubject(ctx); subject != "" {
			ctx = audit.WithActor(ctx, audit.Actor{User: subject})
		}
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}
