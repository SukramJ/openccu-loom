// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// liveSerial is the canonical form of the simulator's serial
// (GODEVCCU0001, tests/e2e/harness/godevccu.go): its last ten characters.
const liveSerial = "DEVCCU0001"

// movedAnchor is the key anchor of a central that moved to new hardware:
// the serial of the system it ran on before, different from liveSerial.
const movedAnchor = "OLDCCU0001"

// TestKeyAnchorKeysHubEntitiesAfterAMove boots the daemon with a key anchor
// that differs from the simulator's serial — the state of a central after a
// move to new hardware (ADR 0096) — and asserts that every key path builds
// from the anchor: the REST hub key, the MQTT discovery unique_id, and the
// anchor reported beside the live serial on /system/ccu. A restart keeps the
// anchor: the pin at connect never replaces it with the live serial.
func TestKeyAnchorKeysHubEntitiesAfterAMove(t *testing.T) {
	t.Parallel()
	h := startSysvarDaemon(t, harness.Options{EnableMQTT: true, KeySerial: movedAnchor})

	anchorPrefix := "loom_" + strings.ToLower(movedAnchor) + "_sysvar_"
	livePrefix := "loom_" + strings.ToLower(liveSerial) + "_sysvar_"

	if id := sysvarUniqueID(t, h, pushedSysvar); !strings.HasPrefix(id, anchorPrefix) {
		t.Errorf("REST sysvar unique_id = %q, want the anchor prefix %q", id, anchorPrefix)
	}

	var (
		mu       sync.Mutex
		liveKeys []string
	)
	matched := awaitTopic(t, h.MQTT(), "homeassistant/#", 30*time.Second, func(topic string, payload []byte) bool {
		var cfg struct {
			UniqueID string `json:"unique_id"`
		}
		if json.Unmarshal(payload, &cfg) != nil {
			return false
		}
		if strings.HasPrefix(cfg.UniqueID, livePrefix) {
			mu.Lock()
			liveKeys = append(liveKeys, cfg.UniqueID)
			mu.Unlock()
		}
		return strings.HasPrefix(cfg.UniqueID, anchorPrefix)
	})
	if matched == "" {
		t.Errorf("no MQTT discovery config with a unique_id under %q", anchorPrefix)
	}
	mu.Lock()
	if len(liveKeys) > 0 {
		t.Errorf("MQTT discovery keyed on the live serial: %v", liveKeys)
	}
	mu.Unlock()

	assertCCUSerials(t, h, liveSerial, movedAnchor)

	h.Restart(t)
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login after restart: %v", err)
	}
	waitSysvarValue(t, h, 21.5, 30*time.Second)
	if got := storedKeySerial(t, h); got != movedAnchor {
		t.Errorf("stored key_serial after restart = %q, want %q", got, movedAnchor)
	}
	if id := sysvarUniqueID(t, h, pushedSysvar); !strings.HasPrefix(id, anchorPrefix) {
		t.Errorf("REST sysvar unique_id after restart = %q, want the anchor prefix %q", id, anchorPrefix)
	}
}

// TestKeyAnchorPinsTheFirstSerial asserts that a central without a
// configured anchor pins the first serial it resolves into its stored row
// (ADR 0096), through the daemon's own bring-up and persistence.
func TestKeyAnchorPinsTheFirstSerial(t *testing.T) {
	t.Parallel()
	h := startSysvarDaemon(t, harness.Options{})

	deadline := time.Now().Add(30 * time.Second)
	var got string
	for time.Now().Before(deadline) {
		if got = storedKeySerial(t, h); got != "" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got != liveSerial {
		t.Errorf("stored key_serial = %q, want the pinned live serial %q", got, liveSerial)
	}
	assertCCUSerials(t, h, liveSerial, liveSerial)
}

func getJSON(t *testing.T, h *harness.Harness, path string, into any) {
	t.Helper()
	req, err := h.REST().NewRequest(http.MethodGet, path, nil)
	if err != nil {
		t.Fatalf("request %s: %v", path, err)
	}
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d: %s", path, resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, into); err != nil {
		t.Fatalf("decode %s: %v (%s)", path, err, body)
	}
}

func sysvarUniqueID(t *testing.T, h *harness.Harness, name string) string {
	t.Helper()
	var sv struct {
		UniqueID string `json:"unique_id"`
	}
	getJSON(t, h, "/api/v1/sysvars/"+name, &sv)
	return sv.UniqueID
}

func storedKeySerial(t *testing.T, h *harness.Harness) string {
	t.Helper()
	var row struct {
		KeySerial string `json:"key_serial"`
	}
	getJSON(t, h, "/api/v1/centrals/"+harness.CentralName, &row)
	return row.KeySerial
}

func assertCCUSerials(t *testing.T, h *harness.Harness, serial, keySerial string) {
	t.Helper()
	var out struct {
		Entries []struct {
			Name      string `json:"name"`
			Serial    string `json:"serial"`
			KeySerial string `json:"key_serial"`
		} `json:"entries"`
	}
	getJSON(t, h, "/api/v1/system/ccu", &out)
	for _, e := range out.Entries {
		if e.Name != harness.CentralName {
			continue
		}
		if e.Serial != serial || e.KeySerial != keySerial {
			t.Errorf("/system/ccu serial=%q key_serial=%q, want %q / %q", e.Serial, e.KeySerial, serial, keySerial)
		}
		return
	}
	t.Errorf("/system/ccu has no entry for %s: %s", harness.CentralName, fmt.Sprint(out.Entries))
}
