// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build integration

package integration

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/receiver"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
)

// initCalls is a proxy in front of the simulator's XML-RPC port that keeps the
// body of every init call.
type initCalls struct {
	mu     sync.Mutex
	bodies []string
	proxy  *httputil.ReverseProxy
}

func (c *initCalls) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if s := string(body); strings.Contains(s, "<methodName>init</methodName>") {
		c.mu.Lock()
		c.bodies = append(c.bodies, s)
		c.mu.Unlock()
	}
	c.proxy.ServeHTTP(w, r)
}

func (c *initCalls) count(s string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, b := range c.bodies {
		if strings.Contains(b, s) {
			n++
		}
	}
	return n
}

// TestAnOwedReleaseUnregistersTheCentralsName drives a central's
// bring-up with a callback path: every registration names the path, and while a
// release is owed the URL with the central's name, which a crashed earlier
// version may have left behind, is unregistered once and recorded as released.
func TestAnOwedReleaseUnregistersTheCentralsName(t *testing.T) {
	const (
		centralName = "release-ccu"
		segment     = "K7QZ2M4X9T3B6V8N5R1C0HJWDY"
	)
	for _, tc := range []struct {
		name string
		owed bool
		want int
	}{{"owed", true, 1}, {"released before", false, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := startMockCCUOpenCCU(t)
			target, err := url.Parse(srv.URL())
			if err != nil {
				t.Fatalf("simulator url: %v", err)
			}
			calls := &initCalls{proxy: httputil.NewSingleHostReverseProxy(target)}
			front := httptest.NewServer(calls)
			t.Cleanup(front.Close)

			cfg := &config.Config{Locale: "en", Centrals: []config.CentralConfig{{
				Name: centralName, Host: "127.0.0.1", Username: "Admin",
				JSONRPCPort: mustParsePort(t, srv.JSONRPCURL()),
				Interfaces:  []config.InterfaceSpec{{Name: "HmIP-RF", Port: mustParsePort(t, front.URL)}},
			}}}
			unit, err := central.New(central.Config{Name: centralName})
			if err != nil {
				t.Fatalf("central.New: %v", err)
			}
			reg := central.NewRegistry()
			if err := reg.Register(unit); err != nil {
				t.Fatalf("Register: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			t.Cleanup(cancel)
			if err := reg.StartAll(ctx); err != nil {
				t.Fatalf("StartAll: %v", err)
			}
			translations, err := ccudata.LoadTranslationsEmbedded()
			if err != nil {
				t.Fatalf("translations: %v", err)
			}
			recv, err := receiver.New(receiver.Config{XMLRPC: &receiver.Listen{Host: "127.0.0.1"}})
			if err != nil {
				t.Fatalf("receiver.New: %v", err)
			}
			if err := recv.Start(ctx); err != nil {
				t.Fatalf("receiver.Start: %v", err)
			}
			t.Cleanup(func() { _ = recv.Close() })
			released := make(chan struct{})
			path := adapter.CallbackPath{Segment: segment}
			if tc.owed {
				path.NameReleased = func(context.Context) { close(released) }
			}
			mgr, err := adapter.WireCentrals(ctx, cfg, reg, adapter.WireDeps{
				Writer: client.NewValueWriter(), Translations: translations, CallbackReceiver: recv,
				CallbackHostFor: func(*config.CentralConfig) string { return "127.0.0.1" },
				CallbackPath:    func(context.Context, string) adapter.CallbackPath { return path },
			}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("WireCentrals: %v", err)
			}
			t.Cleanup(func() { mgr.Teardown() })

			waitForCondition(t, 30*time.Second, "the model after the bring-up", func() bool { return unit.ModelRegistry.Len() > 0 })
			if calls.count("/RPC2/"+segment) == 0 {
				t.Fatal("no init named the callback path")
			}
			named := func() int { return calls.count("/RPC2/" + centralName) }
			if tc.want > 0 {
				select {
				case <-released:
				case <-time.After(10 * time.Second):
					t.Fatal("the release of the central's name was not recorded")
				}
			}
			if got := named(); got != tc.want {
				t.Fatalf("init calls naming the central = %d, want %d", got, tc.want)
			}
		})
	}
}
