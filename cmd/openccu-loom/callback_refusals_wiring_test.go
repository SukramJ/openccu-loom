// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// A connection the allowed callback sources refuse reaches the diagnostic
// reports: through the production receiver wiring and the report
// environment, the report's listener lists the refused peer and the
// source allow-list probe fails.
func TestARefusedCallbackPeerReachesTheReport(t *testing.T) {
	t.Parallel()
	cfg := loopbackCallbackConfig()
	cfg.Callback.RestrictSourceIPs = new(true)
	// An allow-list that admits only a documentation prefix refuses the
	// loopback peer this test dials from.
	allow := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")} }
	cb, teardown := wireCallbackReceiver(t.Context(), cfg, allow, slog.New(slog.DiscardHandler))
	t.Cleanup(teardown)
	if cb.xmlrpcPort() == 0 {
		t.Fatalf("xml-rpc listener not bound: %v", cb.xmlrpcErr)
	}

	start := time.Now()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cb.xmlrpcPort())))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	// The receiver closes a refused connection without reading: the read
	// returns once it has.
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Read(make([]byte, 1))
	_ = conn.Close()

	env := (&reportEnv{cfg: cfg, cb: cb}).env("ccu-a")
	cut := diagnosis.Cut{Start: start.Add(-time.Second), Signals: map[string]diagnosis.Signals{}}
	deadline := time.Now().Add(5 * time.Second)
	for {
		cut.End = time.Now()
		var f hmapi.ReportFinding
		for _, p := range diagnosis.Probe(&cut, &env) {
			if p.Probe == diagnosis.ProbeCallbackSourceAllowed {
				f = p
			}
		}
		if f.Result == hmapi.FindingResultFail {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("source allow-list probe = %s (%s), want fail after a refused connection", f.Result, f.Detail)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
