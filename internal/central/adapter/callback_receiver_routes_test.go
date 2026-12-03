// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/config"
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
// central registers carries the observer the daemon hands out for that
// central — it is what fills the central's rpc_server diagnostics. The
// observer is asked for by name, so a callback of one central can never be
// charged to another.
func TestCentralCallbackRouteReportsToTheCentralsObserver(t *testing.T) {
	t.Parallel()
	observers := map[string]*recordingObserver{"ccu-a": {}, "ccu-b": {}}
	deps := WireDeps{
		CallbackReceiver:    newTestReceiver(t, true, false),
		CallbackHostFor:     func(*config.CentralConfig) string { return "127.0.0.1" },
		CallbackObserverFor: func(name string) receiver.Observer { return observers[name] },
	}
	for _, name := range []string{"ccu-a", "ccu-b"} {
		cc := config.CentralConfig{Name: name, Host: "10.0.0.5"}
		callbackURL, _, _, deregister := registerCentralCallbacks(deps, &cc, newTestCentralNamed(t, name), slog.New(slog.DiscardHandler))
		if deregister == nil {
			t.Fatalf("%s: no route was registered", name)
		}
		t.Cleanup(deregister)
		if name != "ccu-b" {
			continue
		}
		resp, err := http.Post(callbackURL, "text/xml", strings.NewReader(listDevicesCall)) //nolint:noctx // short-lived local round trip
		if err != nil {
			t.Fatalf("POST %s: %v", callbackURL, err)
		}
		_ = resp.Body.Close()
	}
	if got := observers["ccu-b"].seen(); !slices.Equal(got, []string{"ccu-b"}) {
		t.Errorf("ccu-b's observer saw %v, want its one callback on route ccu-b", got)
	}
	if got := observers["ccu-a"].seen(); len(got) != 0 {
		t.Errorf("ccu-a's observer saw %v, want nothing: the callback was ccu-b's", got)
	}
}

// TestCallbackURLsFollowTheListenersThatBound pins the degraded receiver: a
// listener that did not bind announces no URL, and the other one still does.
// An XML-RPC URL announced without its listener would have the CCU push
// into a closed port; a missing BIN-RPC URL leaves only CUxD without push.
func TestCallbackURLsFollowTheListenersThatBound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name             string
		xml, bin         bool
		wantXML, wantBIN bool
	}{
		{"both", true, true, true, true},
		{"xml-rpc only", true, false, true, false},
		{"bin-rpc only", false, true, false, true},
	} {
		deps := WireDeps{
			CallbackReceiver: newTestReceiver(t, tc.xml, tc.bin),
			CallbackHostFor:  func(*config.CentralConfig) string { return "127.0.0.1" },
		}
		cc := config.CentralConfig{Name: "ccu-degraded", Host: "10.0.0.5"}
		xmlURL, binURL, handlers, deregister := registerCentralCallbacks(deps, &cc, newTestCentralNamed(t, cc.Name), slog.New(slog.DiscardHandler))
		if deregister != nil {
			t.Cleanup(deregister)
		}
		if (xmlURL != "") != tc.wantXML || (handlers != nil) != tc.wantXML {
			t.Errorf("%s: XML-RPC URL %q, handlers %v; want a URL and handlers: %v", tc.name, xmlURL, handlers != nil, tc.wantXML)
		}
		if (binURL != "") != tc.wantBIN {
			t.Errorf("%s: BIN-RPC URL %q, want one: %v", tc.name, binURL, tc.wantBIN)
		}
		if tc.wantBIN && !strings.HasPrefix(binURL, "xmlrpc_bin://127.0.0.1:") {
			t.Errorf("%s: BIN-RPC URL %q, want the xmlrpc_bin scheme on the advertised host", tc.name, binURL)
		}
	}
}

// TestASecondWiringOfACentralAnnouncesNothing pins the refusal of a route a
// central already holds. The receiver keeps the first registration, so a
// second wiring that announced its URL would have the CCU's callbacks
// reach the first wiring's handlers, not its own.
func TestASecondWiringOfACentralAnnouncesNothing(t *testing.T) {
	t.Parallel()
	deps := WireDeps{
		CallbackReceiver: newTestReceiver(t, true, false),
		CallbackHostFor:  func(*config.CentralConfig) string { return "127.0.0.1" },
	}
	cc := config.CentralConfig{Name: "ccu-twice", Host: "10.0.0.5"}
	unit := newTestCentralNamed(t, cc.Name)
	first, _, _, deregister := registerCentralCallbacks(deps, &cc, unit, slog.New(slog.DiscardHandler))
	if first == "" || deregister == nil {
		t.Fatal("control: the first wiring must register its route")
	}
	t.Cleanup(deregister)
	second, _, handlers, again := registerCentralCallbacks(deps, &cc, unit, slog.New(slog.DiscardHandler))
	if second != "" || handlers != nil || again != nil {
		t.Errorf("the second wiring announced %q (handlers %v, deregister %v), want nothing", second, handlers != nil, again != nil)
	}
}
