// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

const wiredCentral = "wired-box"

// wiredRetiredTopics are the retained topics a daemon up to 0.123.0 left for
// the install mode of BidCos-Wired: the sensor, the button and the countdown.
func wiredRetiredTopics() []string {
	return []string{
		"homeassistant/sensor/" + wiredCentral + "_central/install_mode_bidcos-wired/config",
		"homeassistant/button/" + wiredCentral + "_central/install_mode_bidcos-wired_button/config",
		"openccu-loom/status/" + wiredCentral + "/hub/install_mode/BidCos-Wired",
	}
}

// restCall performs one authenticated REST call.
func restCall(t *testing.T, h *harness.Harness, method, path string, body any) (status int, respBody []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s body: %v", path, err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := h.REST().NewRequest(method, path, rd)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: read body: %v", method, path, err)
	}
	return resp.StatusCode, b
}

// TestE2EWiredBusIsSearchedNotPaired runs the daemon against a box with a
// radio and a wired interface. The wired one offers the bus search on every
// surface and a pairing window on none, the retained entities an earlier
// daemon left for that window are emptied, and a press on the MQTT button
// reaches the wired interface process as searchDevices.
//
// The simulator has no searchDevices method and answers with a fault, so
// what the scan finds is covered by the composition-root test in
// cmd/openccu-loom; here the call itself is the proof.
func TestE2EWiredBusIsSearchedNotPaired(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{NoCentral: true, EnableMQTT: true})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	rec := newHoldRecorder(t, h)
	for _, topic := range wiredRetiredTopics() {
		if err := h.MQTT().Publish(topic, []byte(`{"left":"behind"}`), true, 1); err != nil {
			t.Fatalf("seed %s: %v", topic, err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake, err := litefake.Start(ctx, litefake.Options{
		Interfaces: []string{"BidCos-RF", "BidCos-Wired"},
		Devices:    []string{"HM-LC-Sw1-Pl", "HMW-LC-Sw2-DR"},
	})
	if err != nil {
		t.Fatalf("litefake.Start: %v", err)
	}
	t.Cleanup(func() { _ = fake.Close() })
	u, err := url.Parse(fake.URL())
	if err != nil {
		t.Fatalf("parse litefake URL: %v", err)
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("split host: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	if status, body := restCall(t, h, http.MethodPost, "/api/v1/centrals", map[string]any{
		"name": wiredCentral, "host": host, "json_rpc_port": port, "system_type": "openccu-lite",
		"api_token_plain": litefake.DefaultToken,
		"interfaces":      []map[string]any{{"name": "BidCos-RF"}, {"name": "BidCos-Wired"}},
		"enabled":         true,
	}); status != http.StatusCreated {
		t.Fatalf("POST /api/v1/centrals: status %d, body %s", status, body)
	}

	// The pairing windows: the radio only.
	var windows []string
	waitFor(t, 60*time.Second, func() bool {
		status, body := restCall(t, h, http.MethodGet, "/api/v1/install-mode/interfaces", nil)
		var entries []struct {
			Interface string `json:"interface"`
		}
		if status != http.StatusOK || json.Unmarshal(body, &entries) != nil {
			return false
		}
		windows = nil
		for _, e := range entries {
			windows = append(windows, e.Interface)
		}
		return len(windows) > 0
	})
	if !slices.Equal(windows, []string{"BidCos-RF"}) {
		t.Fatalf("GET /install-mode/interfaces lists %v, want BidCos-RF only: hs485d has no setInstallMode", windows)
	}

	// How a device joins, per interface.
	var ifaces []struct {
		Interface string `json:"interface"`
		Pairing   string `json:"pairing"`
	}
	if status, body := restCall(t, h, http.MethodGet, "/api/v1/interfaces", nil); status != http.StatusOK || json.Unmarshal(body, &ifaces) != nil {
		t.Fatalf("GET /interfaces: status %d, body %s", status, body)
	}
	got := map[string]string{}
	for _, i := range ifaces {
		got[i.Interface] = i.Pairing
	}
	if got["BidCos-RF"] != "window" || got["BidCos-Wired"] != "search" {
		t.Errorf("GET /interfaces pairing = %v, want BidCos-RF window and BidCos-Wired search", got)
	}

	// Opening the window is refused and names the way that works.
	if status, body := restCall(t, h, http.MethodPost, "/api/v1/install-mode/interfaces",
		map[string]any{"interface": "BidCos-Wired", "active": true}); status != http.StatusUnprocessableEntity ||
		!strings.Contains(string(body), "bus search") {
		t.Errorf("POST /install-mode/interfaces for BidCos-Wired: status %d, body %s; want 422 naming the bus search", status, body)
	}

	// Home Assistant: the search button is declared, the old entities go.
	button := "homeassistant/button/" + wiredCentral + "_central/device_search_bidcos-wired/config"
	waitForOrFail(t, 60*time.Second, "the search button and the emptied old topics", func() bool {
		retained := rec.retained(func(topic string) bool {
			return topic == button || slices.Contains(wiredRetiredTopics(), topic)
		})
		return slices.Equal(retained, []string{button})
	})

	// The press reaches the wired interface process.
	if err := h.MQTT().Publish("openccu-loom/set/"+wiredCentral+"/hub/device_search/BidCos-Wired",
		[]byte("PRESS"), false, 1); err != nil {
		t.Fatalf("press: %v", err)
	}
	waitForOrFail(t, 30*time.Second, "searchDevices on the wired interface", func() bool {
		for _, c := range fake.Calls() {
			if strings.HasSuffix(c.Path, "/BidCos-Wired") && slices.Contains(c.RPCMethods, "searchDevices") {
				return true
			}
		}
		return false
	})
}
