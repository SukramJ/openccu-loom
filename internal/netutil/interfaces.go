// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package netutil holds the interface-name rule of the daemon's mDNS
// advertiser (internal/north/discovery/mdns): which host interfaces carry
// addresses that LAN peers can actually route to. The Matter bridge's
// advertiser lives in go-fabric with a copy of the rule;
// TestVirtualInterfaceNameAgreesWithGoFabric compares the two.
package netutil

import "strings"

// virtualIfacePrefixes are interface-name prefixes that belong to
// container / virtualisation bridges rather than a real LAN link. Their
// addresses must NOT end up in advertised A-records: a client that
// resolves the daemon to e.g. the Home Assistant `hassio` bridge gateway
// (172.30.232.1) or a `docker0` address cannot route to the daemon from
// its own namespace. Matching is case-insensitive prefix.
//
// Deliberately conservative — only names that are unambiguously container/
// hypervisor bridges. Real LAN links (eth*, en*, wlan*, eno*, enp*, end*)
// and VPN overlays (wg*, tun*, tailscale*) are left untouched. The "br-"
// form targets Docker's `br-<hex>` user-network bridges (a plain "br0" is
// not matched).
var virtualIfacePrefixes = []string{
	"docker",
	"br-",
	"veth",
	"hassio",
	"virbr",
	"cni",
	"flannel",
	"cali",
	"kube",
	"podman",
	"cni-podman",
}

// IsVirtualInterfaceName reports whether name looks like a container /
// virtualisation bridge whose addresses are not routable from peers.
//
// loom:reachable:reason="statically called by the client-discovery mDNS advertiser (internal/north/discovery/mdns); that advertiser path sits behind the daemon wiring the RTA entry-point analysis already tolerates as unreachable for the caller package"
func IsVirtualInterfaceName(name string) bool {
	n := strings.ToLower(name)
	for _, p := range virtualIfacePrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}
