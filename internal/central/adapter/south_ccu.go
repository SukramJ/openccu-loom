// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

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
// JSON-RPC: the interface processes call back, and hub liveness comes from
// the OCCU boot marker CGI.
type ccuProfile struct {
	liveness LivenessProbe
}

// newCCUProfile builds the CCU profile for cc.
func newCCUProfile(cc *config.CentralConfig) *ccuProfile {
	p := &ccuProfile{}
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

// Liveness implements [SouthProfile].
func (p *ccuProfile) Liveness() LivenessProbe { return p.liveness }

// SystemServices implements [SouthProfile]: ReGa scripts and JSON-RPC
// calls through the central's primary backend.
func (*ccuProfile) SystemServices(unit *central.Unit, deps WireDeps) central.SystemServices {
	return newCCUSystemServices(unit, deps.Writer)
}

// newCentralHandlers builds a central's callback handler. It registers no
// route: each bring-up generation's connection registers its routes on the
// shared receiver, or reads the box's event stream, and delivers to it.
func newCentralHandlers(cc *config.CentralConfig, unit *central.Unit, deps WireDeps, logger *slog.Logger) *CallbackHandlers {
	handlers := NewCallbackHandlers(unit, logger)
	if deps.Writer != nil {
		handlers.SetWriter(deps.Writer)
	}
	handlers.SetDelayNewDeviceCreation(cc.Behavior.DelayNewDeviceCreationEnabled())
	return handlers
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
