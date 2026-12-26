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
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// The variable the tests change: godevccu's default FLOAT variable
// TargetTemperature, 21.5 at start.
const pushedSysvar = "TargetTemperature"

// The periodic refresh is pushed out to an hour, so within a test only the
// CCU's ValueChange push can carry a changed value to the daemon. The tests
// boot the CCU not ready and flip it, the order a running daemon sees. The
// simulated CCU reports itself as OpenCCU: the ValueChange methods are an
// OpenCCU addition, and a stock CCU's feature set does not offer the push.
func startSysvarDaemon(t *testing.T, opts harness.Options) *harness.Harness {
	t.Helper()
	opts.StartCCUNotReady = true
	opts.SysvarScanInterval = time.Hour
	h := harness.Start(t, opts)
	st := h.CCU().V().State()
	info := st.BackendInfo()
	info.Product = "OpenCCU"
	st.SetBackendInfo(info)
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	h.SetCCUReady(true)
	waitSysvarValue(t, h, 21.5, 30*time.Second)
	return h
}

func sysvarValue(h *harness.Harness) (value float64, known bool, err error) {
	req, err := h.REST().NewRequest(http.MethodGet, "/api/v1/sysvars/"+pushedSysvar, nil)
	if err != nil {
		return 0, false, err
	}
	resp, err := h.REST().Do(req)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, false, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, false, nil
	}
	var sv struct {
		Value *float64 `json:"value"`
	}
	if err := json.Unmarshal(body, &sv); err != nil {
		return 0, false, fmt.Errorf("decode %s: %w", body, err)
	}
	if sv.Value == nil {
		return 0, false, nil
	}
	return *sv.Value, true, nil
}

func waitSysvarValue(t *testing.T, h *harness.Harness, want float64, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	var last float64
	for time.Now().Before(deadline) {
		v, ok, err := sysvarValue(h)
		if err != nil {
			t.Fatalf("read %s: %v", pushedSysvar, err)
		}
		if ok && v == want {
			return
		}
		last = v
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s = %v after %s, want %v", pushedSysvar, last, within, want)
}

// holdsSysvarValue asserts the value stays want for the whole window.
func holdsSysvarValue(t *testing.T, h *harness.Harness, want float64, window time.Duration) {
	t.Helper()
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		v, ok, err := sysvarValue(h)
		if err != nil {
			t.Fatalf("read %s: %v", pushedSysvar, err)
		}
		if !ok || v != want {
			t.Fatalf("%s = %v (known %v), want it to stay %v", pushedSysvar, v, ok, want)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// sysvar_value_change: true — a value changed on the CCU reaches the daemon
// within seconds, without a refresh.
func TestE2ESysvarValueChangeOnPushesTheValue(t *testing.T) {
	t.Parallel()
	on := true
	h := startSysvarDaemon(t, harness.Options{SysvarValueChange: &on})
	waitLog(t, h, `"msg":"hub.sysvar_value_change.active"`)
	waitPushFeature(t, h, true, "")
	h.CCU().V().State().SetSystemVariable(pushedSysvar, 23.0)
	waitSysvarValue(t, h, 23, 10*time.Second)
}

// sysvar_value_change: false — the default: the change waits for the
// periodic refresh.
func TestE2ESysvarValueChangeOffWaitsForTheRefresh(t *testing.T) {
	t.Parallel()
	off := false
	h := startSysvarDaemon(t, harness.Options{SysvarValueChange: &off})
	waitPushFeature(t, h, false, "not_configured")
	h.CCU().V().State().SetSystemVariable(pushedSysvar, 23.0)
	holdsSysvarValue(t, h, 21.5, 5*time.Second)
}

// A CCU without the ValueChange methods keeps the daemon on the periodic
// refresh, with the option on.
func TestE2ESysvarValueChangeWithoutTheMethodsFallsBack(t *testing.T) {
	t.Parallel()
	on := true
	h := startSysvarDaemon(t, harness.Options{SysvarValueChange: &on, WithoutValueChange: true})
	// The CCU answers the subscribe with "method not found" (401), and the
	// listener ends instead of retrying.
	waitLog(t, h, `"msg":"hub.sysvar_value_change.unavailable"`)
	waitPushFeature(t, h, false, "probe_failed")
	h.CCU().V().State().SetSystemVariable(pushedSysvar, 23.0)
	holdsSysvarValue(t, h, 21.5, 5*time.Second)
	if n := strings.Count(h.Logs(), `"msg":"hub.sysvar_value_change.unavailable"`); n != 1 {
		t.Errorf("the listener reported the missing methods %d times, want once", n)
	}
}

// waitPushFeature waits until GET /system/ccu reports the hub.sysvars.push
// feature as wanted: the listener's probe reaches the central's feature set
// through the running daemon, not through a test that sets it.
func waitPushFeature(t *testing.T, h *harness.Harness, available bool, reason string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		req, err := h.REST().NewRequest(http.MethodGet, "/api/v1/system/ccu", nil)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		resp, err := h.REST().Do(req)
		if err != nil {
			t.Fatalf("GET /system/ccu: %v", err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var out struct {
			Entries []struct {
				Features map[string]struct {
					Available bool   `json:"available"`
					Reason    string `json:"reason"`
				} `json:"features"`
			} `json:"entries"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		if len(out.Entries) > 0 {
			f := out.Entries[0].Features["hub.sysvars.push"]
			if f.Available == available && f.Reason == reason {
				return
			}
			last = fmt.Sprintf("%+v", f)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("hub.sysvars.push = %s, want available=%v reason=%q", last, available, reason)
}

func waitLog(t *testing.T, h *harness.Harness, line string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(h.Logs(), line) {
		if time.Now().After(deadline) {
			t.Fatalf("the daemon never logged %s", line)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
