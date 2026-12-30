// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/central/connwatch"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestEveryValidCentralNameIsAReceiverRoute pins the two name rules
// together: the central name is the XML-RPC route the receiver matches, and
// the receiver refuses to register a name outside its own rule. Were the
// config rule ever wider, a central would pass config load and then run
// without a single push event.
func TestEveryValidCentralNameIsAReceiverRoute(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"ccu-01", "CCU_Wohnzimmer", "ccuMain42", "a", "-", "_", "0",
		"", "CCU Wohnzimmer", "ccu.01", "ccu/01", "ccu:01", "../etc", "ccu%2f01", "küche", "ccu\n",
	} {
		if central, route := hmtypes.IsValidCentralName(name), receiver.ValidName(name); central != route {
			t.Errorf("name %q: central name rule says %v, receiver route rule says %v", name, central, route)
		}
	}
}

// recordingObserver records the routes its callbacks were observed on.
type recordingObserver struct {
	mu     sync.Mutex
	routes []string
}

func (o *recordingObserver) CallbackStarted(route, _ string) {
	o.mu.Lock()
	o.routes = append(o.routes, route)
	o.mu.Unlock()
}

func (*recordingObserver) CallbackFinished(string, string, time.Duration, error) {}

func (o *recordingObserver) seen() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.routes)
}

// TestCentralCallbackRouteReportsToTheCentralsObserver pins that the route a
// central's connection registers carries the observer the daemon hands out
// for that central — it is what fills the central's rpc_server diagnostics.
// The observer is asked for by name, so a callback of one central can never
// be charged to another.
func TestCentralCallbackRouteReportsToTheCentralsObserver(t *testing.T) {
	t.Parallel()
	observers := map[string]*recordingObserver{"ccu-a": {}, "ccu-b": {}}
	recv := newTestReceiver(t, true, false)
	deps := WireDeps{
		CallbackReceiver:    recv,
		CallbackHostFor:     func(*config.CentralConfig) string { return "127.0.0.1" },
		CallbackObserverFor: func(name string) receiver.Observer { return observers[name] },
	}
	for _, name := range []string{"ccu-a", "ccu-b"} {
		startTestCCUConnection(t, deps, config.CentralConfig{Name: name}, newTestCentralNamed(t, name))
	}
	callbackURL := xmlrpcRouteURL(t, recv, "ccu-b")
	resp, err := http.Post(callbackURL, "text/xml", strings.NewReader(listDevicesCall)) //nolint:noctx // short-lived local round trip
	if err != nil {
		t.Fatalf("POST %s: %v", callbackURL, err)
	}
	_ = resp.Body.Close()
	if got := observers["ccu-b"].seen(); !slices.Equal(got, []string{"ccu-b"}) {
		t.Errorf("ccu-b's observer saw %v, want its one callback on route ccu-b", got)
	}
	if got := observers["ccu-a"].seen(); len(got) != 0 {
		t.Errorf("ccu-a's observer saw %v, want nothing: the callback was ccu-b's", got)
	}
}

// TestACentralWithACallbackPathAnswersOnNothingElse pins the point of the
// secret path: the announced path reaches the central, and neither its name
// nor the bare root does, although it is the only central.
func TestACentralWithACallbackPathAnswersOnNothingElse(t *testing.T) {
	t.Parallel()
	const secret = "K7QZ2M4X9T3B6V8N5R1C0HJWDY"
	recv := newTestReceiver(t, true, false)
	obs := &recordingObserver{}
	startTestCCUConnection(t, WireDeps{
		CallbackReceiver:    recv,
		CallbackHostFor:     func(*config.CentralConfig) string { return "127.0.0.1" },
		CallbackObserverFor: func(string) receiver.Observer { return obs },
		CallbackPath:        func(context.Context, string) CallbackPath { return CallbackPath{Segment: secret} },
	}, config.CentralConfig{Name: "ccu-a"}, newTestCentralNamed(t, "ccu-a"))

	base := strings.TrimSuffix(xmlrpcRouteURL(t, recv, "ccu-a"), "/RPC2/ccu-a")
	for path, want := range map[string]int{
		"/RPC2/" + secret: http.StatusOK,
		"/RPC2/ccu-a":     http.StatusNotFound,
		"/RPC2":           http.StatusNotFound,
		"/":               http.StatusNotFound,
	} {
		resp, err := http.Post(base+path, "text/xml", strings.NewReader(listDevicesCall)) //nolint:noctx // short-lived local round trip
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("POST %s = %d, want %d", path, resp.StatusCode, want)
		}
	}
	// The diagnostics name the central, not its path.
	if got := obs.seen(); !slices.Equal(got, []string{"ccu-a"}) {
		t.Errorf("observed routes = %v, want [ccu-a]", got)
	}
}

// TestAnInterfaceWithoutItsListenerIsNotServed pins the degraded receiver:
// an interface whose callback listener did not bind is left out of the
// connection, and the others are still served. A CUxD configured next to
// HmIP-RF must not take the whole central down because the BIN-RPC port was
// taken, nor may an XML-RPC interface be announced into a closed port.
func TestAnInterfaceWithoutItsListenerIsNotServed(t *testing.T) {
	t.Parallel()
	ifaces := []config.InterfaceSpec{{Name: "HmIP-RF", Port: 1}, {Name: "CUxD", Port: 2}}
	for _, tc := range []struct {
		name               string
		xml, bin           bool
		wantHmIP, wantCUxD bool
	}{
		{"both", true, true, true, true},
		{"xml-rpc only", true, false, true, false},
		{"bin-rpc only", false, true, false, true},
	} {
		recv := newTestReceiver(t, tc.xml, tc.bin)
		cc := config.CentralConfig{Name: "ccu-degraded", Interfaces: ifaces}
		served := servedInterfaces(cc, recv, slog.New(slog.DiscardHandler))
		if served[hmenum.InterfaceHmIPRF] != tc.wantHmIP || served[hmenum.InterfaceCUxD] != tc.wantCUxD {
			t.Errorf("%s: served %v, want HmIP-RF %v and CUxD %v", tc.name, served, tc.wantHmIP, tc.wantCUxD)
		}
		if !tc.xml {
			continue
		}
		// The XML-RPC interface's route is up although CUxD's listener may
		// be missing: the central was brought up.
		deps := WireDeps{CallbackReceiver: recv, CallbackHostFor: func(*config.CentralConfig) string { return "127.0.0.1" }}
		startTestCCUConnection(t, deps, cc, newTestCentralNamed(t, cc.Name))
		assertRouteAnswers(t, xmlrpcRouteURL(t, recv, cc.Name), tc.name)
	}
}

// TestASecondWiringOfACentralTakesNothingOver pins the refusal of a route a
// central already holds. The receiver keeps the first registration, so a
// second wiring must neither announce (its callbacks would reach the first
// wiring's handlers) nor, when it gives up, tear down what the first one
// installed: the route and the recovery hand-over stay the first wiring's.
func TestASecondWiringOfACentralTakesNothingOver(t *testing.T) {
	t.Parallel()
	recv := newTestReceiver(t, true, false)
	deps := WireDeps{
		CallbackReceiver: recv,
		CallbackHostFor:  func(*config.CentralConfig) string { return "127.0.0.1" },
	}
	cc := config.CentralConfig{Name: "ccu-twice"}
	unit := newTestCentralNamed(t, cc.Name)
	startTestCCUConnection(t, deps, cc, unit)
	_, second := startTestCCUConnection(t, deps, cc, unit)
	second()

	assertRouteAnswers(t, xmlrpcRouteURL(t, recv, cc.Name), "after the second wiring gave up")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := unit.Recovery.Reconnect(ctx, WireInterfaceID(cc.Name, hmenum.InterfaceHmIPRF)); errors.Is(err, connwatch.ErrNotOwned) {
		t.Error("the second wiring withdrew the first wiring's recovery hand-over")
	}
}

// assertRouteAnswers posts a callback to url and fails unless a handler
// answered it.
func assertRouteAnswers(t *testing.T, url, label string) {
	t.Helper()
	resp, err := http.Post(url, "text/xml", strings.NewReader(listDevicesCall)) //nolint:noctx // short-lived local round trip
	if err != nil {
		t.Fatalf("%s: POST %s: %v", label, url, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("%s: the route %s answered %d, want a handler", label, url, resp.StatusCode)
	}
}
