// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// newRPCOutcomeHook returns the [client.Config.RPCOutcomeHook] that feeds
// one interface's outcomes into its central's metrics observer.
//
// The observer is resolved per call rather than captured: the aggregator
// is attached to the central during boot wiring, which can run after the
// interface clients are built, so a hook that bound it here would stay
// nil for the life of the daemon.
func newRPCOutcomeHook(unit *central.Unit, interfaceID string) func(string, time.Duration, client.RPCOutcome) {
	if unit == nil {
		return nil
	}
	return func(method string, duration time.Duration, outcome client.RPCOutcome) {
		obs := unitObserver(unit)
		if obs == nil {
			return
		}
		ms := float64(duration.Nanoseconds()) / float64(time.Millisecond)
		// A rejected call never reached the CCU, and an ignored one carries
		// an error that is not evidence about the CCU either (a caller
		// cancellation, a permanent semantic fault, or the daemon shedding
		// its own load) — neither belongs in the per-method service
		// durations, which is what the diagnostics `rpc` section renders as
		// service health.
		if outcome != client.RPCOutcomeRejected && outcome != client.RPCOutcomeIgnored {
			obs.ObserveService(method, ms, outcome == client.RPCOutcomeFailed)
		}
		switch outcome {
		case client.RPCOutcomeFailed:
			obs.ObserveCounter(metrics.MetricKeys.CircuitFailure(interfaceID).String(), 1)
		case client.RPCOutcomeRejected:
			obs.ObserveCounter(metrics.MetricKeys.CircuitRejection(interfaceID).String(), 1)
		case client.RPCOutcomeIgnored, client.RPCOutcomeSuccess:
			// Neither is failure evidence about the wire; no counter to bump.
		}
	}
}

// newWriteHook records every write of one interface in the central's
// write-outcome ring, with the north-bound surface its context names.
func newWriteHook(unit *central.Unit, interfaceID string, iface hmenum.Interface) func(context.Context, client.WriteCall) {
	if unit == nil || unit.Diagnoses == nil {
		return nil
	}
	rec := unit.Diagnoses
	return func(ctx context.Context, call client.WriteCall) {
		rec.ObserveWrite(diagnosis.Write{
			InterfaceID: interfaceID,
			Interface:   iface,
			Method:      call.Method,
			Params:      call.Params,
			Started:     call.Started,
			Duration:    call.Duration,
			Err:         call.Err,
			Surface:     hmreqctx.SurfaceFromContext(ctx),
		})
	}
}

// unitObserver resolves the central's metrics observation sink, or nil
// when no aggregator has been attached yet.
func unitObserver(unit *central.Unit) *metrics.Observer {
	if unit == nil || unit.Aggregator == nil {
		return nil
	}
	return unit.Aggregator.Observer()
}

// reliabilityPolicy is the policy of one interface's reliability stack:
// go-hmrpc's defaults, which are the values this daemon has always run
// with, plus the operator's two overrides. A non-positive override keeps
// the default.
//
// The policy is built from [rpcrel.DefaultPolicy] as a whole and changed
// field by field, never assembled from a partial one: the stack fills only
// zero values, so a partly filled throttle class would run with the
// remaining fields switched off.
func reliabilityPolicy(relCfg config.ReliabilityConfig) rpcrel.Policy {
	p := rpcrel.DefaultPolicy()
	if relCfg.CommandRetryInitialDelay > 0 {
		p.Retry.Initial = relCfg.CommandRetryInitialDelay
	}
	// RF duty cycle is a transmit-side concern, so the inter-command delay
	// paces the write class only; reads and control traffic are not gated.
	if relCfg.CommandThrottleInterCommandDelay > 0 {
		p.Throttle.Write.InterCommandDelay = relCfg.CommandThrottleInterCommandDelay
	}
	return p
}
