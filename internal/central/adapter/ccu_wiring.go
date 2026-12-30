// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/channelflags"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/i18n"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/store/visibility"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmlog"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// centralScopedValuesCache returns deps.ValuesCache when the filter
// (if any) allows the named central; nil otherwise. Keeps the
// per-central decision out of the pipeline wiring itself.
func centralScopedValuesCache(deps WireDeps, centralName string) *sqlite.ValuesCacheStore {
	if deps.ValuesCache == nil {
		return nil
	}
	if deps.ValuesCacheCentralFilter != nil && !deps.ValuesCacheCentralFilter(centralName) {
		return nil
	}
	return deps.ValuesCache
}

// connectionCheckerInterval is the longest a CCU interface's keep-alive
// waits between pings (go-hmrpc's ccu.Connection detects the loss and
// recovers it). 15s is a compromise between noticing a CCU reboot soon and
// adding little load to the CCU's RPC services.
const connectionCheckerInterval = 15 * time.Second

// CallbackPath is where a central's CCU calls back.
type CallbackPath struct {
	// Segment is the path segment, a secret.
	Segment string
	// NameReleased is set while the CCU may still hold a registration under
	// the central's name from an earlier version. The bring-up releases it
	// and calls NameReleased once every interface process did.
	NameReleased func(ctx context.Context)
}

// WireDeps bundles the shared infrastructure [WireCentrals] needs
// beyond the config + registry pair. Fields marked optional can be
// nil — the daemon degrades gracefully (no callbacks wired).
type WireDeps struct {
	Writer       *client.ValueWriter
	Translations *ccudata.Translations
	// Catalogs provides the daemon i18n translations used to produce
	// human-readable display names for alarm and service message codes.
	// May be nil — callers that omit it get raw code strings as display names.
	Catalogs *i18n.Catalogs
	// CallbackReceiver is the daemon's shared callback receiver: the
	// XML-RPC listener every CCU interface process calls back on, routed by
	// path (CallbackPath), and the BIN-RPC listener CUxD calls back on,
	// routed by interface id. A CCU central needs it: an interface whose
	// listener did not bind is not served, and without a receiver the
	// central is not brought up — it would receive no event at all.
	CallbackReceiver *receiver.Receiver
	// CallbackObserverFor returns the observer for one central's callback
	// routes (its callback metrics). Optional.
	CallbackObserverFor func(centralName string) receiver.Observer
	// CallbackHostFor returns the host the given central should push
	// callbacks to (loopback for a co-located CCU, the LAN IP for an
	// external one, or an explicit PublicHost override). Returning "" lets
	// the receiver pick the address toward the CCU at every registration.
	CallbackHostFor func(cc *config.CentralConfig) string
	// CallbackPath returns the secret path the CCU of a central calls back on
	// over XML-RPC, `/RPC2/<segment>`. The callback protocol carries no authentication, so the segment is
	// what keeps another host on the network from reporting in the CCU's
	// name. It must be the same after a restart: the CCU keeps one
	// registration per URL. Nil keeps `/RPC2/<central_name>`; the daemon
	// always sets it. It is never logged.
	CallbackPath func(ctx context.Context, centralName string) CallbackPath

	// Backup, when non-nil, gets one [HTTPBackupRestorer] wired per
	// central via [BackupAdapter.SetRestorerForCentral] as each central's
	// bring-up resolves its JSON-RPC session — so a fleet with several
	// registered centrals restores every backup to the CCU that produced
	// it (see ADR 0002; [BackupAdapter.Restore] resolves the owner from
	// the backup id and never falls back to a different central's
	// restorer). The unscoped [BackupAdapter.TriggerBackup] still targets
	// only the first registered central for backward compatibility;
	// callers that need a specific central use
	// [BackupAdapter.TriggerBackupForCentral].
	Backup *BackupAdapter

	// Visibility, when non-nil, is installed on every per-central
	// [DevicePipeline] via [DevicePipeline.WithVisibility] so the
	// southbound paramset hydration consults the visibility decider
	// before creating each generic data point. The required-parameter
	// whitelist must be pre-populated by the caller via
	// [visibility.Registry.SetRequiredParameters] (see daemon
	// composition root).
	//
	// nil disables the gate (all parameters pass through) — used in
	// tests and tooling that drive [WireCentrals] without a daemon
	// composition.
	Visibility *visibility.Registry

	// MasterValues, when non-nil, is installed on every per-central
	// [DevicePipeline] via [DevicePipeline.WithMasterValuesStore]. The
	// pipeline then prefers the persisted MASTER snapshot over a fresh
	// getParamset(MASTER) call at hydration time, which is the only way
	// to avoid the CCU duty-cycle burst on a cold CCU+daemon-reboot.
	//
	// nil disables the cache (every channel hits the CCU at hydration).
	MasterValues *sqlite.MasterValuesStore

	// ChannelFlags, when non-nil, is the operator per-channel override
	// overlay re-applied onto every rebuilt channel by each
	// per-central [DevicePipeline] via [DevicePipeline.WithChannelFlags].
	ChannelFlags *channelflags.Overlay

	// ValuesCache, when non-nil, is installed on every per-central
	// [DevicePipeline] via [DevicePipeline.WithValuesCacheStore]. The
	// pipeline applies the persisted wire-VALUES snapshot between
	// hydration and the live seedValues round so the SPA / MQTT /
	// Matter surfaces have the last known values immediately on boot.
	//
	// nil disables the cache (every cold boot starts with unobserved
	// data points until the first push event or fetch_all_device_data
	// round fills them).
	ValuesCache *sqlite.ValuesCacheStore

	// ValuesCacheCentralFilter, when non-nil, is consulted per
	// central before the [sqlite.ValuesCacheStore] is wired into
	// that central's [DevicePipeline]. Returns false to skip the
	// cache for that central — useful for excluding test-rig
	// centrals from the persistence path in multi-CCU setups. The
	// daemon's composition root builds this from the
	// `persistence.values_cache.disabled_centrals` config key.
	ValuesCacheCentralFilter func(centralName string) bool

	// SysvarValues, when non-nil, carries every central's system-variable
	// values and change times across restarts: each connection generation
	// installs a [hub.SysvarHistory] over it on the central's hub model
	// before the hub loads. It honours ValuesCacheCentralFilter like the
	// device cache.
	SysvarValues *sqlite.SysvarValuesStore

	// PersistSerial, when non-nil, is invoked once per central after its
	// hub bring-up resolves the serial, with the live serial and the key
	// anchor in force (ADR 0096). The composition root wires it to record
	// the live serial in the centrals store, so SSDP discovery recognises a
	// configured central by serial regardless of its host, and to pin the
	// anchor when the row has none. Best-effort: errors are the callee's
	// concern and must not fail the bring-up.
	PersistSerial func(ctx context.Context, centralName, serial, keySerial string)

	// PersistSystemType, when non-nil, records the system type a central
	// configured as `auto` resolved to, so the next start brings it up
	// directly. Best-effort, like PersistSerial.
	PersistSystemType func(ctx context.Context, centralName string, systemType hmenum.SystemType)

	// Descriptors, when populated, enables the persistent
	// device-description + paramset-description caches: each central's
	// registries are hydrated from SQLite before its bring-up starts
	// (see [WireDescriptorPersistence]) and mirror every later mutation
	// back. The zero value disables the feature.
	Descriptors DescriptorStores

	// PendingDevices, when non-nil, makes `delay_new_device_creation` a
	// gate instead of a notice: the deferred-creation queue is restored
	// before the south-bound bring-up, so the boot pull holds back what
	// an earlier run parked. Nil leaves the queue in memory only, where
	// an unaccepted device is materialised by the next restart and its
	// inbox entry disappears with the process.
	PendingDevices PendingDeviceStores
}

// WireCentrals starts the southbound bring-up of every configured central
// and returns the manager that holds them. Per central, [runCCUConnection]
// wires the hub, every configured interface (client, backend, ingest, value
// seeding) and the event path: callbacks through [WireDeps.CallbackReceiver]
// on a CCU, the event stream on an openccu-lite box.
func WireCentrals(
	ctx context.Context,
	cfg *config.Config,
	reg *central.Registry,
	deps WireDeps,
	logger *slog.Logger,
) (*BringUpManager, error) {
	if logger == nil {
		logger = slog.Default()
	}

	// Each central's southbound bring-up runs in the background, gated on the
	// system's readiness (on a CCU: checkrega.cgi == OK). WireCentrals returns
	// immediately so the daemon's north-bound surface (REST/SPA/health) is up
	// while a co-booting CCU is still warming — the central then brings itself
	// up, fully and once, the moment its CCU is ready (so devices are created
	// already carrying their names). bringUpCtx is cancelled by teardown; wg
	// drains the goroutines on shutdown. The closers slice is shared across the
	// concurrent goroutines, so it is mutex-guarded. bringUpCtx is derived from
	// the daemon-lifetime ctx (NOT a short wiring timeout) so a co-booting CCU
	// is waited on indefinitely; teardown cancels it explicitly on shutdown.
	bringUpCtx, cancelBringUp := context.WithCancel(ctx)
	mgr := newBringUpManager()
	mgr.parentCancel = cancelBringUp
	// Capture the shared wiring inputs so a single central can be built + started
	// at runtime (BringUpManager.AddCentral) exactly as at boot.
	mgr.parentCtx = bringUpCtx
	mgr.cfg = cfg
	mgr.deps = deps
	mgr.logger = logger

	// buildAndStart creates the central's callback handler, which survives a
	// re-init. The callback routes and the init() calls belong to the bring-up
	// generation: its connection registers the routes when it starts and
	// removes them when it closes.
	for i := range cfg.Centrals {
		cc := &cfg.Centrals[i]
		unit, ok := reg.Get(cc.Name)
		if !ok {
			logger.Warn("wire.central.not_registered", slog.String("central", cc.Name))
			continue
		}
		//nolint:contextcheck // buildAndStart→start runs the gated bring-up on the handle's teardown-bounded parent ctx, not the short-lived wiring ctx
		mgr.add(mgr.buildAndStart(cc, unit))
	}

	// Bring-up is asynchronous: there is no synchronous aggregate error to
	// return. Per-central failures surface via logs + the "waiting for CCU"
	// health state and are retried by the gate.
	return mgr, nil
}

// startupHealthComponent names the transient health component that carries a
// central's "waiting for its CCU to boot" state. Kept in one place so the
// record and resolve sides never drift.
func startupHealthComponent(centralName string) string { return "startup." + centralName }

// recordCentralWaiting marks a central as waiting for its CCU to finish
// booting. Recorded via RecordQuality (capped at DEGRADED) on a dedicated
// `startup.<central>` component so the wait is visible in diagnostics without
// tripping ServiceAvailability to 503 — a co-booting CCU is a startup state,
// not a hard failure.
func recordCentralWaiting(unit *central.Unit) {
	if unit == nil || unit.Health == nil {
		return
	}
	unit.Health.RecordQuality(startupHealthComponent(unit.Name()), "waiting for CCU to become ready")
	recordCentralReadiness(unit, hmenum.ReadinessWaitingForCCU, 0, 0)
}

// recordCentralIdentifying marks a central configured as `auto` while its
// system type is not known yet: waiting, like a booting CCU, with the
// reason on the same startup component.
func recordCentralIdentifying(unit *central.Unit, host string) {
	if unit == nil || unit.Health == nil {
		return
	}
	unit.Health.RecordQuality(startupHealthComponent(unit.Name()), "identifying the system at "+host)
	recordCentralReadiness(unit, hmenum.ReadinessWaitingForCCU, 0, 0)
}

// recordCentralUnsupported marks a central whose system type this build
// cannot bring up. It uses the same startup component as the readiness wait,
// so the operator sees the reason where a waiting central shows its state,
// and like the wait it never turns /health into a 503.
func recordCentralUnsupported(unit *central.Unit, err error) {
	if unit == nil || unit.Health == nil {
		return
	}
	unit.Health.RecordQuality(startupHealthComponent(unit.Name()), "not brought up: "+err.Error())
}

// resolveCentralWaiting removes the transient "waiting for CCU" component once
// the central's bring-up has succeeded. Without this the last DEGRADED sample
// goes stale after the tracker's StaleAfter window and decays to UNKNOWN,
// pinning the overall health verdict at "unknown" even though the central and
// its interfaces are healthy.
func resolveCentralWaiting(unit *central.Unit) {
	if unit == nil || unit.Health == nil {
		return
	}
	unit.Health.Unregister(startupHealthComponent(unit.Name()))
}

// recordCentralReadiness updates the queryable per-central readiness phase and
// publishes the change so north-bound adapters (REST/WS) reflect bring-up live.
func recordCentralReadiness(unit *central.Unit, phase hmenum.ReadinessPhase, loaded, total int) {
	if unit == nil {
		return
	}
	unit.SetReadiness(phase, loaded, total)
	if unit.EventBus != nil {
		unit.EventBus.Publish(hmevent.CentralReadinessChangedEvent{
			Base:             hmevent.NewBase(),
			CentralName:      unit.Name(),
			Phase:            phase,
			InterfacesLoaded: loaded,
			InterfacesTotal:  total,
		})
	}
}

// countLoadedInterfaces reports how many of cc's configured interfaces
// currently carry at least one device in the model, from live registry
// state. The bring-up counts the interfaces whose ingest succeeded
// ([ccuGeneration.settle]) instead; the two differ for an interface that
// lists no device.
func countLoadedInterfaces(unit *central.Unit, cc config.CentralConfig) int {
	if unit == nil || unit.DeviceRegistry == nil {
		return 0
	}
	loaded := 0
	for _, ifaceSpec := range cc.Interfaces {
		iface := hmenum.Interface(strings.TrimSpace(ifaceSpec.Name))
		wireID := hmtypes.ParseWireInterfaceID(WireInterfaceID(cc.Name, iface))
		if len(unit.DeviceRegistry.Addresses(wireID)) > 0 {
			loaded++
		}
	}
	return loaded
}

// WireReadinessRecompute keeps the central's queryable readiness tally
// truthful after the bring-up has finished. [ccuGeneration.settle] updates
// "interfaces loaded" on the outcome of an interface's first ingest, which
// goes on retrying after the central was announced ready; devices that enter
// the registry any other way do not reach that tally.
//
// It recomputes and republishes the tally from live registry state whenever a
// recovery completes, but only once the central has reached Ready (the
// bring-up path owns the tally before that) and only when the count
// actually changed, so a recovery on an interface that was already carrying
// devices does not re-publish an identical readiness event.
func WireReadinessRecompute(unit *central.Unit, cc config.CentralConfig, logger *slog.Logger) func() {
	if unit == nil || unit.EventBus == nil {
		return func() {}
	}
	return unit.EventBus.Subscribe(func(hmevent.RecoveryCompletedEvent) {
		r := unit.Readiness()
		if r.Phase != hmenum.ReadinessReady {
			return
		}
		loaded := countLoadedInterfaces(unit, cc)
		if loaded == r.InterfacesLoaded {
			return
		}
		if logger != nil {
			logger.Info("wire.central.readiness_recomputed",
				slog.String("central", cc.Name),
				slog.Int("loaded", loaded),
				slog.Int("total", r.InterfacesTotal))
		}
		recordCentralReadiness(unit, hmenum.ReadinessReady, loaded, r.InterfacesTotal)
	})
}

// backendRegistry is the central-scoped interface→backend lookup the
// CONFIG_PENDING hook consults at event time. Populated synchronously
// as each interface comes up in wireInterface.
type backendRegistry struct {
	mu sync.RWMutex
	m  map[string]backends.Operations
}

func newBackendRegistry() *backendRegistry {
	return &backendRegistry{m: make(map[string]backends.Operations)}
}

func (r *backendRegistry) put(interfaceID string, b backends.Operations) {
	if r == nil || interfaceID == "" || b == nil {
		return
	}
	r.mu.Lock()
	r.m[interfaceID] = b
	r.mu.Unlock()
}

// operations returns the raw backend registered for interfaceID, or nil
// when the interface has not been wired (yet). Used by the hot-plug
// ingestor to resolve the southbound backend at callback time.
func (r *backendRegistry) operations(interfaceID string) backends.Operations {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.m[interfaceID]
}

// getter is a closure suitable for [wireConfigPendingHook]. Resolves
// the backend lazily at event-fire time so the wiring order between
// the hook installer and per-interface wiring stays simple.
func (r *backendRegistry) getter(interfaceID string) backends.MasterGetter {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	b := r.m[interfaceID]
	r.mu.RUnlock()
	if b == nil {
		return nil
	}
	return b
}

// callbackRouteOptions are the options every callback route of the central
// named centralName is registered with: its metrics observer, when the
// daemon wired one.
func callbackRouteOptions(deps WireDeps, centralName string) []receiver.RouteOption {
	if deps.CallbackObserverFor == nil {
		return nil
	}
	if obs := deps.CallbackObserverFor(centralName); obs != nil {
		return []receiver.RouteOption{receiver.WithObserver(obs)}
	}
	return nil
}

// ingestBackoff is the boot-time ingest retry schedule: a handful of short
// waits that cover the window in which the interface is still starting up
// behind a CCU that already reports ready. Once it is spent, the ingest
// goes on at the last wait. Read-only.
var ingestBackoff = []time.Duration{
	1 * time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second,
}

// ingestAttemptContext returns the context for one boot-time ingest
// attempt, carrying what the retry loop knows about the CCU it is
// talking to.
//
// A co-starting CCU answers the first attempts with http 503 while its
// per-interface RPC service trails ReGaHss, and answers slowly for as
// long as it is still booting. The span layer sees only the result, so
// without these markers a boot that recovered on its second attempt
// shipped `level: error` — and every slow bring-up call shipped a
// warning that resolved itself a few seconds later.
//
// Once the backoff is spent (attempt >= retries) the retry marker is
// dropped: the ingest goes on at the last wait, but an interface that never
// comes up reports its failures as such. Slowness stays tolerated either
// way.
func ingestAttemptContext(ctx context.Context, attempt, retries int) context.Context {
	ctx = hmlog.WithExpectedSlowness(ctx)
	if attempt < retries {
		ctx = hmlog.WithRetriedFailures(ctx)
	}
	return ctx
}

// dispatchRename sends one resolved rename to the CCU: Channel.setName
// for a channel address (one carrying a ":" suffix), Device.setName
// otherwise. Both hooks share it so the two paths cannot drift apart on
// which object type an address maps to.
//
// A non-positive ise-id means the CCU does not list the address, which is
// refused rather than dispatched: setName against object 0 renames
// nothing and answers success.
func dispatchRename(
	ctx context.Context, backend *backends.CcuBackend, address string, iseID int, name string,
) error {
	if iseID <= 0 {
		return fmt.Errorf("rename: address %s not found on CCU", address)
	}
	if strings.Contains(address, ":") {
		if _, err := backend.RenameChannel(ctx, iseID, name); err != nil {
			return fmt.Errorf("rename channel %s: %w", address, err)
		}
		return nil
	}
	if _, err := backend.RenameDevice(ctx, iseID, name); err != nil {
		return fmt.Errorf("rename device %s: %w", address, err)
	}
	return nil
}

// interfacePortOverride resolves an operator-configured port override for
// iface, in precedence order: the per-interface [config.InterfaceSpec.Port]
// (what the Config UI's CCUs tab writes), the legacy `ports` map, then the
// central-wide `port`. Returns 0 when no override is set, so the caller falls
// back to the interface's detection default.
//
// The per-interface InterfaceSpec.Port must win: the SPA persists the port a
// user enters in the interface row into Interfaces[].Port, and without this
// lookup the override was stored but never applied (the daemon kept connecting
// on the detection-default port).
func interfacePortOverride(cc config.CentralConfig, iface hmenum.Interface) int {
	for _, s := range cc.Interfaces {
		if s.Name == string(iface) && s.Port > 0 {
			return s.Port
		}
	}
	if p, ok := cc.Ports[string(iface)]; ok && p > 0 {
		return p
	}
	if cc.Port > 0 {
		return cc.Port
	}
	return 0
}

// interfaceRemotePathOverride resolves an operator-configured URL-path
// override for iface from the per-interface [config.InterfaceSpec]. Returns
// "" when unset, so the caller keeps the backend default. The value is
// checked for shape at config load ([config.InterfaceSpec.Validate]), so
// anything non-empty arriving here is an absolute path.
func interfaceRemotePathOverride(cc config.CentralConfig, iface hmenum.Interface) string {
	for _, s := range cc.Interfaces {
		if s.Name == string(iface) && s.RemotePath != "" {
			return s.RemotePath
		}
	}
	return ""
}

// interfaceURL composes the XML-RPC endpoint for (central, interface)
// using the ports of [hmenum.DetectionPorts]. CUxD is BIN-RPC only
// and therefore rejected here — callers that want CUxD must wire the
// BIN-RPC caller separately.
func interfaceURL(cc config.CentralConfig, iface hmenum.Interface) (string, error) {
	port, err := interfacePort(cc, iface)
	if err != nil {
		return "", err
	}
	scheme := "http"
	if cc.TLS {
		scheme = "https"
	}
	// Path mirrors the CCU's XML-RPC routing: /RPC2 is the default
	// endpoint, /groups is the VirtualDevices variant. The path is always
	// explicit: with the bare "/" a putParamset is reported to fail on the
	// CCU while reads still succeed (unverified, no recording of it is in
	// this repository).
	path := "/RPC2"
	if iface == hmenum.InterfaceVirtualDevices {
		path = "/groups"
	}
	// A reverse-proxied or otherwise non-standard-routed CCU is reached
	// through the operator's own path; the value is shape-validated at config
	// load ([config.InterfaceSpec.Validate]).
	if ov := interfaceRemotePathOverride(cc, iface); ov != "" {
		path = ov
	}
	return fmt.Sprintf("%s://%s:%d%s", scheme, cc.Host, port, path), nil
}

// interfacePort resolves the TCP port for (central, interface): the
// port of [hmenum.DetectionPorts], its TLS variant when the central
// speaks TLS, and finally the per-interface operator override. CUxD is
// BIN-RPC only and is rejected here, like [interfaceURL].
func interfacePort(cc config.CentralConfig, iface hmenum.Interface) (int, error) {
	if iface == hmenum.InterfaceCUxD {
		return 0, errors.New("CUxD requires a BIN-RPC caller; XML-RPC wiring is not applicable")
	}
	ports, ok := hmenum.DetectionPorts[iface]
	if !ok {
		return 0, fmt.Errorf("no known port for interface %q", iface)
	}
	port := ports.Plain
	if cc.TLS {
		if ports.TLS == 0 {
			return 0, fmt.Errorf("interface %q has no TLS port", iface)
		}
		port = ports.TLS
	}
	// Per-interface override takes precedence over the central-wide
	// fallback so operators can pin, e.g., HmIP-RF to a non-standard
	// port without disturbing other interfaces.
	if ov := interfacePortOverride(cc, iface); ov > 0 {
		port = ov
	}
	return port, nil
}
