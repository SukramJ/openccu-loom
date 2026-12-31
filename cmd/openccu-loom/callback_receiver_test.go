// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// bindTestCallbackReceiver runs the production bind-and-start path with
// cfg and stops the receiver at the end of the test. A BIN-RPC port left at
// 0 stays 0 (an OS-picked port), so parallel tests never fight over 8129.
func bindTestCallbackReceiver(t *testing.T, cfg *config.Config) *callbackReceiver {
	t.Helper()
	cb, teardown := wireCallbackReceiver(t.Context(), cfg, nil, slog.New(slog.DiscardHandler))
	t.Cleanup(teardown)
	return cb
}

// loopbackCallbackConfig is a config whose two listeners bind loopback on
// OS-picked ports.
func loopbackCallbackConfig() *config.Config {
	cfg := config.Default()
	cfg.Callback.Host = "127.0.0.1"
	cfg.Callback.Port = 0
	cfg.Callback.BinPort = 0
	cfg.Callback.PortRange = ""
	return cfg
}

// occupyPort holds a loopback TCP port for the rest of the test.
func occupyPort(t *testing.T) int {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address %v is not TCP", ln.Addr())
	}
	return tcp.Port
}

// TestCallbackReceiverBindsBothListeners is the control for the two
// degraded cases below: with both ports free, one receiver holds both.
func TestCallbackReceiverBindsBothListeners(t *testing.T) {
	t.Parallel()
	cb := bindTestCallbackReceiver(t, loopbackCallbackConfig())
	if cb.xmlrpcErr != nil || cb.binrpcErr != nil {
		t.Fatalf("bind errors: xml-rpc %v, bin-rpc %v", cb.xmlrpcErr, cb.binrpcErr)
	}
	if cb.xmlrpcPort() == 0 || cb.binrpcPort() == 0 {
		t.Fatalf("effective ports: xml-rpc %d, bin-rpc %d; want both bound", cb.xmlrpcPort(), cb.binrpcPort())
	}
}

// TestCallbackReceiverKeepsXMLRPCWhenTheBINRPCPortIsTaken pins the
// independence of the two listeners: a taken BIN-RPC port costs CUxD its
// push path, never every CCU's. The failure is kept for /health.
func TestCallbackReceiverKeepsXMLRPCWhenTheBINRPCPortIsTaken(t *testing.T) {
	t.Parallel()
	cfg := loopbackCallbackConfig()
	cfg.Callback.BinPort = occupyPort(t)
	cb := bindTestCallbackReceiver(t, cfg)
	if cb.binrpcErr == nil {
		t.Fatal("the taken BIN-RPC port must be reported as a bind failure")
	}
	if cb.xmlrpcErr != nil || cb.xmlrpcPort() == 0 {
		t.Fatalf("the XML-RPC listener must still bind: err %v, port %d", cb.xmlrpcErr, cb.xmlrpcPort())
	}
	if cb.binrpcPort() != 0 {
		t.Errorf("BIN-RPC port %d reported for a listener that did not bind", cb.binrpcPort())
	}
}

// TestCallbackReceiverKeepsBINRPCWhenTheXMLRPCPortIsTaken is the mirror
// image: a taken XML-RPC port still leaves CUxD its push path.
func TestCallbackReceiverKeepsBINRPCWhenTheXMLRPCPortIsTaken(t *testing.T) {
	t.Parallel()
	cfg := loopbackCallbackConfig()
	cfg.Callback.Port = occupyPort(t)
	cb := bindTestCallbackReceiver(t, cfg)
	if cb.xmlrpcErr == nil {
		t.Fatal("the taken XML-RPC port must be reported as a bind failure")
	}
	if cb.binrpcErr != nil || cb.binrpcPort() == 0 {
		t.Fatalf("the BIN-RPC listener must still bind: err %v, port %d", cb.binrpcErr, cb.binrpcPort())
	}
}

// TestOneAddressLeavesCallbackSlotsFree opens more connections than a listener
// has slots, all from one address. On the XML-RPC listener those above the
// share are closed, so slots stay free for another CCU. On the BIN-RPC listener
// none is closed: CUxD does not repeat an event whose connection was refused.
// Nor is one on a listener with few slots, where a share could be less than one
// CCU needs.
func TestOneAddressLeavesCallbackSlotsFree(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                        string
		slots, xmlClosed, binClosed int
	}{
		{"with a share", 16, 5, 0},
		{"few slots", 15, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := loopbackCallbackConfig()
			cfg.Callback.MaxConnections = tc.slots
			cb := bindTestCallbackReceiver(t, cfg)
			if n := closedOf(t, 17, cb.xmlrpcPort()); n != tc.xmlClosed {
				t.Errorf("xml-rpc: %d of 17 connections closed, want %d", n, tc.xmlClosed)
			}
			if n := closedOf(t, 17, cb.binrpcPort()); n != tc.binClosed {
				t.Errorf("bin-rpc: %d of 17 connections closed, want %d", n, tc.binClosed)
			}
		})
	}
}

// closedOf opens n connections to a loopback port, keeps them, and returns how
// many the other side closed.
func closedOf(t *testing.T, n, port int) int {
	t.Helper()
	conns := make([]net.Conn, 0, n)
	for range n {
		c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		conns = append(conns, c)
	}
	closed := 0
	for _, c := range conns {
		// One deadline each: past it a read fails even on a closed one.
		_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
			closed++
		}
	}
	return closed
}

// TestCallbackReceiverServesHealthOnTheXMLRPCPort pins the listener's own
// liveness probe, served through the receiver's fallback for paths it does
// not route.
func TestCallbackReceiverServesHealthOnTheXMLRPCPort(t *testing.T) {
	t.Parallel()
	cb := bindTestCallbackReceiver(t, loopbackCallbackConfig())
	if err := cb.recv.Register("ccu-01", callbackStubHandlers{}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	base := "http://" + cb.recv.XMLRPCAddr().String()

	resp, err := http.Get(base + "/health") //nolint:noctx // short-lived local round trip
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health: %d %s", resp.StatusCode, body)
	}
	var got struct {
		Status        string `json:"status"`
		Started       bool   `json:"started"`
		CentralsCount int    `json:"centrals_count"`
		ListenAddress string `json:"listen_address"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if got.Status != "healthy" || !got.Started || got.CentralsCount != 1 {
		t.Errorf("health body %+v, want healthy, started, one central", got)
	}
	if strings.Contains(string(body), "ccu-01") {
		t.Errorf("health body names the central: %s", body)
	}
	if got.ListenAddress != cb.recv.XMLRPCAddr().String() {
		t.Errorf("listen_address %q, want %q", got.ListenAddress, cb.recv.XMLRPCAddr())
	}

	resp, err = http.Get(base + "/elsewhere") //nolint:noctx // short-lived local round trip
	if err != nil {
		t.Fatalf("GET /elsewhere: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /elsewhere: %d, want 404", resp.StatusCode)
	}
}

// TestCallbackHealthReportsAStoppedReceiver pins the other branch of the
// probe: once the receiver has stopped, /health says so instead of healthy.
func TestCallbackHealthReportsAStoppedReceiver(t *testing.T) {
	t.Parallel()
	cb := bindTestCallbackReceiver(t, loopbackCallbackConfig())
	if err := cb.recv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	h := &callbackHealthHandler{}
	h.recv.Store(cb.recv)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", http.NoBody))
	var got struct {
		Status  string `json:"status"`
		Started bool   `json:"started"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.Bytes(), err)
	}
	if got.Status != "stopped" || got.Started {
		t.Errorf("health after Close: %+v, want stopped and not started", got)
	}
}

// TestCallbackReceiverBindsTheConfiguredBINRPCPort pins that a fixed
// `callback.bin_port` is the port the BIN-RPC listener binds and CUxD is
// told to call back on. BIN-RPC has no range setting, so this port is what
// keeps two daemons on one host apart.
func TestCallbackReceiverBindsTheConfiguredBINRPCPort(t *testing.T) {
	t.Parallel()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address %v is not TCP", ln.Addr())
	}
	// Probe a free port, then release it for the receiver.
	_ = ln.Close()
	cfg := loopbackCallbackConfig()
	cfg.Callback.BinPort = tcp.Port
	cb := bindTestCallbackReceiver(t, cfg)
	if cb.binrpcErr != nil {
		t.Fatalf("bind the configured BIN-RPC port %d: %v", tcp.Port, cb.binrpcErr)
	}
	if got := cb.binrpcPort(); got != tcp.Port {
		t.Fatalf("BIN-RPC listener on port %d, want the configured %d", got, tcp.Port)
	}
}
