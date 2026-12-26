// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"sukramj.dev/go-hmrpc/ccu"
	"sukramj.dev/go-hmrpc/jsonrpc"

	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// SouthProfile is a central's south-bound strategy: where the facts the
// bring-up depends on come from. It is selected once per central by
// [southProfileFor] from the central's system type, and it is the only place
// the system type is looked at — everything downstream of a source (the
// XML-RPC client, the description and paramset pipeline, the callback
// handlers, the model, every north-bound adapter) is shared.
//
// The boundary sits at "where does this fact come from", not at "which
// protocol": a CCU and an openccu-lite system speak the same XML-RPC to the
// same interface processes, but they signal readiness, deliver events and
// hold names in entirely different places.
type SouthProfile interface {
	// SystemType reports which system this profile talks to.
	SystemType() hmenum.SystemType
	// Liveness is the probe every bring-up generation polls
	// ([runLivenessPoll]); the MQTT hub plane's gate and the diagnosis
	// recorder read its outcomes. Nil means "no probe": the plane folds to
	// reachable on the interface state alone.
	Liveness() LivenessProbe
	// SystemServices returns the central's management ports (power, the
	// astro position, the firmware download). They are installed once, when
	// the central's bring-up handle is built, so a request made while the
	// system is still booting reaches the same ports as one made later;
	// each resolves what it needs at call time.
	SystemServices(unit *central.Unit, deps WireDeps) central.SystemServices
	// BringUpHub is the first step of every bring-up generation: identity,
	// hub model and metadata. It runs in the connection's BeforeRegister
	// hook, which retries it until it succeeds; nothing else is wired before
	// it, so a retry starts clean.
	BringUpHub(ctx context.Context, in HubBringUpInput) (HubSession, error)
	// configureConnection completes cfg, the go-hmrpc connection of one
	// bring-up generation, with the system's part: its system type, where
	// its interfaces are, how it authenticates and how its events arrive.
	// It returns the configured interfaces the connection serves; the
	// generation settles every other one as not loaded.
	configureConnection(g *ccuGeneration, cfg *ccu.Config) (served map[hmenum.Interface]bool)
	// addonInterfaces returns the interfaces the system's add-ons provide,
	// which the generation serves on top of the configured ones (ADR 0097).
	// It is read again whenever the connection reports that the system's
	// interface set changed; the generation attaches every one it does not
	// carry yet. A system without add-ons returns none.
	addonInterfaces(g *ccuGeneration) []hmenum.Interface
	// callsBack reports whether the system's interface processes call the
	// daemon back on the callback receiver, so an interface's events depend
	// on a bound listener and an announced host. A system that streams its
	// events instead needs neither.
	callsBack() bool
	// connectionStarted runs once the generation's connection has started.
	connectionStarted(g *ccuGeneration)
}

// HubBringUpInput is what a profile's hub bring-up needs from the
// composition root.
type HubBringUpInput struct {
	Cfg    *config.Config
	CC     *config.CentralConfig
	Unit   *central.Unit
	Deps   WireDeps
	Logger *slog.Logger
	// JSONRPC is the JSON-RPC session the hub runs on when the central's
	// connection already holds one (ccu.Connection.JSONRPC): the CCU then
	// sees one session per central rather than one per consumer. Nil lets
	// the hub open its own.
	JSONRPC *jsonrpc.Client
}

// HubSession is one bring-up generation's south-side state: the metadata the
// pipeline stamps at ingest and the sources every interface wiring draws on.
// It lives until the generation is torn down ([HubSession.Close]).
type HubSession interface {
	// Data is the metadata snapshot the pipeline stamps at ingest.
	Data() HubData
	// Transports is the per-interface transport strategy.
	Transports() InterfaceTransports
	// ValueSeeder returns nil when the system offers no bulk value source;
	// data points then start empty and fill from events and on-demand reads.
	ValueSeeder() ValueSeeder
	// RefreshMetadata runs before a hot-plug ingest so a new device carries
	// its name. A failure is logged by the caller, never fatal.
	RefreshMetadata(ctx context.Context) error
	// Restorer returns nil when the system cannot restore a backup.
	Restorer() BackupRestorer
	// WireLate installs the per-central services that resolve an interface
	// backend at call time; it runs after every interface is wired.
	WireLate(unit *central.Unit, writer *client.ValueWriter)
	// Close releases the generation's hub resources.
	Close()
}

// InterfaceTransports is the per-interface transport strategy of a hub
// session: which backend kind speaks to an interface and what the system
// adds to it.
type InterfaceTransports interface {
	BackendKind(iface hmenum.Interface) backends.Kind
	// JSONCaller is the caller a backend dispatches JSON-only operations
	// on, or nil when the system has none.
	JSONCaller() backends.Caller
	// ConfigureBackend applies system-specific extras to a freshly built
	// backend (script runner, HTTP transport, rename hooks).
	ConfigureBackend(unit *central.Unit, iface hmenum.Interface, b backends.Operations)
}

// ValueSeeder returns the current wire values of one interface, keyed by
// channel address, then parameter. Filtering (edge-trigger parameters) and
// applying stay in the pipeline, so every seeder feeds the model the same
// way.
type ValueSeeder interface {
	SeedValues(ctx context.Context, iface hmenum.Interface, depth SeedDepth) (map[string]map[string]any, error)
}

// SeedDepth tells a seeder how much a caller is willing to pay.
type SeedDepth int

const (
	// SeedCheap is the reload the unit's load-and-refresh function runs
	// ([wireLoadAndRefresh]).
	SeedCheap SeedDepth = iota
	// SeedFull is a boot ingest, a hot-plug or a post-resync reseed.
	SeedFull
)

// LivenessProbe classifies one hub-plane liveness poll. It separates "the
// system answered that it is not serving" from "no answer" from "this
// system cannot be asked", because the hub publisher acts on each
// differently (see [regaLivenessTracker.observe]).
type LivenessProbe interface {
	Probe(ctx context.Context) systemProbeResult
}

// errSystemTypeUnresolved reports a central whose system type is `auto`:
// the bring-up first finds out what answers at its address.
var errSystemTypeUnresolved = errors.New("system type not resolved yet")

// resolvedSystemType maps a detection to the system type a central is
// brought up as; ok is false while nothing identifiable answers. A box
// whose API is still starting is an openccu-lite box already.
func resolvedSystemType(k occulited.DetectionKind) (hmenum.SystemType, bool) {
	switch k {
	case occulited.DetectLite, occulited.DetectLiteNotReady:
		return hmenum.SystemTypeOpenCCULite, true
	case occulited.DetectCCU:
		return hmenum.SystemTypeCCU, true
	case occulited.DetectUnknown:
	}
	return "", false
}

// southProfileFor selects cc's south profile. It is the only place the
// daemon compares a system type; everything downstream works through the
// profile's ports.
func southProfileFor(cc *config.CentralConfig, logger *slog.Logger) (SouthProfile, error) {
	switch st := cc.SystemType.Normalize(); st {
	case hmenum.SystemTypeCCU:
		return newCCUProfile(cc), nil
	case hmenum.SystemTypeOpenCCULite:
		p, err := newLiteProfile(cc, logger)
		if err != nil {
			return nil, err
		}
		return p, nil
	case hmenum.SystemTypeAuto:
		return nil, fmt.Errorf("central %s: %w", cc.Name, errSystemTypeUnresolved)
	default:
		return nil, fmt.Errorf("central %s: unknown system_type %q", cc.Name, cc.SystemType)
	}
}

// southLivenessFor is the hub-plane liveness probe of cc's profile, or nil
// when the profile has none or cannot be built.
func southLivenessFor(cc *config.CentralConfig, logger *slog.Logger) LivenessProbe {
	profile, err := southProfileFor(cc, logger)
	if err != nil {
		return nil
	}
	return profile.Liveness()
}
