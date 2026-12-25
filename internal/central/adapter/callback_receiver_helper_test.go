// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
)

// newTestReceiver binds and starts a callback receiver on loopback with
// OS-picked ports, the shape the daemon builds, and closes it at the end of
// the test. xml and bin select the listeners.
func newTestReceiver(t *testing.T, xml, bin bool) *receiver.Receiver {
	t.Helper()
	cfg := receiver.Config{AdvertisedHost: "127.0.0.1"}
	if xml {
		cfg.XMLRPC = &receiver.Listen{Host: "127.0.0.1"}
	}
	if bin {
		cfg.BINRPC = &receiver.Listen{Host: "127.0.0.1"}
	}
	r, err := receiver.New(cfg)
	if err != nil {
		t.Fatalf("receiver.New: %v", err)
	}
	if err := r.Start(t.Context()); err != nil {
		t.Fatalf("receiver.Start: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// startTestCCUConnection runs one generation of a CCU central on its
// connection against a host where nothing answers: the connection registers
// its callback routes on deps.CallbackReceiver and then waits for the CCU's
// readiness for the rest of the test. It returns the central's callback
// handler and a teardown that runs the generation's closers, newest first.
func startTestCCUConnection(t *testing.T, deps WireDeps, cc config.CentralConfig, unit *central.Unit) (handlers *CallbackHandlers, teardown func()) {
	t.Helper()
	if cc.Host == "" {
		cc.Host = "127.0.0.1"
	}
	if cc.JSONRPCPort == 0 {
		cc.JSONRPCPort = 1
	}
	if len(cc.Interfaces) == 0 {
		cc.Interfaces = []config.InterfaceSpec{{Name: "HmIP-RF", Port: 1}}
	}
	logger := slog.New(slog.DiscardHandler)
	handlers = newCentralHandlers(&cc, unit, deps, logger)
	detach := handlers.Stop
	ctx, cancel := context.WithCancel(t.Context())
	var mu sync.Mutex
	var closers []func()
	addCloser := func(f func()) {
		mu.Lock()
		closers = append(closers, f)
		mu.Unlock()
	}
	runCCUConnection(ctx, &config.Config{}, &cc, unit, deps, &ccuProfile{}, handlers, addCloser, logger)
	var once sync.Once
	teardown = func() {
		once.Do(func() {
			cancel()
			mu.Lock()
			fs := slices.Clone(closers)
			mu.Unlock()
			for _, f := range slices.Backward(fs) {
				f()
			}
			detach()
		})
	}
	t.Cleanup(teardown)
	return handlers, teardown
}

// xmlrpcRouteURL is the callback URL the connection announces for name on
// recv's XML-RPC listener.
func xmlrpcRouteURL(t *testing.T, recv *receiver.Receiver, name string) string {
	t.Helper()
	u, err := recv.XMLRPCURL("127.0.0.1", name)
	if err != nil {
		t.Fatalf("XMLRPCURL: %v", err)
	}
	return u
}

// discardLogger is a logger that drops everything.
func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}
