// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"sync/atomic"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
)

// callbackReceiver is the daemon's one callback receiver: the XML-RPC
// listener every CCU interface process calls back on (routed by the
// central's secret path, `/RPC2/<segment>`) and the BIN-RPC listener CUxD calls back on
// (routed by the interface id in every call).
//
// The two listeners share one [receiver.Receiver] because a central's
// connection registers its XML-RPC route and its CUxD route on the same
// receiver. A bind failure of one listener still must not take the other
// down — a taken BIN-RPC port would otherwise silence every CCU, not only
// CUxD — so [bindCallbackReceiver] falls back to the listener that binds
// and records the failure of the other.
type callbackReceiver struct {
	// recv is nil when neither listener bound.
	recv *receiver.Receiver
	// xmlrpcErr and binrpcErr are the listen failures, when there were
	// any. Non-nil means the daemon has no push path over that protocol;
	// the caller reports it as a /health component.
	xmlrpcErr, binrpcErr error
	// refusals logs every connection the allowed callback sources refused,
	// for the diagnostic reports.
	refusals *diagnosis.RefusalLog
}

// xmlrpcPort and binrpcPort are the effective ports, 0 for a listener that
// did not bind.
func (c *callbackReceiver) xmlrpcPort() int {
	if c.recv == nil {
		return 0
	}
	return int(c.recv.XMLRPCAddr().Port())
}

func (c *callbackReceiver) binrpcPort() int {
	if c.recv == nil {
		return 0
	}
	return int(c.recv.BINRPCAddr().Port())
}

// callbackBindHost is the host both listeners bind to; an empty
// `callback.host` binds every interface.
func callbackBindHost(cfg *config.Config) string {
	if cfg.Callback.Host == "" {
		return "0.0.0.0"
	}
	return cfg.Callback.Host
}

// xmlrpcListen is the XML-RPC listener's bind spec. When
// `callback.port_range` is set the range wins over `callback.port`: the
// config defaults fill the port with 8120 on every load, so a rule that
// consulted the range only for port 0 would never reach it.
func xmlrpcListen(cfg *config.Config) (*receiver.Listen, error) {
	l := &receiver.Listen{Host: callbackBindHost(cfg), Port: cfg.Callback.Port}
	if cfg.Callback.PortRange != "" {
		lo, hi, err := config.ParsePortRange(cfg.Callback.PortRange)
		if err != nil {
			return nil, fmt.Errorf("callback: %w", err)
		}
		l.Port = 0
		l.PortRange = &receiver.PortRange{Lo: lo, Hi: hi}
	}
	return l, nil
}

// callbackPeerShare is how many of the XML-RPC listener's slots one address may
// hold: three quarters, so one peer cannot keep the other CCUs out. Counted on
// an OpenCCU, HmIP-RF and VirtualDevices hold one connection and rfd up to
// three, so the 48 of the default 64 leave room for several CCUs that a NAT or
// a container network shows under one address.
//
// Below [minSharedCallbackSlots] there is no share (0): it could be less than
// one CCU needs, and a connection above it is closed where the cap of the
// listener lets it wait.
//
// The BIN-RPC listener has no share. CUxD opens a connection per event and
// does not repeat one that is refused, so a share would lose values while the
// daemon is slow; the cap of the listener makes them wait.
func callbackPeerShare(slots int) int {
	if slots < minSharedCallbackSlots {
		return 0
	}
	return slots - slots/4
}

const minSharedCallbackSlots = 16

// bindCallbackReceiver binds both callback listeners on one receiver. The
// advertised host is not set here: it is resolved per central
// (callbackHostFor), so a daemon serving a co-located and an external CCU
// announces loopback to the first and its LAN address to the second.
//
// When the pair cannot bind, each listener is bound on its own to find the
// one that failed, and the receiver keeps the one that bound.
func bindCallbackReceiver(cfg *config.Config, allowlist func() []netip.Prefix, logger *slog.Logger) *callbackReceiver {
	health := &callbackHealthHandler{}
	refusals := diagnosis.NewRefusalLog()
	warn := newRefusalWarning(logger)
	base := receiver.Config{
		PeerAllowlist: allowlist,
		OnPeerRefused: func(p receiver.RefusedPeer) {
			refusals.Record(p.Listener.String(), p.Remote.Addr(), p.Time)
			warn.refused(p.Listener.String(), p.Remote.Addr(), p.Time)
		},
		MaxConnections: cfg.Callback.MaxConnections,
		Fallback:       health,
		Logger:         logger.With(slog.String("component", "callback")),
	}
	bin := &receiver.Listen{Host: callbackBindHost(cfg), Port: cfg.Callback.BinPort}
	xml, xmlErr := xmlrpcListen(cfg)
	if xml != nil {
		xml.MaxConnectionsPerPeer = callbackPeerShare(cfg.Callback.MaxConnections)
	}

	out := &callbackReceiver{xmlrpcErr: xmlErr, refusals: refusals}
	bindWith := func(x, b *receiver.Listen) (*receiver.Receiver, error) {
		c := base
		c.XMLRPC, c.BINRPC = x, b
		return receiver.New(c)
	}
	if xml != nil {
		r, err := bindWith(xml, bin)
		if err == nil {
			out.recv = r
		} else if r, xmlErr = bindWith(xml, nil); xmlErr == nil {
			// XML-RPC binds alone, so the pair failed on BIN-RPC.
			out.recv, out.binrpcErr = r, err
		}
		out.xmlrpcErr = xmlErr
	}
	if out.recv == nil && out.binrpcErr == nil {
		out.recv, out.binrpcErr = bindWith(nil, bin)
	}
	if out.recv != nil {
		health.recv.Store(out.recv)
	}
	return out
}

// wireCallbackReceiver binds the callback receiver and starts serving it on
// a context of its own. A bind failure is logged, not fatal: the daemon
// stays reachable and reconfigurable, and the caller reports the failure
// as a /health component. The teardown stops the listeners and returns
// once every callback in flight has finished.
func wireCallbackReceiver(ctx context.Context, cfg *config.Config, allowlist func() []netip.Prefix, logger *slog.Logger) (cb *callbackReceiver, teardown func()) {
	cb = bindCallbackReceiver(cfg, allowlist, logger)
	if cb.xmlrpcErr != nil {
		logger.Warn("callback.start.failed", slog.String("err", cb.xmlrpcErr.Error()))
	}
	if cb.binrpcErr != nil {
		logger.Warn("callback.binrpc.start.failed", slog.String("err", cb.binrpcErr.Error()))
	}
	if cb.recv == nil {
		return cb, func() {}
	}
	if err := cb.recv.Start(ctx); err != nil {
		// Start fails only on a closed or already started receiver, and
		// this one was bound just above.
		logger.Warn("callback.start.failed", slog.String("err", err.Error()))
	}
	if a := cb.recv.XMLRPCAddr(); a.IsValid() {
		logger.Info("callback.listen", slog.String("addr", a.String()), slog.Int("port", int(a.Port())))
	}
	if a := cb.recv.BINRPCAddr(); a.IsValid() {
		logger.Info("callback.binrpc.listen", slog.String("addr", a.String()), slog.Int("port", int(a.Port())))
	}
	recv := cb.recv
	return cb, func() {
		if err := recv.Close(); err != nil {
			logger.Warn("callback.stop", slog.String("err", err.Error()))
		}
	}
}

// callbackHealthHandler answers `GET /health` on the XML-RPC callback
// port, the liveness probe of the listener itself (the daemon's /health is
// on the REST port). Every other path the receiver does not route is
// answered 404.
//
// Example response:
//
//	{"status":"healthy","started":true,"centrals_count":1,
//	 "request_count":42,"error_count":0,"listen_address":"0.0.0.0:8120"}
//
// The port asks for no login, so the names of the centrals stay out: they are
// the first half of every interface id.
type callbackHealthHandler struct {
	// recv is stored once the receiver is bound; the handler is part of
	// the receiver's config, so it exists first.
	recv atomic.Pointer[receiver.Receiver]
}

func (h *callbackHealthHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	recv := h.recv.Load()
	if r.URL.Path != "/health" || r.Method != http.MethodGet || recv == nil {
		http.NotFound(w, r)
		return
	}
	st := recv.Stats()
	status := "healthy"
	if !st.Started {
		status = "stopped"
	}
	body := map[string]any{
		"status":         status,
		"started":        st.Started,
		"centrals_count": len(st.XMLRPCRoutes),
		"request_count":  st.XMLRPCRequests,
		"error_count":    st.XMLRPCUnroutable,
		"listen_address": recv.XMLRPCAddr().String(),
	}
	data, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}
