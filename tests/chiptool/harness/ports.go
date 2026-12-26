// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package harness

import (
	"context"
	"fmt"
	"net"
)

// pickFreeTCPPortsNoT returns n distinct TCP ports the OS just confirmed
// free. Every listener stays open until all n are picked: closing one
// before asking for the next lets the kernel hand the same port out
// twice, and two daemon listeners configured on one port fail the bring-up
// on bind. The caller binds in the daemon shortly after; the TOCTOU window
// against other processes is small but real — if it bites, the daemon
// fails fast on bind and the bring-up reports a clear error.
func pickFreeTCPPortsNoT(n int) ([]int, error) {
	var lc net.ListenConfig
	listeners := make([]net.Listener, 0, n)
	defer func() {
		for _, l := range listeners {
			_ = l.Close()
		}
	}()
	ports := make([]int, 0, n)
	for range n {
		l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		listeners = append(listeners, l)
		addr, ok := l.Addr().(*net.TCPAddr)
		if !ok {
			return nil, fmt.Errorf("unexpected TCP listener address type %T", l.Addr())
		}
		ports = append(ports, addr.Port)
	}
	return ports, nil
}

// pickFreeUDPPortNoT returns a UDP port the OS just confirmed free.
// Used by the bridge bring-up for the Matter listener port.
func pickFreeUDPPortNoT() (int, error) {
	var lc net.ListenConfig
	c, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	addr, ok := c.LocalAddr().(*net.UDPAddr)
	_ = c.Close()
	if !ok {
		return 0, fmt.Errorf("unexpected UDP listener address type %T", c.LocalAddr())
	}
	return addr.Port, nil
}
