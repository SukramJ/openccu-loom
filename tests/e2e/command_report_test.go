//go:build e2e

// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

type e2eCommandReport struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Target struct {
		Address     string `json:"address"`
		InterfaceID string `json:"interface_id"`
		Known       bool   `json:"known"`
		Model       string `json:"model"`
	} `json:"target"`
	Commands []struct {
		Address      string   `json:"address"`
		Method       string   `json:"method"`
		Parameters   []string `json:"parameters"`
		Surface      string   `json:"surface"`
		Outcome      string   `json:"outcome"`
		Confirmation string   `json:"confirmation"`
	} `json:"commands"`
}

// A write through the REST surface of a running daemon lands in the
// central's write-outcome ring and is reported by a command cut: the
// interface client's write hook the composition root installs records it
// with the surface its ingress stamped, the device model names the target,
// and the settle sink the device pipeline installs on the data point marks
// it confirmed when the simulator's event echoes the written value.
func TestE2EACommandReportFollowsARESTWrite(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	dev := findBSMDevice(t, h)
	if dev == "" {
		t.Fatal("no HmIP-BSM in the simulator's device set")
	}
	channel := dev + ":4"

	put, err := h.REST().NewRequest(http.MethodPut, "/api/v1/devices/"+dev+"/channels/4/data-points/STATE/value",
		strings.NewReader(`{"value":true}`))
	if err != nil {
		t.Fatal(err)
	}
	put.Header.Set("Content-Type", "application/json")
	resp, err := h.REST().Do(put)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("PUT value: %d", resp.StatusCode)
	}

	var rep e2eCommandReport
	deadline := time.Now().Add(20 * time.Second)
	for {
		rep = cutCommandReport(t, h, channel)
		if len(rep.Commands) > 0 && rep.Commands[len(rep.Commands)-1].Confirmation == "confirmed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no confirmed write in the command report: %+v", rep)
		}
		time.Sleep(250 * time.Millisecond)
	}
	w := rep.Commands[len(rep.Commands)-1]
	if rep.Kind != "command" || w.Surface != "rest" || w.Outcome != "ok" || w.Method != "set_value" ||
		w.Address != channel || len(w.Parameters) != 1 || w.Parameters[0] != "STATE" {
		t.Fatalf("write = %+v in report %s", w, rep.ID)
	}
	if !rep.Target.Known || !strings.Contains(rep.Target.Model, "BSM") || rep.Target.InterfaceID != "ccu-e2e-HmIP-RF" {
		t.Fatalf("target = %+v", rep.Target)
	}

	status, pub := getReport(t, h, "/api/v1/diagnostic-reports/"+rep.ID)
	if status != http.StatusOK || strings.Contains(string(pub), dev) || !strings.Contains(string(pub), `"surface":"rest"`) {
		t.Fatalf("public variant (status %d) must keep the write and drop the address:\n%s", status, pub)
	}
}

func cutCommandReport(t *testing.T, h *harness.Harness, address string) e2eCommandReport {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"central": "ccu-e2e", "kind": "command", "address": address})
	req, err := h.REST().NewRequest(http.MethodPost, "/api/v1/diagnostic-reports", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST command cut: %d %s", resp.StatusCode, raw)
	}
	var rep e2eCommandReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return rep
}
