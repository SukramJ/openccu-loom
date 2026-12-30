// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/ccu"
	"sukramj.dev/go-hmrpc/receiver"
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/connwatch"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/client/observer"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	"github.com/SukramJ/openccu-loom/internal/store/session"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// reconnectWaitLimit bounds how long a reconnect request waits for the
// connection's answer. The connection keeps recovering past it; the
// requester learns only that this attempt did not settle in time.
const reconnectWaitLimit = 2 * time.Minute

// hubRetryBackoff is the pause between two hub bring-ups of a central
// whose CCU passed the readiness gate but did not serve its metadata yet.
var hubRetryBackoff = 5 * time.Second

// ccuGeneration is one bring-up generation of a central on a go-hmrpc
// ccu.Connection (ADR 0094), for a CCU and an openccu-lite box alike. On a
// CCU the connection waits for the readiness marker, registers every
// interface, keeps each registration alive and recovers a lost one; on a
// box it follows the event stream and the interfaces the box reports up.
// The central's [SouthProfile] supplies the system's part of the
// connection's configuration; the generation supplies what is the daemon's
// own:
//
//   - the hub (names, rooms, functions, sysvars, programs), loaded in the
//     connection's BeforeRegister hook, so every device the pipeline later
//     creates carries its name;
//   - the device ingest of an interface, once, on its first connected
//     state, on a goroutine of its own — the connection refuses calls on
//     an interface that is not connected;
//   - the read-back after a reconnect (devices the system no longer lists,
//     links, hub data and a value reseed), in the AfterReconnect hook;
//   - the translation of the connection's events into the daemon's
//     vocabulary ([connwatch.Watcher]).
type ccuGeneration struct {
	cfg      *config.Config
	cc       config.CentralConfig
	unit     *central.Unit
	deps     WireDeps
	profile  SouthProfile
	handlers *CallbackHandlers
	logger   *slog.Logger
	addClose func(func())

	conn    *ccu.Connection
	watcher *connwatch.Watcher
	// served holds the interfaces the connection runs: those the profile's
	// configureConnection reported, and every one attached later. Guarded
	// by mu.
	served map[hmenum.Interface]bool
	// nameReleased is [CallbackPath].NameReleased; nameHolders counts the
	// XML-RPC interfaces that did not release the central's name yet.
	// nameHolders is guarded by mu.
	nameReleased func(ctx context.Context)
	nameHolders  int

	// wg tracks the ingest goroutines; ctx is the generation's.
	wg  sync.WaitGroup
	ctx context.Context //nolint:containedctx // the generation's lifetime; ingest goroutines started from the watcher's hook run under it

	mu         sync.Mutex
	hub        HubSession
	pipeline   *DevicePipeline
	backendReg *backendRegistry
	ifaces     map[hmenum.Interface]*ccuInterface
	// settled counts the interfaces whose first registration has an
	// outcome; loaded those whose ingest brought devices in. ready is set
	// once every interface settled and the central was announced ready.
	settled int
	loaded  int
	ready   bool

	// setMu guards the following of the system's interface set (see
	// interface_set.go): setPending is a change the reconciliation has not
	// read yet, setRunning whether a reconciliation runs, setArmed whether
	// the generation can wire an interface yet (its hub and pipeline exist).
	setMu      sync.Mutex
	setPending bool
	setRunning bool
	setArmed   bool
}

// ccuInterface is one interface of a [ccuGeneration].
type ccuInterface struct {
	iface   hmenum.Interface
	wireID  string
	ic      *client.InterfaceClient
	backend backends.Operations
	poller  *backends.MasterPoller

	// settled is set by the first outcome of the interface's first
	// registration; ingestStarted once its ingest goroutine runs; ingested
	// once that ingest brought the devices in.
	settled       bool
	ingestStarted bool
	ingested      bool
}

// runCCUConnection starts the generation of a central and returns once
// the connection is running; the work continues on the connection's
// goroutines and is torn down by the closers it registers.
func runCCUConnection(
	ctx context.Context,
	cfg *config.Config,
	cc *config.CentralConfig,
	unit *central.Unit,
	deps WireDeps,
	profile SouthProfile,
	handlers *CallbackHandlers,
	addCloser func(func()),
	logger *slog.Logger,
) {
	// The diagnosis record captures the generation's log at debug level,
	// whatever level the host logs at.
	logger = slog.New(unit.Diagnoses.LogHandler(logger.Handler()))
	g := &ccuGeneration{
		cfg:        cfg,
		cc:         *cc,
		unit:       unit,
		deps:       deps,
		profile:    profile,
		handlers:   handlers,
		logger:     logger,
		addClose:   addCloser,
		ctx:        ctx,
		backendReg: newBackendRegistry(),
		ifaces:     make(map[hmenum.Interface]*ccuInterface, len(cc.Interfaces)),
	}
	recordCentralWaiting(unit)

	pol := ccuPolicy(g.cc, cfg.Reliability)
	g.watcher = connwatch.New(connwatch.Config{
		Bus:         unit.EventBus,
		CentralName: cc.Name,
		InterfaceID: func(iface hmenum.Interface) string { return WireInterfaceID(cc.Name, iface) },
		MaxAttempts: pol.Recovery.MaxAttempts,
		Logger:      logger,

		OnStateChanged: g.stateChanged,
		OnPongRTT:      func(id string, rtt time.Duration) { observePingPongRTT(unit, id, rtt) },
		//nolint:contextcheck // watcher hook: the incident write is fire-and-forget and belongs to no request
		OnCircuitChanged: func(id string, from, to hmenum.CircuitState) { observeCircuitChange(unit, id, from, to, logger) },
		OnCallCoalesced:  func(id string) { observeCallCoalesced(unit, id) },
		//nolint:contextcheck // watcher hook: the incident write is fire-and-forget and belongs to no request
		OnReadiness: g.readinessChanged,
		// The hook only books the change: the connection must not be
		// called from the watcher's goroutine.
		OnInterfaceSetChanged: g.interfaceSetChanged,
		Observe:               unit.Diagnoses.ObserveConnection,
	})

	conn, err := ccu.New(g.connectionConfig(pol))
	if err != nil {
		g.watcher.Close()
		logger.Error("wire.connection.config", slog.String("central", cc.Name), slog.String("err", err.Error()))
		recordCentralUnsupported(unit, err)
		return
	}
	g.conn = conn
	// Before Start: the connection's first events land on the records this
	// starts afresh.
	unit.Diagnoses.ObserveTopology(g.diagnosisTopology())

	if err := conn.Start(ctx); err != nil {
		// Only a route this central already holds lands here: a second
		// wiring of a central whose first was never detached. Its callbacks
		// would reach the first wiring, so this one registers and announces
		// nothing, and leaves the first wiring's recovery hand-over alone.
		logger.Warn("wire.callback.route", slog.String("central", cc.Name), slog.String("err", err.Error()))
		g.watcher.Close()
		_ = conn.Close()
		return
	}

	// Closers run in reverse: the connection unregisters every interface
	// first (deinit, while the transports still work), the watcher then
	// publishes the final states, the ingest goroutines drain, and the
	// interfaces' local wiring goes last.
	addCloser(g.teardownInterfaces)
	addCloser(g.wg.Wait)
	addCloser(g.watcher.Close)
	if unit.Recovery != nil {
		unit.Recovery.Set(recoverySource{g: g})
		addCloser(func() { unit.Recovery.Set(nil) })
	}
	addCloser(func() {
		if err := conn.Close(); err != nil {
			logger.Warn("wire.deinit.failed", slog.String("central", cc.Name), slog.String("err", err.Error()))
		}
	})
	profile.connectionStarted(g)
	if probe := profile.Liveness(); probe != nil {
		addCloser(runLivenessPoll(ctx, unit.EventBus, cc.Name, probe, regaLivenessInterval, logger))
	}
}

// diagnosisTopology is the callback path of every configured interface, as
// the diagnosis recorder reads it: whether the listener the interface needs
// is bound, on which port, and the host announced to the CCU. An
// openccu-lite box streams its events and needs neither.
func (g *ccuGeneration) diagnosisTopology() diagnosis.Topology {
	cc := &g.cc
	t := diagnosis.Topology{Host: cc.Host}
	callsBack := g.profile.callsBack()
	if callsBack && g.deps.CallbackHostFor != nil {
		host := g.deps.CallbackHostFor(cc)
		t.AdvertisedHost = &host
	}
	for _, spec := range cc.Interfaces {
		iface := hmenum.Interface(strings.TrimSpace(spec.Name))
		it := diagnosis.InterfaceTopology{ID: WireInterfaceID(cc.Name, iface), ListenerBound: true, Transport: transportOf(callsBack, iface)}
		if callsBack {
			it.ListenerBound = g.served[iface]
			it.Port = callbackPortFor(g.cfg, g.deps.CallbackReceiver, iface)
		}
		t.Interfaces = append(t.Interfaces, it)
	}
	return t
}

// callbackPortFor is the port of the callback listener iface needs: the
// bound port when the listener is up, else the configured one (none for an
// XML-RPC listener configured with a range, which has no single port).
func callbackPortFor(cfg *config.Config, recv *receiver.Receiver, iface hmenum.Interface) int {
	if iface == hmenum.InterfaceCUxD {
		if recv != nil && recv.BINRPCAddr().IsValid() {
			return int(recv.BINRPCAddr().Port())
		}
		if cfg == nil {
			return 0
		}
		return cfg.Callback.BinPort
	}
	if recv != nil && recv.XMLRPCAddr().IsValid() {
		return int(recv.XMLRPCAddr().Port())
	}
	if cfg == nil || cfg.Callback.PortRange != "" {
		return 0
	}
	return cfg.Callback.Port
}

// servedInterfaces is the set of configured interfaces whose callback
// listener is bound: XML-RPC for every interface but CUxD, BIN-RPC for
// CUxD. An interface whose listener did not bind cannot receive a single
// event, so it is left out of the connection rather than taking the whole
// central down with it; it is logged, and it settles as not loaded.
func servedInterfaces(cc config.CentralConfig, recv *receiver.Receiver, logger *slog.Logger) map[hmenum.Interface]bool {
	served := make(map[hmenum.Interface]bool, len(cc.Interfaces))
	for _, spec := range cc.Interfaces {
		iface := hmenum.Interface(strings.TrimSpace(spec.Name))
		bound := false
		if recv != nil {
			if iface == hmenum.InterfaceCUxD {
				bound = recv.BINRPCAddr().IsValid()
			} else {
				bound = recv.XMLRPCAddr().IsValid()
			}
		}
		if !bound {
			logger.Warn("wire.interface.no_callback_listener",
				slog.String("central", cc.Name),
				slog.String("interface", string(iface)),
				slog.String("impact", "interface not served: it would receive no events"))
			continue
		}
		served[iface] = true
	}
	return served
}

// connectionConfig translates the central's configuration into the
// connection's: the daemon's part here, the system's part from the
// profile, which also decides the interfaces the connection serves.
func (g *ccuGeneration) connectionConfig(pol ccu.Policy) ccu.Config {
	cc := g.cc
	cfg := ccu.Config{
		Name:       cc.Name,
		InstanceID: g.unit.InstanceName(),
		InterfaceID: func(instanceID, name, iface string) string {
			return InitInterfaceID(instanceID, name, hmenum.Interface(iface))
		},
		Handler: g.handlers,
		Hooks: ccu.Hooks{
			BeforeRegister: g.beforeRegister,
			AfterReconnect: g.afterReconnect,
		},
		Watcher: g.watcher,
		Observer: observer.NewMulti(
			observer.NewLogging(observer.WithLogger(g.logger), observer.WithSlowThreshold(2*time.Second)),
			connectionHealthObserver{
				iface: observer.NewHealth(g.unit.Health),
				web:   observer.NewHealth(g.unit.Health, observer.WithComponentName("hub."+cc.Name)),
				id: func(iface string) string {
					return InitInterfaceID(g.unit.InstanceName(), cc.Name, hmenum.Interface(iface))
				},
			},
			client.WireMarkObserver{},
			g.unit.Diagnoses.CallObserver(func(iface string) string {
				return WireInterfaceID(cc.Name, hmenum.Interface(iface))
			}),
		),
		Policy: pol,
		Logger: g.logger,
	}
	g.served = g.profile.configureConnection(g, &cfg)
	return cfg
}

// configureConnection implements [SouthProfile]: a CCU's interface
// processes are reached at the port table's URLs with the central's
// credentials, and call back to the shared receiver. Every configured
// interface whose callback listener is bound is served.
func (*ccuProfile) configureConnection(g *ccuGeneration, cfg *ccu.Config) map[hmenum.Interface]bool {
	cc := g.cc
	served := servedInterfaces(cc, g.deps.CallbackReceiver, g.logger)
	cfg.SystemType = ccu.SystemCCU
	cfg.Host = cc.Host
	cfg.JSONRPCPort = cc.JSONRPCPort
	cfg.Receiver = g.deps.CallbackReceiver
	for _, spec := range cc.Interfaces {
		iface := hmenum.Interface(strings.TrimSpace(spec.Name))
		if !served[iface] {
			continue
		}
		cfg.Interfaces = append(cfg.Interfaces, ccu.Interface{Name: string(iface), URL: connectionURL(cc, iface)})
	}
	if cc.Username != "" {
		cfg.Credentials = &ccu.Credentials{Username: cc.Username, Password: cc.Password}
	}
	if cc.TLS {
		cfg.TLS = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cc.TLSInsecureSkipVerify, //nolint:gosec // explicit opt-in via config
		}
	}
	if g.deps.CallbackHostFor != nil {
		cfg.CallbackHost = g.deps.CallbackHostFor(&g.cc)
	}
	if g.deps.CallbackObserverFor != nil {
		cfg.CallbackObserver = g.deps.CallbackObserverFor(cc.Name)
	}
	if g.deps.CallbackPath != nil {
		path := g.deps.CallbackPath(g.ctx, cc.Name)
		cfg.CallbackPathSecret, g.nameReleased = path.Segment, path.NameReleased
		for _, itf := range cfg.Interfaces {
			if itf.Name != string(hmenum.InterfaceCUxD) {
				g.nameHolders++
			}
		}
	}
	return served
}

// callsBack implements [SouthProfile]: a CCU's interface processes call
// back on the shared receiver.
func (*ccuProfile) callsBack() bool { return true }

// addonInterfaces implements [SouthProfile]: a CCU has no add-on
// interfaces; every interface it serves is configured.
func (*ccuProfile) addonInterfaces(*ccuGeneration) []hmenum.Interface { return nil }

// connectionStarted implements [SouthProfile]: CUxD's legacy callback
// route.
func (*ccuProfile) connectionStarted(g *ccuGeneration) { g.registerLegacyRoute() }

// connectionURL is the endpoint of one interface process: the XML-RPC URL
// from the port table and the operator's overrides, or for CUxD the BIN-RPC
// address in the CCU's own xmlrpc_bin:// notation. An interface without a
// known endpoint is handed over empty, and the connection refuses it.
func connectionURL(cc config.CentralConfig, iface hmenum.Interface) string {
	if iface == hmenum.InterfaceCUxD {
		port := hmenum.DefaultBINRPCPort
		if ov := interfacePortOverride(cc, iface); ov > 0 {
			port = ov
		}
		return "xmlrpc_bin://" + net.JoinHostPort(cc.Host, strconv.Itoa(port))
	}
	u, err := interfaceURL(cc, iface)
	if err != nil {
		return ""
	}
	return u
}

// ccuPolicy is the connection's policy: go-hmrpc's defaults with the
// daemon's call policy and the keep-alive cadence below.
//
// The keep-alive pings every [connectionCheckerInterval].
// check_connection_interval only tightens it: a positive interval shorter than that cadence replaces it, and zero or
// a negative one leaves the keep-alive running at it, so a dropped
// registration is still noticed by its missing PONGs.
func ccuPolicy(cc config.CentralConfig, rel config.ReliabilityConfig) ccu.Policy {
	p := ccu.DefaultPolicy()
	p.Calls = reliabilityPolicy(rel)
	// The bring-up runs its own checkrega.cgi poll for the CCU-reachable
	// sensor ([runLivenessPoll]); a second one here would only double
	// the requests.
	p.Supervision.ReGaLivenessInterval = -1
	p.Supervision.CheckInterval = connectionCheckerInterval
	if cc.CheckConnectionInterval > 0 && cc.CheckConnectionInterval < connectionCheckerInterval {
		p.Supervision.CheckInterval = cc.CheckConnectionInterval
	}
	return p
}

// registerLegacyRoute answers CUxD under the interface id a release before
// the instance prefix registered. CUxD keys its callback registrations in a
// way the URL-only deinit does not clear, so that registration survives the
// upgrade and CUxD delivers every event twice — once to the current id,
// once to the orphan. Left unrouted the orphan's copy is rejected and
// logged for the life of the daemon; routed, it is a duplicate the ingest
// pipeline already collapses.
func (g *ccuGeneration) registerLegacyRoute() {
	recv := g.deps.CallbackReceiver
	if recv == nil || g.handlers == nil {
		return
	}
	for _, spec := range g.cc.Interfaces {
		if hmenum.Interface(strings.TrimSpace(spec.Name)) != hmenum.InterfaceCUxD {
			continue
		}
		current := InitInterfaceID(g.unit.InstanceName(), g.cc.Name, hmenum.InterfaceCUxD)
		legacy := LegacyInitInterfaceID(g.unit.InstanceName(), g.cc.Name, hmenum.InterfaceCUxD)
		if legacy == current {
			return
		}
		if err := recv.RegisterBINRPC(legacy, g.handlers, callbackRouteOptions(g.deps, g.cc.Name)...); err != nil {
			g.logger.Warn("wire.cuxd.legacy_callback_route",
				slog.String("central", g.cc.Name),
				slog.String("interface_id", legacy),
				slog.String("err", err.Error()))
			return
		}
		g.addClose(func() { recv.DeregisterBINRPC(legacy) })
		return
	}
}

// beforeRegister loads the hub and wires every interface's local side
// (client, backend, writer registration) before the first registration, so
// the devices a CCU announces arrive with their names and every callback
// finds its interface. It retries the hub until it loads or the
// connection stops: a central without its names is not brought up.
func (g *ccuGeneration) beforeRegister(ctx context.Context) error {
	recordCentralReadiness(g.unit, hmenum.ReadinessLoadingHub, 0, 0)
	installSysvarHistory(ctx, g.unit, g.deps, g.cc.Name, g.logger)
	// A change pushed since the last scan exists only in the model. The
	// generation's teardown stores it: it runs on a re-init and on daemon
	// shutdown, there before the database closes.
	g.addClose(func() { storeSysvarHistory(g.unit, g.cc.Name, g.logger) }) //nolint:contextcheck // teardown: the generation's ctx is already cancelled when its closers run; the store bounds its own context
	var hub HubSession
	for {
		var err error
		hub, err = g.profile.BringUpHub(ctx, HubBringUpInput{
			Cfg: g.cfg, CC: &g.cc, Unit: g.unit, Deps: g.deps, Logger: g.logger, JSONRPC: g.conn.JSONRPC(),
		})
		if err == nil {
			break
		}
		g.logger.Warn("wire.hub.failed", slog.String("central", g.cc.Name), slog.String("err", err.Error()))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(hubRetryBackoff):
		}
	}
	g.addClose(hub.Close)
	g.wireGeneration(ctx, hub)
	return nil
}

// wireGeneration is the part of a bring-up that needs the hub but no
// registered interface: the pipeline, the per-central hooks and each
// interface's local wiring.
func (g *ccuGeneration) wireGeneration(ctx context.Context, hub HubSession) {
	unit, cc, deps := g.unit, g.cc, g.deps
	if serial := unit.SystemInformation().Serial; serial != "" {
		// The first serial a central resolves becomes its key anchor
		// (ADR 0096); a pinned anchor is kept, so a reconnect to new
		// hardware keeps every key a client holds.
		anchor := unit.PinKeySerial(serial)
		if deps.PersistSerial != nil {
			deps.PersistSerial(ctx, cc.Name, serial, anchor)
		}
	}
	if deps.Backup != nil {
		if restorer := hub.Restorer(); restorer != nil {
			deps.Backup.SetRestorerForCentral(cc.Name, restorer)
			g.logger.Info("wire.backup.restorer_ready", slog.String("central", cc.Name))
		}
	}
	wireConfigPendingHook(ctx, unit, deps.MasterValues, cc.Name, g.backendReg.getter, g.logger)
	g.addClose(WireValueSourceLifecycle(unit, g.logger))
	g.addClose(WireReadinessRecompute(unit, cc, g.logger))

	hubData := hub.Data()
	pipeline := NewDevicePipeline(unit).
		WithTranslations(deps.Translations, g.cfg.Locale).
		WithNames(hubData.Names).
		WithRooms(hubData.Rooms).
		WithFunctions(hubData.Functions).
		WithVisibility(deps.Visibility).
		WithCustomDPBehavior(
			cc.Behavior.LightLastBrightnessEnabled(),
			cc.Behavior.UseGroupChannelForCoverStateEnabled(),
		).
		WithFirmwareCheck(cc.Behavior.EnableDeviceFirmwareCheckEnabled()).
		WithMasterValuesStore(deps.MasterValues, cc.Name).
		WithValuesCacheStore(centralScopedValuesCache(deps, cc.Name), cc.Name).
		WithChannelFlags(deps.ChannelFlags)

	g.mu.Lock()
	g.hub = hub
	g.pipeline = pipeline
	g.mu.Unlock()

	recordCentralReadiness(unit, hmenum.ReadinessLoadingDevices, 0, len(cc.Interfaces))
	for _, spec := range cc.Interfaces {
		iface := hmenum.Interface(strings.TrimSpace(spec.Name))
		caller, err := g.conn.Caller(string(iface))
		var ci *ccuInterface
		if err == nil {
			ci, err = g.wireInterface(ctx, iface, caller, hub, pipeline)
		}
		if err != nil {
			g.logger.Warn("wire.interface.failed",
				slog.String("central", cc.Name),
				slog.String("interface", string(iface)),
				slog.String("err", err.Error()))
			// An interface without local wiring cannot be ingested; it
			// still has to settle, or the central never reports ready.
			ci = &ccuInterface{iface: iface, wireID: WireInterfaceID(cc.Name, iface)}
		}
		g.mu.Lock()
		g.ifaces[iface] = ci
		g.mu.Unlock()
		if err != nil {
			g.settle(ci, false)
		}
	}
	// Changes of the system's interface set reported so far waited for the
	// hub and the pipeline; from here on they are followed as they come.
	g.armInterfaceSet()
}

// wireInterface builds one interface's local side: the interface client
// over caller, the backend, and the registrations every command path and
// the hot-plug ingest look the backend up in.
func (g *ccuGeneration) wireInterface(
	ctx context.Context, iface hmenum.Interface, caller hmrpc.Caller, hub HubSession, pipeline *DevicePipeline,
) (*ccuInterface, error) {
	unit, cc := g.unit, g.cc
	wireID := WireInterfaceID(cc.Name, iface)
	transports := hub.Transports()
	kind := transports.BackendKind(iface)

	var call func(ctx context.Context, method string, params []any) (any, error)
	var callOrdered func(ctx context.Context, method string, params []any) (any, error)
	rpcType := session.RPCTypeXML
	if iface == hmenum.InterfaceCUxD {
		kind = backends.KindCUxD
		bc := &binrpcCaller{client: caller}
		call = func(ctx context.Context, method string, params []any) (any, error) {
			return bc.Call(ctx, method, params...)
		}
		callOrdered = func(ctx context.Context, method string, params []any) (any, error) {
			return bc.CallOrdered(ctx, method, params...)
		}
		rpcType = session.RPCTypeBIN
	} else {
		xc := &xmlrpcCaller{client: caller}
		call = func(ctx context.Context, method string, params []any) (any, error) {
			return xc.Call(ctx, method, params...)
		}
		callOrdered = func(ctx context.Context, method string, params []any) (any, error) {
			return xc.CallOrdered(ctx, method, params...)
		}
	}

	var sessionHook func(rpcType, method string, params, response any)
	if unit.Cache != nil {
		cache := unit.Cache
		sessionHook = func(_, method string, params, response any) {
			cache.RecordSession(rpcType, method, params, response)
		}
	}
	ic, err := client.New(client.Config{
		CentralName:         cc.Name,
		Interface:           iface,
		Caller:              client.CallerFunc(call),
		OrderedCaller:       client.OrderedCallerFunc(callOrdered),
		Supervision:         connectionStats{conn: g.conn, iface: string(iface)},
		Enabled:             true,
		Logger:              g.logger.With(slog.String("interface", wireID)),
		SessionRecorderHook: sessionHook,
		Capabilities:        backends.CapabilityFor(kind),
		BackendKind:         kind,
		RPCOutcomeHook:      newRPCOutcomeHook(unit, wireID),
		WriteHook:           newWriteHook(unit, wireID, iface),
	})
	if err != nil {
		return nil, fmt.Errorf("interface client: %w", err)
	}
	bcaller := client.NewBackendCaller(ic, hmenum.CommandPriorityLow)
	in := backends.FactoryInput{XMLRPC: bcaller, JSONRPC: transports.JSONCaller()}
	if kind == backends.KindCUxD {
		in = backends.FactoryInput{BINRPC: bcaller}
	}
	backend, err := backends.FactoryWithKind(iface, kind, in)
	if err != nil {
		return nil, fmt.Errorf("backend factory: %w", err)
	}
	if kind != backends.KindCUxD {
		transports.ConfigureBackend(unit, iface, backend)
	}

	g.deps.Writer.Register(cc.Name, hmtypes.ParseWireInterfaceID(wireID), backend)
	g.backendReg.put(wireID, backend)
	if unit.Clients != nil {
		_ = unit.Clients.Register(&coordinators.ClientEntry{
			InterfaceID: wireID,
			Interface:   iface,
			Host:        cc.Host,
			Client:      ic,
		})
	}
	if unit.MetricsClients != nil {
		unit.MetricsClients.Register(ic)
	}

	poller := newMasterPollerForInterface(iface, unit, backend, g.deps.MasterValues, wireID, cc.Name, g.logger) //nolint:contextcheck // poller callback uses context.Background(); outlives the wiring ctx by design
	if poller != nil {
		pipeline.WithMasterRefreshHook(wireID, poller.SchedulePoll)
	} else {
		pipeline.WithMasterRefreshHook(wireID, nil)
	}
	_ = ctx
	return &ccuInterface{iface: iface, wireID: wireID, ic: ic, backend: backend, poller: poller}, nil
}

// stateChanged is the watcher's state hook: the interface client follows
// the connection, and an interface's first connected state starts its
// ingest. It runs on the watcher's goroutine and never blocks it.
func (g *ccuGeneration) stateChanged(_ string, iface hmenum.Interface, from, to hmenum.ClientState, reason hmenum.FailureReason) {
	g.mu.Lock()
	ci := g.ifaces[iface]
	g.mu.Unlock()
	if ci == nil {
		return
	}
	if ci.ic != nil {
		ci.ic.FollowConnectionState(to, reason)
	}
	if ah := g.addonHubFor(iface); ah != nil {
		ah.interfaceState(iface, to)
	}
	switch to {
	case hmenum.ClientStateConnected:
		g.startIngest(ci)
	case hmenum.ClientStateReconnecting, hmenum.ClientStateFailed:
		// The first registration failed: the interface has its outcome
		// for the readiness tally, and its ingest follows on the first
		// connected state the recovery reaches.
		if from == hmenum.ClientStateConnecting {
			g.settle(ci, false)
		}
	default:
		// Every other transition is carried by the client state alone.
	}
}

// startIngest runs an interface's device ingest once, on its first
// connected state, on a goroutine the generation's teardown waits for.
func (g *ccuGeneration) startIngest(ci *ccuInterface) {
	g.mu.Lock()
	if ci.ingestStarted || ci.backend == nil {
		g.mu.Unlock()
		return
	}
	ci.ingestStarted = true
	g.mu.Unlock()
	if g.nameReleased != nil && ci.iface != hmenum.InterfaceCUxD {
		g.wg.Add(1)
		SafeGo("ccu_release_named_callback."+ci.wireID, func() {
			defer g.wg.Done()
			g.releaseNamedCallback(ci.iface)
		})
	}
	g.wg.Add(1)
	SafeGo("ccu_ingest."+ci.wireID, func() {
		defer g.wg.Done()
		g.ingest(ci)
	})
}

// namedCallbackReleaseTimeout bounds the one call of releaseNamedCallback.
const namedCallbackReleaseTimeout = 10 * time.Second

// releaseNamedCallback unregisters the callback URL that carries the central's
// name, which a version without a secret path registered. A clean stop of that
// version has removed it; after a crash the interface process would go on
// calling a URL that is answered 404: the shipped HmIP configuration keeps
// clients it cannot reach (OpenCCU-Base etc/config_templates/crRFD.conf,
// Legacy.RemoveUnreachableClients). Once every XML-RPC interface released it,
// that is recorded; until then each start tries again.
func (g *ccuGeneration) releaseNamedCallback(iface hmenum.Interface) {
	ctx, cancel := context.WithTimeout(g.ctx, namedCallbackReleaseTimeout)
	defer cancel()
	host := ""
	if g.deps.CallbackHostFor != nil {
		host = g.deps.CallbackHostFor(&g.cc)
	}
	if host == "" {
		u, err := url.Parse(connectionURL(g.cc, iface))
		if err != nil {
			return
		}
		host = g.deps.CallbackReceiver.AdvertisedHost(ctx, u.Host)
	}
	named, err := g.deps.CallbackReceiver.XMLRPCURL(host, g.cc.Name)
	if err != nil {
		return
	}
	proc, err := g.conn.Interface(string(iface))
	if err != nil {
		return
	}
	if err := proc.Deinit(ctx, named); err != nil {
		g.logger.Debug("wire.callback.named_release_failed",
			slog.String("central", g.cc.Name), slog.String("interface", string(iface)), slog.String("err", err.Error()))
		return
	}
	g.mu.Lock()
	g.nameHolders--
	last := g.nameHolders == 0
	g.mu.Unlock()
	if last {
		g.nameReleased(ctx)
	}
}

// ingest pulls the interface's device snapshot and hydrates it, retrying
// with the ingest backoff. The interface settles after the first attempt
// that brought the devices in, or once the backoff is spent; a later
// success still counts it as loaded.
func (g *ccuGeneration) ingest(ci *ccuInterface) {
	ctx := g.ctx
	for attempt := 0; ; attempt++ {
		err := g.ingestOnce(ingestAttemptContext(ctx, attempt, len(ingestBackoff)), ci)
		if err == nil {
			g.mu.Lock()
			ci.ingested = true
			g.mu.Unlock()
			g.settle(ci, true)
			return
		}
		if ctx.Err() != nil {
			return
		}
		delay := ingestBackoff[len(ingestBackoff)-1]
		if attempt < len(ingestBackoff) {
			delay = ingestBackoff[attempt]
		}
		if attempt == len(ingestBackoff) {
			g.logger.Error("wire.interface.ingest_failed",
				slog.String("central", g.cc.Name),
				slog.String("interface", ci.wireID),
				slog.String("err", err.Error()))
			g.settle(ci, false)
		} else {
			g.logger.Debug("wire.interface.ingest_retry",
				slog.String("central", g.cc.Name),
				slog.String("interface", ci.wireID),
				slog.Int("attempt", attempt+1),
				slog.String("err", err.Error()))
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// ingestOnce is one ingest attempt of an interface.
func (g *ccuGeneration) ingestOnce(ctx context.Context, ci *ccuInterface) error {
	unit := g.unit
	if ah := g.addonHubFor(ci.iface); ah != nil {
		if err := ah.ingestInterface(ctx, ci.iface, ci.backend); err != nil {
			return fmt.Errorf("ingest: %w", err)
		}
		g.logger.Info("wire.ingest.ok",
			slog.String("central", g.cc.Name),
			slog.String("interface", ci.wireID),
			slog.Bool("hub", true))
		return nil
	}
	g.mu.Lock()
	pipeline, hub := g.pipeline, g.hub
	g.mu.Unlock()
	if err := pipeline.IngestFromBackend(ctx, ci.wireID, ci.iface, ci.backend, g.deps.Writer, hub.ValueSeeder(), g.logger); err != nil {
		return fmt.Errorf("ingest: %w", err)
	}
	g.logger.Info("wire.ingest.ok",
		slog.String("central", g.cc.Name),
		slog.String("interface", ci.wireID),
		slog.Int("devices", unit.ModelRegistry.Len()))

	// Devices of this interface exist now: hub data points naming one of
	// them get their device link. Idempotent across the interfaces.
	assignHubChannels(unit, g.logger)

	// HmIP-RF and HmIP-Wired devices both arrive through the HmIP-RF
	// service, whose paramset descriptions can go stale after a firmware
	// update; the check runs in the background and only reports.
	if unit.Devices != nil && ci.iface == hmenum.InterfaceHmIPRF {
		var addrs []string
		for _, d := range unit.ModelRegistry.List() {
			if d.InterfaceID == ci.wireID && !strings.Contains(d.Address, ":") {
				addrs = append(addrs, d.Address)
			}
		}
		if len(addrs) > 0 {
			//nolint:contextcheck // the check runs asynchronously and must outlive the attempt's ctx
			unit.Devices.ScheduleParamsetConsistencyCheck(
				context.Background(), ci.iface, hmtypes.ParseWireInterfaceID(ci.wireID), addrs, ci.backend,
				func(found []coordinators.ParamsetInconsistency) {
					for _, inc := range found {
						g.logger.Warn("wire.paramset_inconsistency",
							slog.String("central", g.cc.Name),
							slog.String("interface", ci.wireID),
							slog.String("device", inc.DeviceAddress),
							slog.Int("missing", len(inc.MissingParameters)))
					}
				},
			)
		}
	}
	for _, d := range unit.ModelRegistry.List() {
		if d.InterfaceID == ci.wireID {
			d.SetValueLoader(ci.backend)
		}
	}
	seedRelevantInitParameters(ctx, unit, ci.iface, g.logger)
	seedReadableEvents(ctx, unit, ci.iface, g.logger)
	refreshLinkPeers(ctx, unit, ci.wireID, ci.backend, g.logger)
	return nil
}

// settle records the outcome of an interface's first registration and
// ingest. Once every interface has one, the central is announced ready:
// the loaded tally counts the interfaces whose ingest brought devices in.
// An interface that loads after that updates the tally.
func (g *ccuGeneration) settle(ci *ccuInterface, loaded bool) {
	g.mu.Lock()
	if loaded && !ci.ingested {
		ci.ingested = true
	}
	first := !ci.settled
	ci.settled = true
	if first {
		g.settled++
	}
	if loaded {
		g.loaded = 0
		for _, other := range g.ifaces {
			if other.ingested {
				g.loaded++
			}
		}
	}
	total := len(g.cc.Interfaces)
	nowReady := !g.ready && g.settled >= total
	if nowReady {
		g.ready = true
	}
	ready, count := g.ready, g.loaded
	g.mu.Unlock()

	switch {
	case nowReady:
		g.announceReady(count, total)
	case ready && loaded:
		recordCentralReadiness(g.unit, hmenum.ReadinessReady, count, total)
	case !ready:
		recordCentralReadiness(g.unit, hmenum.ReadinessLoadingDevices, count, total)
	}
}

// announceReady finishes the bring-up once every interface has settled:
// the central-wide wiring that must not race the first ingests, then the
// ready latch and its event.
func (g *ccuGeneration) announceReady(loaded, total int) {
	unit, cc := g.unit, g.cc
	g.mu.Lock()
	pipeline, hub := g.pipeline, g.hub
	g.mu.Unlock()

	// Periodic bulk-value reconciliation; absent without a value seeder. It
	// reads the interface list at every run, so an interface attached later
	// is reconciled as well.
	wireLoadAndRefresh(unit, pipeline, g.interfaceSpecs, hub.ValueSeeder(), func(iface hmenum.Interface) (backends.Operations, bool) {
		b := g.backendReg.operations(WireInterfaceID(cc.Name, iface))
		return b, b != nil
	}, g.logger)
	// Hot-plug ingest, installed after the first ingests so a newDevices
	// callback racing them cannot hydrate a device twice: before this the
	// callback only books the device, which the ingest's own listDevices
	// brings in anyway.
	if g.handlers != nil {
		unit.SetDeviceIngestFn(newHotplugIngestor(
			unit, pipeline, g.deps.Writer, hub.ValueSeeder(), g.backendReg.operations, hub.RefreshMetadata, g.logger,
		))
		g.addClose(func() { unit.SetDeviceIngestFn(nil) })
	}
	hub.WireLate(unit, g.deps.Writer)

	resolveCentralWaiting(unit)
	unit.MarkSouthboundReady()
	unit.EventBus.Publish(hmevent.CentralSouthboundReadyEvent{Base: hmevent.NewBase(), CentralName: cc.Name})
	recordCentralReadiness(unit, hmenum.ReadinessReady, loaded, total)
	if unit.Hub != nil && !unit.Hub.HasSysvarValueWriter() && unit.Features().Available(hmenum.FeatureHubSysvars) {
		g.logger.Warn("wire.hub.sysvar_writer.missing",
			slog.String("central", cc.Name),
			slog.String("impact", "alarm sysvar mirror and every sysvar write will fail"))
	}
	g.logger.Info("wire.central.ready", slog.String("central", cc.Name))
}

// afterReconnect reads back what the interface may have missed while it
// was not registered or its events did not flow: the devices the system no
// longer lists, the links, the hub data, then a full value reseed of the interface.
// An interface whose first ingest has not run yet has nothing to read
// back; its ingest starts on the connected state that follows.
func (g *ccuGeneration) afterReconnect(ctx context.Context, name string) error {
	iface := hmenum.Interface(name)
	g.mu.Lock()
	pipeline, hub := g.pipeline, g.hub
	ci := g.ifaces[iface]
	g.mu.Unlock()
	if pipeline == nil || hub == nil || ci == nil || !ci.ingested {
		return nil
	}
	if err := g.pruneUnlisted(ctx, ci); err != nil {
		return err
	}
	var refresher hubRefresher
	if g.unit.Hub != nil {
		refresher = g.unit.Hub
	}
	// Links can have changed unseen as well. Read before the values, so that
	// the reseed reaches a newly linked thermostat.
	refreshLinkPeers(ctx, g.unit, ci.wireID, ci.backend, g.logger)
	hubRefresh := refreshHubAfterRecovery(refresher, g.cc.Name, g.logger)
	return newRecoveryLoadData(hubRefresh, pipeline, iface, hub.ValueSeeder(), g.logger)(ctx)
}

// pruneUnlisted deletes the interface's devices the system no longer
// lists. A device removed while the interface was not registered, or while
// a box's stream had a gap, sends no deleteDevices this process could have
// seen, and the inventory exchange that follows a registration does not make
// up for it: rfd names a removed device with deleteDevices only when the
// registering side's listDevices answer still contains it (OpenCCU-Base
// src/libhsscomm/HSSManager.cpp:283-343), and
// [CallbackHandlers.ListDevices] answers with an empty list. The
// openccu-lite connection's exchange only announces devices. An empty listing deletes nothing: an interface
// that lists no device while this process holds some is taken as not
// loaded yet, not as emptied.
func (g *ccuGeneration) pruneUnlisted(ctx context.Context, ci *ccuInterface) error {
	descs, err := ci.backend.ListDevices(ctx)
	if err != nil {
		return fmt.Errorf("list devices: %w", err)
	}
	wire := hmtypes.ParseWireInterfaceID(ci.wireID)
	held := g.unit.DeviceRegistry.Addresses(wire)
	if len(descs) == 0 {
		if len(held) > 0 {
			g.logger.Warn("wire.reconnect.empty_listing",
				slog.String("central", g.cc.Name),
				slog.String("interface", ci.wireID),
				slog.Int("held", len(held)),
				slog.String("impact", "no device pruned"))
		}
		return nil
	}
	listed := make(map[string]bool, len(descs))
	for i := range descs {
		listed[descs[i].Address] = true
	}
	var gone []string
	for _, addr := range held {
		if !listed[addr] {
			gone = append(gone, addr)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	g.logger.Info("wire.reconnect.prune",
		slog.String("central", g.cc.Name),
		slog.String("interface", ci.wireID),
		slog.Int("devices", len(gone)))
	g.handlers.dropUnlisted(ctx, wire, gone)
	return nil
}

// readinessChanged mirrors the connection's readiness gate onto the
// central's startup component.
func (g *ccuGeneration) readinessChanged(phase ccu.ReadinessPhase, reason string) {
	if phase == ccu.ReadinessWaiting {
		g.logger.Info("wire.ccu.not_ready", slog.String("central", g.cc.Name), slog.String("reason", reason))
		recordCentralWaiting(g.unit)
	}
}

// interfaceSpecs returns the generation's interface list: the configured
// interfaces and every one attached since.
func (g *ccuGeneration) interfaceSpecs() []config.InterfaceSpec {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.cc.Interfaces)
}

// teardownInterfaces releases what the interfaces registered locally.
func (g *ccuGeneration) teardownInterfaces() {
	g.mu.Lock()
	ifaces := make([]*ccuInterface, 0, len(g.ifaces))
	for _, ci := range g.ifaces {
		ifaces = append(ifaces, ci)
	}
	g.mu.Unlock()
	for _, ci := range ifaces {
		g.teardownInterface(ci)
	}
}

// teardownInterface releases what one interface registered locally.
func (g *ccuGeneration) teardownInterface(ci *ccuInterface) {
	if ci.poller != nil {
		ci.poller.Close()
	}
	if ci.backend != nil {
		g.deps.Writer.Deregister(g.cc.Name, hmtypes.ParseWireInterfaceID(ci.wireID))
	}
	if g.unit.Clients != nil {
		g.unit.Clients.Remove(ci.wireID)
	}
	if g.unit.MetricsClients != nil && ci.ic != nil {
		g.unit.MetricsClients.Deregister(ci.iface)
	}
}

// connectionStats is the [client.Supervision] of one interface.
type connectionStats struct {
	conn  *ccu.Connection
	iface string
}

// CallStats implements [client.Supervision].
func (s connectionStats) CallStats() (rpcrel.Stats, bool) {
	st, err := s.conn.CallStats(s.iface)
	return st, err == nil
}

// recoverySource is the [connwatch.Source] of a generation: the watcher's
// bookkeeping, keyed by wire interface id.
type recoverySource struct{ g *ccuGeneration }

func (s recoverySource) ifaceFor(interfaceID string) (hmenum.Interface, bool) {
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	for iface := range s.g.served {
		if WireInterfaceID(s.g.cc.Name, iface) == interfaceID {
			return iface, true
		}
	}
	return "", false
}

// Owns implements [connwatch.Source].
func (s recoverySource) Owns(interfaceID string) bool {
	_, ok := s.ifaceFor(interfaceID)
	return ok
}

// InRecovery implements [connwatch.Source].
func (s recoverySource) InRecovery() bool { return s.g.watcher.InRecovery() }

// States implements [connwatch.Source].
func (s recoverySource) States() map[string]connwatch.RecoveryState {
	return s.g.watcher.RecoveryStates()
}

// Reconnect implements [connwatch.Source]. The wait is bounded by
// [reconnectWaitLimit] whatever ctx allows: the connection answers nothing
// while the CCU is down, and a request must not hang on it.
func (s recoverySource) Reconnect(ctx context.Context, interfaceID string) error {
	iface, ok := s.ifaceFor(interfaceID)
	if !ok {
		return connwatch.ErrNotOwned
	}
	ctx, cancel := context.WithTimeout(ctx, reconnectWaitLimit)
	defer cancel()
	err := s.g.watcher.Reconnect(ctx, s.g.conn, string(iface))
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("reconnect %s: no outcome within %s; the connection keeps recovering: %w", interfaceID, reconnectWaitLimit, err)
	}
	return err
}

// connectionHealthObserver files every call of the connection on the
// central's health tracker: an interface call under the interface's init
// id, a JSON-RPC or ReGa call — the connection's web side, which carries no
// interface — under the hub's component.
type connectionHealthObserver struct {
	iface hmrpc.Observer
	web   hmrpc.Observer
	id    func(iface string) string
}

type healthRoute struct {
	obs  hmrpc.Observer
	span hmrpc.Span
}

// Start implements [hmrpc.Observer].
func (o connectionHealthObserver) Start(ctx context.Context, call hmrpc.Context) hmrpc.Span {
	if call.Interface == "" {
		return healthRoute{obs: o.web, span: o.web.Start(ctx, call)}
	}
	call.Interface = o.id(call.Interface)
	return healthRoute{obs: o.iface, span: o.iface.Start(ctx, call)}
}

// End implements [hmrpc.Observer].
func (o connectionHealthObserver) End(span hmrpc.Span, result hmrpc.Result) {
	if r, ok := span.(healthRoute); ok {
		r.obs.End(r.span, result)
	}
}

// observeCircuitChange logs one breaker transition and counts it; the
// watcher has already published it on the bus, and the diagnosis recorder
// turns an open breaker into circuit-open.
func observeCircuitChange(unit *central.Unit, interfaceID string, from, to hmenum.CircuitState, logger *slog.Logger) {
	if logger != nil {
		logger.Info("circuit-breaker state changed",
			slog.String("central", unit.Name()),
			slog.String("interface_id", interfaceID),
			slog.String("from", from.String()),
			slog.String("to", to.String()))
	}
	if obs := unitObserver(unit); obs != nil {
		obs.ObserveCounter(metrics.MetricKeys.CircuitStateTransition(interfaceID).String(), 1)
	}
}

// observeCallCoalesced counts one read that joined an identical read in
// flight: one call saved.
func observeCallCoalesced(unit *central.Unit, interfaceID string) {
	if obs := unitObserver(unit); obs != nil {
		obs.ObserveCounter(metrics.MetricKeys.CoalescerCoalesced(interfaceID).String(), 1)
	}
}

// addonHub is a hub session that serves an add-on interface itself rather
// than through the device pipeline: openccu-lite's Logic add-on, whose
// devices become the hub's system variables and programs and never device
// models (ADR 0097, point 7). The generation hands it the interface's
// ingest and connection states; the lite handler hands it its callbacks.
type addonHub interface {
	// servesInterface reports whether iface is the hub's, not the pipeline's.
	servesInterface(iface hmenum.Interface) bool
	// ingestInterface loads the interface's objects in place of the device
	// ingest.
	ingestInterface(ctx context.Context, iface hmenum.Interface, backend backends.Operations) error
	// interfaceState follows the interface's connection state.
	interfaceState(iface hmenum.Interface, to hmenum.ClientState)
}

// addonHubFor returns the generation's hub session when it serves iface
// itself, nil otherwise.
func (g *ccuGeneration) addonHubFor(iface hmenum.Interface) addonHub {
	g.mu.Lock()
	hub := g.hub
	g.mu.Unlock()
	if ah, ok := hub.(addonHub); ok && ah.servesInterface(iface) {
		return ah
	}
	return nil
}

// transportOf names how the daemon reaches iface: a system that streams its
// events (openccu-lite) is reached through its HTTP API, a CCU interface
// over BIN-RPC or XML-RPC by the interface.
func transportOf(callsBack bool, iface hmenum.Interface) string {
	switch {
	case !callsBack:
		return "occulited"
	case iface.IsBINRPC():
		return "binrpc"
	default:
		return "xmlrpc"
	}
}
