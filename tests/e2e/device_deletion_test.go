// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestE2EADeletionIsCheckedAgainstTheSystem drives both sides of a deletion
// through the running daemon. A deleteDevices call the CCU did not send
// removes nothing, although it comes from an address the callback port
// accepts; a device the system deletes leaves the device list.
func TestE2EADeletionIsCheckedAgainstTheSystem(t *testing.T) {
	t.Parallel()
	for _, backend := range []harness.Backend{harness.BackendCCU, harness.BackendOpenCCULite} {
		t.Run(backend.String(), func(t *testing.T) {
			t.Parallel()
			h := bootOnboardingDaemon(t, backend, new(false))
			hotPlug(t, h, backend)
			var addr string
			if !waitFor(t, 30*time.Second, func() bool {
				addr = deviceAddressOfModel(t, h, hotPlugModel)
				return addr != ""
			}) {
				t.Fatalf("the hot-plugged %s was not built", hotPlugModel)
			}

			// An openccu-lite box reports on its own event stream, which
			// nobody else can write to; only a CCU calls back.
			if backend == harness.BackendCCU {
				forgeDeletion(t, h, addr)
				if !waitFor(t, 15*time.Second, func() bool {
					return strings.Contains(h.Logs(), `"msg":"callback.delete_devices"`)
				}) {
					t.Fatal("the forged deleteDevices never reached the daemon")
				}
				// Past the first look at the listing, one second after the
				// report.
				time.Sleep(3 * time.Second)
				if deviceByAddress(t, h, addr) == nil {
					t.Fatalf("%s is gone after a deletion the CCU did not carry out", addr)
				}
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if backend == harness.BackendOpenCCULite {
				h.Lite().V().InterfaceRPC("HmIP-RF").DeleteDevice(ctx, addr, 0)
			} else {
				h.CCU().V().RPC().DeleteDevice(ctx, addr, 0)
			}
			if !waitFor(t, 30*time.Second, func() bool { return deviceByAddress(t, h, addr) == nil }) {
				t.Fatalf("%s is still listed after the system deleted it", addr)
			}
		})
	}
}

// forgeDeletion sends the daemon a deleteDevices call for addr, as any
// program on this host can.
func forgeDeletion(t *testing.T, h *harness.Harness, addr string) {
	t.Helper()
	var port int
	for line := range strings.SplitSeq(h.Logs(), "\n") {
		var rec struct {
			Msg  string `json:"msg"`
			Port int    `json:"port"`
		}
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Msg == "callback.listen" {
			port = rec.Port
		}
	}
	if port == 0 {
		t.Fatal("the daemon did not log its callback port")
	}
	body := fmt.Sprintf(`<?xml version="1.0"?><methodCall><methodName>deleteDevices</methodName><params>`+
		`<param><value><string>%s-HmIP-RF</string></value></param>`+
		`<param><value><array><data><value><string>%s</string></value></data></array></value></param>`+
		`</params></methodCall>`, harness.CentralName, addr)
	url := fmt.Sprintf("http://127.0.0.1:%d/RPC2/%s", port, harness.CentralName)
	resp, err := http.Post(url, "text/xml", strings.NewReader(body)) //nolint:gosec,noctx // the daemon under test on loopback
	if err != nil {
		t.Fatalf("POST deleteDevices: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(answer), "<fault>") {
		t.Fatalf("deleteDevices answered %d: %s", resp.StatusCode, answer)
	}
}
