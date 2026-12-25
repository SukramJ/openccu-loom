// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestMountMCPNamesTheChannelTypes pins that list_channels over the real
// mount carries the channel type's label in the daemon's language, the one
// the REST device routes answer with.
func TestMountMCPNamesTheChannelTypes(t *testing.T) {
	t.Parallel()
	const address, channelType = "VCU0000001", "SWITCH_TRANSMITTER"
	unit, err := central.New(central.Config{Name: "ccu"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	dev := device.New(device.Config{
		InterfaceID: "ccu-HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Address: address, Model: "HmIP-PS",
	})
	dev.AddChannel(address+":2", 2, channelType, hmenum.ParamsetKeyValues)
	unit.ModelRegistry.Put(dev)
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("register: %v", err)
	}
	translations, err := ccudata.LoadTranslationsEmbedded()
	if err != nil {
		t.Fatalf("translations: %v", err)
	}

	tokens := auth.NewMemoryTokenStore(map[string]auth.Identity{
		"viewer": {Subject: "test-viewer", Role: auth.RoleViewer},
	})
	authMw := auth.NewMiddleware(nil, tokens)
	d := restMountDeps{
		reg:            reg,
		devicesAdapter: adapter.NewDevicesAdapter(reg),
		translations:   translations,
		authMw:         authMw,
		restResolve:    authMw.Resolve,
	}
	cfg := config.Default()
	cfg.Locale = "de"
	cfg.North.MCP.Enabled = true
	srv := httptest.NewServer(mountMCP(cfg, d, http.NotFoundHandler(), nil, slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)

	c := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "pin", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcpsdk.StreamableClientTransport{
		Endpoint:   srv.URL + cfg.North.MCP.MountPath(),
		HTTPClient: &http.Client{Transport: bearerTransport{token: "viewer"}},
	}, nil)
	if err != nil {
		t.Fatalf("connect to the mounted MCP surface: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{
		Name: "list_channels", Arguments: map[string]any{"address": address},
	})
	if err != nil || res.IsError {
		t.Fatalf("list_channels over the mount: err=%v result=%+v", err, res)
	}
	want := adapter.NewParameterLabelAdapter(translations, "de").ChannelTypeLabel(channelType)
	if want == "" || want == channelType {
		t.Fatalf("the catalogue has no German label for %s, the pin would prove nothing", channelType)
	}
	out, _ := res.StructuredContent.(map[string]any)
	channels, _ := out["channels"].([]any)
	for _, raw := range channels {
		if ch, _ := raw.(map[string]any); ch["type"] == channelType {
			if ch["type_label"] != want {
				t.Errorf("type_label = %v, want %q", ch["type_label"], want)
			}
			return
		}
	}
	t.Fatalf("no channel of type %s in %v", channelType, out)
}
