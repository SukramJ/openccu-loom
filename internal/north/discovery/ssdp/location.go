// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ssdp

import (
	"net/netip"
	"net/url"
)

// descriptionPath is where every supported system serves its description. The
// CCU announces it without a port and without a query
// (../OpenCCU-Base/src/ssdpd/ssdpd.cpp:297-298, :310), and openccu-lite kept
// the same address so that existing clients still find it.
const descriptionPath = "/upnp/basic_dev.cgi"

const (
	// maxLocationsPerScan is far above the number of central units on one
	// network and bounds what a scan has to fetch.
	maxLocationsPerScan = 64
	// maxLocationsPerResponder leaves room for more than the one LOCATION a CCU
	// sends, without one responder using up the scan.
	maxLocationsPerResponder = 4
)

// answer is one M-SEARCH response: the LOCATION it named and the address it
// came from.
type answer struct {
	responder netip.Addr
	location  string
}

// answerSet collects the answers of a scan whose LOCATION is a device
// description, each LOCATION once and within the limits above. The zero value
// is ready to use.
type answerSet struct {
	seen         map[string]struct{}
	perResponder map[netip.Addr]int
	answers      []answer
}

// add keeps a. An answer that names no description is dropped before it is
// counted, so it takes no place from a description of the same responder.
func (s *answerSet) add(a answer) {
	if len(s.answers) >= maxLocationsPerScan || !isDescriptionLocation(a.location, a.responder) {
		return
	}
	responder := a.responder.Unmap()
	if _, dup := s.seen[a.location]; dup || s.perResponder[responder] >= maxLocationsPerResponder {
		return
	}
	if s.seen == nil {
		s.seen = make(map[string]struct{})
		s.perResponder = make(map[netip.Addr]int)
	}
	s.seen[a.location] = struct{}{}
	s.perResponder[responder]++
	s.answers = append(s.answers, a)
}

// isDescriptionLocation reports whether location is the device description of
// the responder itself, in the form a CCU announces: http or https, the
// responder's address as an IP literal, the scheme's default port,
// [descriptionPath], and nothing else.
//
// A CCU on the daemon's own host passes as well: it announces its LAN address
// and skips the loopback interface (../OpenCCU-Base/src/ssdpd/ssdpd.cpp:259-280),
// so a loopback address is never a CCU's.
func isDescriptionLocation(location string, responder netip.Addr) bool {
	responder = responder.Unmap()
	// Global unicast excludes loopback, unspecified, multicast, broadcast and
	// link-local addresses, and the zero Addr. Private LAN ranges are included.
	if !responder.IsGlobalUnicast() {
		return false
	}
	u, err := url.Parse(location)
	if err != nil || u.User != nil {
		return false
	}
	host, err := netip.ParseAddr(u.Hostname())
	if err != nil || host != responder {
		return false
	}
	switch u.Scheme + ":" + u.Port() {
	case "http:", "http:80", "https:", "https:443":
	default:
		return false
	}
	// Comparing the text after the scheme, rather than the parsed parts, leaves
	// no room for a query, a fragment, an empty "?" or "#", or an escaped path.
	return location[len(u.Scheme):] == "://"+u.Host+descriptionPath
}
