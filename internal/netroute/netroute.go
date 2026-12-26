// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package netroute reads what the host's routing says about a peer: the
// local address the kernel picks toward it, and the host's own addresses.
// The callback host detection and the diagnostic probes read the same
// answer from here.
package netroute

import (
	"context"
	"net"
	"net/netip"
)

// EgressToward opens a throw-away UDP socket toward host and reads back
// the local address the kernel picked. No packet is sent: a UDP dial only
// binds. Returns "" when host is empty or the bind fails.
func EgressToward(host string) string {
	if host == "" {
		return ""
	}
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "udp", net.JoinHostPort(host, "80"))
	if err != nil {
		return ""
	}
	defer func() { _ = conn.Close() }()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return ""
	}
	return addr.IP.String()
}

// LocalAddrs lists the addresses of this host's interfaces, loopback
// included; nil when they cannot be read.
func LocalAddrs() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}
