// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// liteProfile is the south profile of an openccu-lite system: everything
// goes through the occulited HTTP API with the central's token — the
// XML-RPC proxy to the interface processes, the event stream that replaces
// the callback registration, the metadata and system APIs.
type liteProfile struct {
	cc       config.CentralConfig
	client   *occulited.Client
	liveness *liteLivenessProbe
	logger   *slog.Logger
	// eventsOptions tunes the connection's event stream reader (heartbeat
	// deadline, backoff); zero fields take the client's defaults.
	eventsOptions occulited.EventsOptions

	// featMu guards what the feature set is derived from: the scopes last
	// read (nil until the first read) and the generation whose Logic
	// interface runs (nil while none does).
	featMu     sync.Mutex
	granted    map[string]bool
	logicGen   *logicHub
	logicState logicAddonState
}

// newLiteProfile builds the profile for cc. It fails only for a
// configuration the client cannot use (a malformed pin).
func newLiteProfile(cc *config.CentralConfig, logger *slog.Logger) (*liteProfile, error) {
	if logger == nil {
		logger = slog.Default()
	}
	cfg := occulited.Config{
		BaseURL:            ccuBaseURLFor(*cc),
		Token:              cc.APIToken,
		TLSFingerprint:     cc.TLSFingerprint,
		InsecureSkipVerify: cc.TLSInsecureSkipVerify,
		Logger:             logger.With(slog.String("central", cc.Name)),
	}
	if cc.APITokenFile != "" {
		// Read per request: occulited mints an add-on's token anew at
		// every start, so a copied value would go stale the moment the
		// box's daemon restarts underneath a running loom.
		cfg.TokenSource = occulited.FileToken(cc.APITokenFile)
	}
	client, err := occulited.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("central %s: occulited client: %w", cc.Name, err)
	}
	return &liteProfile{
		cc:       *cc,
		client:   client,
		liveness: &liteLivenessProbe{client: client},
		logger:   logger,
	}, nil
}

// SystemType implements [SouthProfile].
func (*liteProfile) SystemType() hmenum.SystemType { return hmenum.SystemTypeOpenCCULite }

// Liveness implements [SouthProfile].
func (p *liteProfile) Liveness() LivenessProbe { return p.liveness }

// SystemServices implements [SouthProfile]: the box's system API, gated
// on the central's feature set.
func (p *liteProfile) SystemServices(unit *central.Unit, _ WireDeps) central.SystemServices {
	return newLiteSystem(p, unit).services()
}

// liteLivenessProbe classifies the hub plane's liveness poll from the
// health read. A box that cannot be asked (the token was revoked) is not
// evidence either way, like a CCU whose readiness CGI is behind auth.
type liteLivenessProbe struct {
	client *occulited.Client
}

// Probe implements [LivenessProbe].
func (p *liteLivenessProbe) Probe(ctx context.Context) systemProbeResult {
	health, err := p.client.Health(ctx)
	if err != nil {
		var apiErr *occulited.APIError
		if errors.As(err, &apiErr) && (apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden) {
			return regaProbeUnsupported
		}
		return regaProbeNoAnswer
	}
	if !health.OK {
		return regaProbeNotServing
	}
	return regaProbeServing
}

// liteTransports is the per-interface transport strategy of an
// openccu-lite session: the lite backend, and the backends recorded for the
// value seeder.
type liteTransports struct {
	client   *occulited.Client
	backends *liteBackendSet
}

// BackendKind implements [InterfaceTransports].
func (*liteTransports) BackendKind(hmenum.Interface) backends.Kind { return backends.KindOpenCCULite }

// JSONCaller implements [InterfaceTransports]: the box has no JSON-RPC.
func (*liteTransports) JSONCaller() backends.Caller { return nil }

// ConfigureBackend implements [InterfaceTransports]: it records the
// backend for the value seeder's per-channel reads, and gives it the
// box's paramset description route, so hydrating an interface reads its
// descriptions in one request per paramset instead of one XML-RPC call
// per channel. The route is a plain API call of the box: it does not pass
// the connection's reliability stack, like the state and metadata reads
// beside it.
func (t *liteTransports) ConfigureBackend(_ *central.Unit, iface hmenum.Interface, b backends.Operations) {
	t.backends.put(iface, b)
	if lb, ok := b.(*backends.LiteBackend); ok && t.client != nil {
		lb.SetParamsetDescriptionBatch(func(ctx context.Context, addresses []string, key hmenum.ParamsetKey) (occulited.ParamsetDescriptions, error) {
			return t.client.ParamsetDescriptions(ctx, string(iface), addresses, string(key))
		})
	}
}

// liteBackendSet holds a session's per-interface backends.
type liteBackendSet struct {
	mu sync.RWMutex
	m  map[hmenum.Interface]backends.Operations
}

func (s *liteBackendSet) put(iface hmenum.Interface, b backends.Operations) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = make(map[hmenum.Interface]backends.Operations)
	}
	s.m[iface] = b
}

func (s *liteBackendSet) get(iface hmenum.Interface) backends.Operations {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.m[iface]
}
