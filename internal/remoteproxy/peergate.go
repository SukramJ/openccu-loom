// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package remoteproxy

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// SupervisorPeer is the address of the Home Assistant Supervisor on its
// Docker network (../supervisor/supervisor/docker/network.py:188), the only
// host Ingress requests come from. The rest of that network belongs to the
// other add-ons and to the host.
const SupervisorPeer = "172.30.32.2"

// supervisorPrefix is SupervisorPeer as a prefix.
var supervisorPrefix = netip.MustParsePrefix(SupervisorPeer + "/32")

// refusalLogInterval spaces the warnings about refused peers, so a peer that
// keeps trying cannot fill the add-on log.
const refusalLogInterval = time.Minute

// ParsePeer reads a peer address or a network in CIDR notation.
func ParsePeer(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("trusted peer: %w", err)
		}
		if p.Addr().Is4In6() {
			return netip.Prefix{}, fmt.Errorf("trusted peer: write %q as an IPv4 network", s)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("trusted peer: %w", err)
	}
	if a.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("trusted peer: %q must not name an interface", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// peerGate answers 403 to every connection that does not come from the
// trusted peer. The proxy adds the instance's credential to whatever it
// forwards, and only Home Assistant checks who the user is; a peer that
// connects directly has skipped that.
type peerGate struct {
	trusted netip.Prefix
	next    http.Handler
	log     *slog.Logger

	mu       sync.Mutex
	lastWarn time.Time
}

// ServeHTTP implements http.Handler.
func (g *peerGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !g.allowed(r.RemoteAddr) {
		g.warn(r.RemoteAddr)
		http.Error(w, "this add-on answers only through Home Assistant", http.StatusForbidden)
		return
	}
	g.next.ServeHTTP(w, r)
}

// allowed reports whether remoteAddr, the address of the TCP connection, is
// the trusted peer. Forwarding headers are not consulted: any peer sets them.
func (g *peerGate) allowed(remoteAddr string) bool {
	ap, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return false
	}
	return g.trusted.Contains(ap.Addr().Unmap())
}

func (g *peerGate) warn(remoteAddr string) {
	g.mu.Lock()
	now := time.Now()
	due := g.lastWarn.IsZero() || now.Sub(g.lastWarn) >= refusalLogInterval
	if due {
		g.lastWarn = now
	}
	g.mu.Unlock()
	if due {
		g.log.Warn("connection refused: not from the trusted peer",
			"peer", remoteAddr, "trusted", g.trusted.String())
	}
}
