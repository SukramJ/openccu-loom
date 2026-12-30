// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// A refused callback connection is logged through the production receiver
// wiring, with the peer and the setting that decides about it.
func TestARefusedCallbackPeerIsLoggedWithTheRemedy(t *testing.T) {
	t.Parallel()
	cfg := loopbackCallbackConfig()
	var out lockedBuffer
	allow := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")} }
	cb, teardown := wireCallbackReceiver(t.Context(), cfg, allow, slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(teardown)
	if cb.xmlrpcPort() == 0 {
		t.Fatalf("xml-rpc listener not bound: %v", cb.xmlrpcErr)
	}
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cb.xmlrpcPort())))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "callback.peer.refused") {
		if time.Now().After(deadline) {
			t.Fatalf("no warning about the refused peer, log: %s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"peer=127.0.0.1", "callback.restrict_source_ips"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("warning misses %q: %s", want, out.String())
		}
	}
}

// A peer that keeps connecting is logged once per interval, and the next
// line says how many were left out.
func TestRefusalWarningsAreSpacedOut(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	w := newRefusalWarning(slog.New(slog.NewTextHandler(&out, nil)))
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	peer := netip.MustParseAddr("192.0.2.1")
	for i := range 10 {
		w.refused("xmlrpc", peer, start.Add(time.Duration(i)*time.Second))
	}
	if n := strings.Count(out.String(), "callback.peer.refused"); n != 1 {
		t.Fatalf("%d warnings within one interval, want 1", n)
	}
	w.refused("xmlrpc", peer, start.Add(refusalWarnInterval))
	if !strings.Contains(out.String(), "suppressed=9") {
		t.Errorf("the next warning does not count the ones left out: %s", out.String())
	}
}

// An explicit false in the config file stays: the operator opened the
// listeners on purpose.
func TestAnExplicitOpenCallbackListenerSurvivesTheDefaults(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Callback.RestrictSourceIPs = new(false)
	if config.Clone(cfg).Callback.SourceIPsRestricted() {
		t.Error("restrict_source_ips: false was lost in a copy of the config")
	}
}
