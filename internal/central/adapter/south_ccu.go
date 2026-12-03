// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// ccuProfile is the south profile of a CCU with ReGaHss and the WebUI
// JSON-RPC: readiness and hub liveness both come from the OCCU boot marker
// CGI.
type ccuProfile struct {
	readiness *ccuReadinessProbe
	liveness  LivenessProbe
}

// newCCUProfile builds the CCU profile for cc.
func newCCUProfile(cc *config.CentralConfig) *ccuProfile {
	p := &ccuProfile{readiness: newCCUReadinessProbe(*cc)}
	// Without a host there is nothing to poll; the hub plane then folds to
	// reachable on the interface state alone, as it always has.
	if cc.Host != "" {
		p.liveness = &ccuLivenessProbe{
			client: regaLivenessClient(*cc),
			url:    ccuBaseURLFor(*cc) + checkRegaPath,
		}
	}
	return p
}

// SystemType implements [SouthProfile].
func (*ccuProfile) SystemType() hmenum.SystemType { return hmenum.SystemTypeCCU }

// Readiness implements [SouthProfile].
func (p *ccuProfile) Readiness() ReadinessProbe { return p.readiness }

// Liveness implements [SouthProfile].
func (p *ccuProfile) Liveness() LivenessProbe { return p.liveness }

// Events implements [SouthProfile]: the CCU pushes to the daemon's shared
// XML-RPC callback server (and, for CUxD, the BIN-RPC one).
func (*ccuProfile) Events() EventIngress { return ccuEventIngress{} }

// SystemServices implements [SouthProfile]: ReGa scripts and JSON-RPC
// calls through the central's primary backend.
func (*ccuProfile) SystemServices(unit *central.Unit, deps WireDeps) central.SystemServices {
	return newCCUSystemServices(unit, deps.Writer)
}

// ccuEventIngress builds the central's callback handler. It registers no
// route and announces nothing: each bring-up generation's ccu.Connection
// registers the routes on the shared receiver and announces them with
// `init`. The handler outlives the generations, so operator state set on it
// at runtime (the deferred device creation) survives a re-init.
type ccuEventIngress struct{}

// Attach implements [EventIngress].
func (ccuEventIngress) Attach(cc *config.CentralConfig, unit *central.Unit, deps WireDeps, logger *slog.Logger) (
	handlers *CallbackHandlers, callbackURL string, detach func(),
) {
	handlers = NewCallbackHandlers(unit, logger)
	if deps.Writer != nil {
		handlers.SetWriter(deps.Writer)
	}
	handlers.SetDelayNewDeviceCreation(cc.Behavior.DelayNewDeviceCreationEnabled())
	return handlers, "", handlers.Stop
}

// ccuLivenessProbe polls the boot marker CGI and classifies the answer with
// [probeRegaLiveness]: a hung ReGa is a non-OK answer, not a missing one.
type ccuLivenessProbe struct {
	client *http.Client
	url    string
}

// Probe implements [LivenessProbe].
func (p *ccuLivenessProbe) Probe(ctx context.Context) systemProbeResult {
	return probeRegaLiveness(ctx, p.client, p.url)
}
