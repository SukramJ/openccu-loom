// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build integration

package integration

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// TestWaitForBrokerOutlastsAPortThatDropsConnections stands a proxy in front
// of the broker that accepts and drops the first connections, as Docker does
// on a published port while the container still starts.
func TestWaitForBrokerOutlastsAPortThatDropsConnections(t *testing.T) {
	broker := startMosquitto(t) // skips the whole test when unavailable
	const drops = 3
	proxyURL, accepted := startDroppingProxy(t, broker.URL()[len("tcp://"):], drops)

	if err := waitForBroker(t.Context(), proxyURL, 10*time.Second); err != nil {
		t.Fatalf("waitForBroker: %v", err)
	}
	if got := accepted.Load(); got != drops+1 {
		t.Errorf("returned after %d connections, want %d: the first that reaches the broker", got, drops+1)
	}
}

// TestWaitForBrokerFailsWhenNothingAnswers proves an open port alone is never
// taken for a broker.
func TestWaitForBrokerFailsWhenNothingAnswers(t *testing.T) {
	proxyURL, accepted := startDroppingProxy(t, "", 1<<30)
	if err := waitForBroker(t.Context(), proxyURL, 500*time.Millisecond); err == nil {
		t.Fatal("waitForBroker accepted a port that drops every connection")
	}
	if accepted.Load() < 2 {
		t.Errorf("gave up after %d connections, want a retry", accepted.Load())
	}
}

// startDroppingProxy closes the first drops connections and forwards every
// later one to target. It returns its URL and the count of connections.
func startDroppingProxy(t *testing.T, target string, drops int64) (string, *atomic.Int64) {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted := &atomic.Int64{}
	// Ends when the cleanup closes the listener.
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			if accepted.Add(1) <= drops {
				_ = conn.Close()
				continue
			}
			var d net.Dialer
			up, err := d.DialContext(t.Context(), "tcp", target)
			if err != nil {
				_ = conn.Close()
				continue
			}
			go pipeAndClose(up, conn)
			go pipeAndClose(conn, up)
		}
	}()
	return "tcp://" + ln.Addr().String(), accepted
}

func pipeAndClose(dst, src net.Conn) {
	_, _ = io.Copy(dst, src)
	_ = dst.Close()
	_ = src.Close()
}
