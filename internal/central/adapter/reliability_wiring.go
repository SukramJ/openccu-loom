// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	rpcrel "sukramj.dev/go-hmrpc/reliability"
	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// cacheIncidentRecorder resolves the central's incident recorder at
// record time instead of capture time. The persistent recorder is
// installed on the CacheCoordinator during daemon boot and may be
// (re)wired after southbound clients are built, so reliability hooks
// must not bind the concrete recorder when they are installed. A nil
// cache or an uninstalled recorder degrades to a silent no-op —
// incidents are best-effort by contract.
type cacheIncidentRecorder struct {
	cache *coordinators.CacheCoordinator
}

// RecordIncident implements [reliability.IncidentRecorder].
func (r cacheIncidentRecorder) RecordIncident(ctx context.Context, inc reliability.IncidentRecord) error {
	if r.cache == nil {
		return nil
	}
	rec := r.cache.GetIncidentRecorder()
	if rec == nil {
		return nil
	}
	return rec.RecordIncident(ctx, inc)
}

// wireClientReliability installs the ping/pong incident hook on one
// interface client. The hooks of the reliability stack itself are installed
// when the stack is built; see [newReliableCaller].
//
// Call it once per client, right after construction; the hook lives as
// long as the client.
func wireClientReliability(unit *central.Unit, ic *client.InterfaceClient, interfaceID string) {
	if unit == nil || ic == nil {
		return
	}
	reliability.WirePingPongIncidents(ic.PingPong(), cacheIncidentRecorder{cache: unit.Cache}, unit.Name(), interfaceID)
}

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

// newReliableCaller wraps one interface's transport in the go-hmrpc
// reliability stack and installs the daemon's observers on it:
//
//   - breaker transitions are logged, published as
//     [hmevent.CircuitBreakerStateChangedEvent] on the central's bus
//     (consumed by connection recovery, health wiring and the diagnostics
//     event tap), counted on the central's metrics observer and recorded
//     as incidents;
//   - a read that joins an identical read in flight is published as
//     [hmevent.RequestCoalescedEvent] and counted as a call saved;
//   - a call that fails on its last allowed attempt is recorded as a
//     retry-exhausted incident.
//
// The per-call outcomes come from [newRPCOutcomeHook], installed on the
// interface client itself.
func newReliableCaller(
	unit *central.Unit, interfaceID string, transport hmrpc.Caller, relCfg config.ReliabilityConfig, logger *slog.Logger,
) *rpcrel.Caller {
	opts := []rpcrel.Option{rpcrel.WithPolicy(reliabilityPolicy(relCfg))}
	centralName := ""
	if unit != nil {
		centralName = unit.Name()
	}
	if logger != nil {
		opts = append(opts, rpcrel.WithStateListener(func(from, to rpcrel.State) {
			logger.Info(
				"circuit-breaker state changed",
				slog.String("central", centralName),
				slog.String("interface_id", interfaceID),
				slog.String("from", client.CircuitStateOf(from).String()),
				slog.String("to", client.CircuitStateOf(to).String()),
			)
		}))
	}
	if unit != nil {
		bus := unit.EventBus
		rec := cacheIncidentRecorder{cache: unit.Cache}
		opts = append(
			opts,
			rpcrel.WithStateListener(func(from, to rpcrel.State) {
				f, t := client.CircuitStateOf(from), client.CircuitStateOf(to)
				bus.Publish(hmevent.CircuitBreakerStateChangedEvent{
					Base:        hmevent.NewBase(),
					CentralName: centralName,
					InterfaceID: interfaceID,
					From:        f,
					To:          t,
				})
				if obs := unitObserver(unit); obs != nil {
					obs.ObserveCounter(metrics.MetricKeys.CircuitStateTransition(interfaceID).String(), 1)
				}
				// Fire-and-forget: the breaker must not be coupled to the
				// availability of the incident store.
				_ = rec.RecordIncident(context.Background(), circuitIncident(centralName, interfaceID, f, t))
			}),
			rpcrel.WithCoalesceHook(func(key string, waiters int) {
				bus.Publish(hmevent.RequestCoalescedEvent{
					Base:        hmevent.NewBase(),
					CentralName: centralName,
					InterfaceID: interfaceID,
					Key:         key,
					Waiters:     waiters,
				})
				// The hook fires once per joining call, so each firing is
				// one call saved.
				if obs := unitObserver(unit); obs != nil {
					obs.ObserveCounter(metrics.MetricKeys.CoalescerCoalesced(interfaceID).String(), 1)
				}
			}),
			rpcrel.WithExhaustedHook(func(_ string, _ int, err error) {
				msg := "retry: all attempts exhausted"
				if err != nil {
					msg += ": " + err.Error()
				}
				_ = rec.RecordIncident(context.Background(), reliability.IncidentRecord{
					CentralName: centralName,
					InterfaceID: interfaceID,
					Type:        hmenum.IncidentTypeRetryExhausted,
					Severity:    hmenum.IncidentSeverityWarning,
					Message:     msg,
				})
			}),
		)
	}
	return rpcrel.Wrap(transport, opts...)
}

// circuitIncident is the incident one breaker transition records: a trip
// is an error, a probe a warning, a recovery an informational entry.
func circuitIncident(centralName, interfaceID string, from, to hmenum.CircuitState) reliability.IncidentRecord {
	inc := reliability.IncidentRecord{CentralName: centralName, InterfaceID: interfaceID}
	switch to {
	case hmenum.CircuitStateOpen:
		inc.Type = hmenum.IncidentTypeCircuitBreakerTripped
		inc.Severity = hmenum.IncidentSeverityError
		inc.Message = fmt.Sprintf("circuit-breaker tripped: %s → %s", from, to)
	case hmenum.CircuitStateHalfOpen:
		inc.Type = hmenum.IncidentTypeCircuitBreakerOpen
		inc.Severity = hmenum.IncidentSeverityWarning
		inc.Message = fmt.Sprintf("circuit-breaker probing: %s → %s", from, to)
	case hmenum.CircuitStateClosed:
		inc.Type = hmenum.IncidentTypeCircuitBreakerRecovered
		inc.Severity = hmenum.IncidentSeverityInfo
		inc.Message = fmt.Sprintf("circuit-breaker recovered: %s → %s", from, to)
	default:
		inc.Type = hmenum.IncidentTypeCircuitBreakerOpen
	}
	return inc
}

// rpcCallerFunc adapts a function to [hmrpc.Caller].
type rpcCallerFunc func(ctx context.Context, method string, params ...value.Value) (value.Value, error)

// Call implements [hmrpc.Caller].
func (f rpcCallerFunc) Call(ctx context.Context, method string, params ...value.Value) (value.Value, error) {
	return f(ctx, method, params...)
}
