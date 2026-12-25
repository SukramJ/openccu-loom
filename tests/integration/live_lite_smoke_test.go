// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build integration_live

// Live smoke test against a real openccu-lite box, read-only.
//
// It drives the transports the daemon uses for a lite central, built the
// way the composition root builds them (internal/central/adapter
// south_lite.go): the occulited client with a token read from a file, the
// XML-RPC client on the box's proxy URL with the occulited HTTP client,
// and the lite backend in front of it. It reads health, version and the
// interface list, ingests every running interface's devices, reads one
// paramset per interface, and listens to the event stream for a while.
// Nothing is written: no init, no setValue, no putParamset.
//
//	OPENCCU_LOOM_LIVE_LITE_URL=http://<box> \
//	OPENCCU_LOOM_LIVE_LITE_TOKEN_FILE=<path> \
//	go test -tags=integration_live -run TestLiveLite -v ./tests/integration/
package integration

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/occulited"
	"sukramj.dev/go-hmrpc/xmlrpc"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// liveLiteInterfaces are the interfaces a lite box proxies over XML-RPC.
var liveLiteInterfaces = []string{"HmIP-RF", "BidCos-RF", "VirtualDevices"}

func liveLiteClient(t *testing.T) *occulited.Client {
	t.Helper()
	base := os.Getenv("OPENCCU_LOOM_LIVE_LITE_URL")
	tokenFile := os.Getenv("OPENCCU_LOOM_LIVE_LITE_TOKEN_FILE")
	if base == "" || tokenFile == "" {
		t.Skip("set OPENCCU_LOOM_LIVE_LITE_URL and OPENCCU_LOOM_LIVE_LITE_TOKEN_FILE to enable the lite live smoke")
	}
	c, err := occulited.New(occulited.Config{
		BaseURL:     base,
		TokenSource: occulited.FileToken(tokenFile),
		Logger:      slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("occulited.New: %v", err)
	}
	return c
}

// liveLiteCaller adapts the XML-RPC client to backends.Caller; the priority
// of CallAt steers only the reliability stack, which this smoke leaves out.
type liveLiteCaller struct{ liveBECaller }

func (c *liveLiteCaller) CallAt(ctx context.Context, _ hmenum.CommandPriority, method string, args ...any) (any, error) {
	return c.Call(ctx, method, args...)
}

func TestLiveLite_Smoke(t *testing.T) {
	client := liveLiteClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	health, err := client.Health(ctx)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if !health.OK {
		t.Fatalf("box reports itself unhealthy: %+v", health)
	}
	t.Logf("health: ok version=%s release=%s base=%s uptime=%ds", health.Version, health.Release, health.Base, health.UptimeS)

	if v, err := client.MetaVersion(ctx); err != nil {
		t.Errorf("MetaVersion: %v", err)
	} else {
		t.Logf("meta version: %+v", v)
	}

	ifaces, err := client.Interfaces(ctx)
	if err != nil {
		t.Fatalf("Interfaces: %v", err)
	}
	var running []string
	for _, i := range ifaces {
		t.Logf("interface %s protocol=%s running=%t", i.Name, i.Protocol, i.Running)
		if i.Running && slices.Contains(liveLiteInterfaces, i.Name) {
			running = append(running, i.Name)
		}
	}
	if len(running) == 0 {
		t.Fatal("no proxied interface is running")
	}

	c, err := central.New(central.Config{Name: "live-lite"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	pipeline := adapter.NewDevicePipeline(c)
	for _, name := range running {
		xc, err := xmlrpc.NewClient(client.XMLRPCURL(name),
			xmlrpc.WithHTTPClient(client.HTTPClient()), xmlrpc.WithInterface(name))
		if err != nil {
			t.Fatalf("%s: xmlrpc.NewClient: %v", name, err)
		}
		caller := &liveLiteCaller{liveBECaller{client: xc}}
		backend := backends.NewLiteBackend(hmenum.Interface(name), caller)
		before := len(c.ModelRegistry.List())
		if err := pipeline.IngestFromBackend(ctx, name, hmenum.Interface(name), backend, nil, nil, slog.New(slog.DiscardHandler)); err != nil {
			t.Errorf("%s: IngestFromBackend: %v", name, err)
			continue
		}
		t.Logf("%s: ingested %d devices", name, len(c.ModelRegistry.List())-before)

		// One raw paramset read through the proxy, on the first channel.
		raw, err := caller.Call(ctx, "listDevices")
		if err != nil {
			t.Errorf("%s: listDevices: %v", name, err)
			continue
		}
		descs, _ := raw.([]any)
		for _, d := range descs {
			m, _ := d.(map[string]any)
			addr, _ := m["ADDRESS"].(string)
			if parent, _ := m["PARENT"].(string); parent == "" || addr == "" {
				continue
			}
			vals, err := caller.Call(ctx, "getParamset", addr, "VALUES")
			if err != nil {
				t.Errorf("%s: getParamset(%s, VALUES): %v", name, addr, err)
			} else {
				vm, _ := vals.(map[string]any)
				t.Logf("%s: getParamset(%s, VALUES) = %d parameters", name, addr, len(vm))
			}
			break
		}
	}
	devices := c.ModelRegistry.List()
	if len(devices) == 0 {
		t.Fatal("no device ingested over the proxy")
	}
	for _, d := range devices {
		if d.Address == "" || d.Model == "" || d.InterfaceID == "" {
			t.Errorf("device %+v lacks address, model or interface", d.Address)
		}
	}

	// The event stream: a hello first, then whatever the box sends.
	sctx, scancel := context.WithTimeout(ctx, 45*time.Second)
	defer scancel()
	stream := client.Events(sctx, occulited.EventsOptions{})
	kinds := map[string]int{}
	hello := false
	for done := false; !done; {
		select {
		case m, ok := <-stream.Messages():
			if !ok {
				done = true
				break
			}
			kinds[m.Type]++
			if m.Hello != nil {
				hello = true
			}
		case <-sctx.Done():
			done = true
		}
	}
	t.Logf("event stream, 45 s: %v", kinds)
	if !hello {
		t.Error("the event stream sent no hello")
	}
}
