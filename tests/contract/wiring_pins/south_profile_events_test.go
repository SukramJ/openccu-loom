// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestCCUProfileAttachRegistersCallbackRoute pins that the composition entry
// point attaches a CCU central's inbound events through its south profile:
// the per-central route on the shared callback receiver answers once the
// central's bring-up has started its connection (before the CCU is even
// ready — the route is permanent and precedes every announcement), and it
// is gone after the manager tears the central down.
//
// A bring-up that stops calling the profile's event ingress leaves the route
// unregistered: the CCU's first callback after `init` 404s and no push event
// ever arrives, while everything else looks healthy.
func TestCCUProfileAttachRegistersCallbackRoute(t *testing.T) {
	recv, err := receiver.New(receiver.Config{XMLRPC: &receiver.Listen{Host: "127.0.0.1"}})
	if err != nil {
		t.Fatalf("receiver.New: %v", err)
	}
	if err := recv.Start(t.Context()); err != nil {
		t.Fatalf("receiver.Start: %v", err)
	}
	t.Cleanup(func() { _ = recv.Close() })
	host := "127.0.0.1"
	portStr := strconv.Itoa(int(recv.XMLRPCAddr().Port()))

	const name = "route-pin"
	cfg := &config.Config{Centrals: []config.CentralConfig{{
		Name: name,
		// Nothing listens here: the bring-up keeps waiting for readiness,
		// which is exactly the window in which the route must already exist.
		Host:        "127.0.0.1",
		JSONRPCPort: 1,
		Interfaces:  []config.InterfaceSpec{{Name: "HmIP-RF", Port: 1}},
	}}}
	reg := central.NewRegistry()
	unit, err := central.New(central.Config{Name: name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(unit); err != nil {
		t.Fatalf("Registry.Register: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	mgr, err := adapter.WireCentrals(ctx, cfg, reg, adapter.WireDeps{
		CallbackReceiver: recv,
		CallbackHostFor:  func(*config.CentralConfig) string { return host },
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("WireCentrals: %v", err)
	}

	callbackURL := "http://" + net.JoinHostPort(host, portStr) + "/RPC2/" + name
	body := `<?xml version="1.0"?><methodCall><methodName>listDevices</methodName>` +
		`<params><param><value><string>` + name + `-HmIP-RF</string></value></param></params></methodCall>`
	post := func() int {
		t.Helper()
		resp, err := http.Post(callbackURL, "text/xml", strings.NewReader(body)) //nolint:noctx // short-lived local round trip
		if err != nil {
			t.Fatalf("POST %s: %v", callbackURL, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	// WireCentrals returns before the bring-up goroutine has started the
	// connection, and starting it is what registers the route, so the
	// first answer may still be a 404 on a loaded host. Bounded: a route
	// that is never registered still fails the pin.
	code := post()
	for deadline := time.Now().Add(5 * time.Second); code != http.StatusOK && time.Now().Before(deadline); code = post() {
		time.Sleep(20 * time.Millisecond)
	}
	if code != http.StatusOK {
		t.Fatalf("callback route for %q answered %d; the profile's event ingress was not attached", name, code)
	}
	mgr.Teardown()
	if code := post(); code == http.StatusOK {
		t.Fatalf("callback route for %q still answers after teardown; the ingress detach was not registered", name)
	}
}
