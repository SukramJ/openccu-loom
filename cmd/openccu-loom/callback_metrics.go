// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"sync"
	"time"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/metrics"
)

// callbackMetrics fans the callback routes' observations out onto the
// per-central metrics observers, which is what fills the `rpc_server`
// section of `GET /api/v1/diagnostics`. Without it the section renders
// permanent zeroes — and a zero error count next to a zero request count
// reads as a confident 100 % success rate rather than as "nothing was
// measured".
//
// Every callback route belongs to one central, and the central registers
// it, so the scope is fixed at registration: [callbackMetrics.ForCentral]
// hands the central's routes an observer bound to its name. The routing key
// a listener matched (the central name for XML-RPC, the interface id for
// BIN-RPC) is never mapped back to a central.
type callbackMetrics struct {
	reg *central.Registry

	mu sync.Mutex
	// inFlight counts callbacks currently being dispatched, per central.
	// It is kept here rather than taken from the listeners because a
	// listener serves every central at once, so its own count would
	// report the same daemon-wide number for each of them.
	inFlight map[string]int
}

// newCallbackMetrics returns the sink every central's callback routes
// report to.
func newCallbackMetrics(reg *central.Registry) *callbackMetrics {
	return &callbackMetrics{reg: reg, inFlight: make(map[string]int)}
}

// ForCentral returns the observer for the callback routes of the central
// named centralName.
func (m *callbackMetrics) ForCentral(centralName string) receiver.Observer {
	return centralCallbackObserver{m: m, central: centralName}
}

// centralCallbackObserver is one central's [receiver.Observer].
type centralCallbackObserver struct {
	m       *callbackMetrics
	central string
}

// CallbackStarted implements [receiver.Observer].
func (o centralCallbackObserver) CallbackStarted(_, _ string) {
	obs := o.m.observerOf(o.central)
	if obs == nil {
		return
	}
	o.m.mu.Lock()
	o.m.inFlight[o.central]++
	n := o.m.inFlight[o.central]
	o.m.mu.Unlock()
	obs.ObserveGauge(metrics.MetricKeys.RPCServerActiveTasks().String(), float64(n))
}

// CallbackFinished implements [receiver.Observer]. A callback counts as
// failed when its handler returned an error, which the CCU sees as a fault.
func (o centralCallbackObserver) CallbackFinished(_, _ string, d time.Duration, err error) {
	obs := o.m.observerOf(o.central)
	if obs == nil {
		return
	}
	o.m.mu.Lock()
	if o.m.inFlight[o.central] > 0 {
		o.m.inFlight[o.central]--
	}
	n := o.m.inFlight[o.central]
	o.m.mu.Unlock()

	obs.ObserveGauge(metrics.MetricKeys.RPCServerActiveTasks().String(), float64(n))
	obs.ObserveCounter(metrics.MetricKeys.RPCServerRequest().String(), 1)
	obs.ObserveLatency(metrics.MetricKeys.RPCServerRequestLatency().String(),
		float64(d.Nanoseconds())/float64(time.Millisecond))
	if err != nil {
		obs.ObserveCounter(metrics.MetricKeys.RPCServerError().String(), 1)
	}
}

// observerOf returns the metrics observer of the named central. It is
// resolved on every callback, not at registration: the aggregator is wired
// after the routes, and a callback arriving during bring-up is dropped from
// the metrics rather than counted nowhere visible.
func (m *callbackMetrics) observerOf(centralName string) *metrics.Observer {
	if m.reg == nil {
		return nil
	}
	u, ok := m.reg.Get(centralName)
	if !ok || u == nil || u.Aggregator == nil {
		return nil
	}
	return u.Aggregator.Observer()
}
