// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestChangesReachTheStoredChangeLog makes one change per place that records
// (login, device domain, taxonomy domain) in the running daemon, over REST
// and over the socket, and reads the change log back. The domains get their
// recorder from the composition root; the taxonomy one gets it twice, because
// REST and the socket each build their own. The box backend carries the test:
// the simulated CCU can neither rename a device nor create a room.
func TestChangesReachTheStoredChangeLog(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{AuthMode: harness.AuthSession, Backend: harness.BackendOpenCCULite})
	h.Lite().Meta().Seed(*litefake.DefaultMeta()) // its tree of rooms
	rest := h.REST()
	send := func(method, path, body string) {
		t.Helper()
		req, err := rest.NewRequest(method, path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := rest.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		if out := e2eReadBody(t, resp); resp.StatusCode >= 300 && !strings.HasSuffix(path, "/login") {
			t.Fatalf("%s %s = %d %s", method, path, resp.StatusCode, out)
		}
	}
	send(http.MethodPost, "/api/v1/auth/login", `{"username":"typed-by-mistake","password":"wrong"}`)
	if err := rest.LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	var address string
	for _, item := range getJSONArray(t, h, "/api/v1/devices", "items") {
		if dev, ok := item.(map[string]any); ok && address == "" {
			address, _ = dev["address"].(string)
		}
	}
	if address == "" {
		t.Fatal("no device to rename")
	}

	send(http.MethodPatch, "/api/v1/devices/"+address, `{"name":"Renamed over REST"}`)
	send(http.MethodPost, "/api/v1/taxonomy/ccu-e2e/room/nodes", `{"name":"Made over REST"}`)
	wsc, err := rest.DialWS("/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wsc.Close() }()
	for command, args := range map[string]map[string]any{
		"device.rename":        {"address": address, "name": "Renamed over WS"},
		"taxonomy.node_create": {"central": "ccu-e2e", "enum": "room", "name": "Made over WS"},
	} {
		if res, err := wsc.Call(command, command, args, 10*time.Second); err != nil || res.Error != nil {
			t.Fatalf("%s: %v %+v", command, err, res)
		}
	}

	want := []string{
		"login_failed unknown account", "login method=form",
		"device_rename Renamed over REST source=rest", "device_rename Renamed over WS source=websocket",
		"room_function made-over-rest source=rest", "room_function made-over-ws source=websocket",
	}
	var missing []string
	var last []byte
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		resp := e2eGET(t, rest, "/api/v1/audit") //nolint:bodyclose // e2eReadBody closes it
		last = e2eReadBody(t, resp)
		var rows []struct{ User, Action, Note string }
		if err := json.Unmarshal(last, &rows); err != nil {
			t.Fatalf("decode %s: %v", last, err)
		}
		missing = missing[:0]
		for _, w := range want {
			words := strings.SplitN(w, " ", 2)
			found := false
			for _, r := range rows {
				all := r.Action == words[0]
				for _, part := range strings.Split(words[1], " source=") {
					all = all && strings.Contains(r.Note, part)
				}
				found = found || all && (r.User == harness.AdminUser || r.Action == "login_failed" && r.User == "")
			}
			if !found {
				missing = append(missing, w)
			}
		}
		if len(missing) == 0 {
			break
		}
	}
	if len(missing) > 0 {
		t.Errorf("missing %q in %s", missing, last)
	}
	if strings.Contains(string(last), "typed-by-mistake") {
		t.Errorf("the change log carries what was typed: %s", last)
	}
}
