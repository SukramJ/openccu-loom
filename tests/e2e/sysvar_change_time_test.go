// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// sysvarChangedAt reads the change time the daemon reports for the pushed
// sysvar.
func sysvarChangedAt(t *testing.T, h *harness.Harness) string {
	t.Helper()
	req, err := h.REST().NewRequest(http.MethodGet, "/api/v1/sysvars/"+pushedSysvar, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatalf("read %s: %v", pushedSysvar, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var sv struct {
		LastChangedAt string `json:"last_changed_at"`
	}
	if err := json.Unmarshal(body, &sv); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	if sv.LastChangedAt == "" {
		t.Fatalf("%s carries no last_changed_at: %s", pushedSysvar, body)
	}
	return sv.LastChangedAt
}

// restartThroughTheGate restarts the daemon with the CCU booting, so the
// second process goes through the readiness-gated bring-up, then lets the
// CCU finish and waits for want.
func restartThroughTheGate(t *testing.T, h *harness.Harness, between func(), want float64) {
	t.Helper()
	h.SetCCUReady(false)
	h.Restart(t)
	if between != nil {
		between()
	}
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login after restart: %v", err)
	}
	h.SetCCUReady(true)
	waitSysvarValue(t, h, want, 30*time.Second)
}

// A system variable whose value did not change across a daemon restart
// keeps the change time the first process recorded. Without the stored
// time the second process would stamp its own first observation, which is
// later.
func TestE2ESysvarChangeTimeSurvivesARestart(t *testing.T) {
	t.Parallel()
	h := startSysvarDaemon(t, harness.Options{})
	before := sysvarChangedAt(t, h)

	restartThroughTheGate(t, h, nil, 21.5)

	if after := sysvarChangedAt(t, h); after != before {
		t.Errorf("last_changed_at after restart = %s, want the stored %s", after, before)
	}
}

// A value that changed while the daemon was down is stamped with the CCU's
// write time, not with the stored time and not with the first observation
// after the restart. The CCU finishes booting well after the write, so the
// first observation alone would be seconds late.
func TestE2ESysvarChangeWhileDownIsStampedWithTheCCUWriteTime(t *testing.T) {
	t.Parallel()
	h := startSysvarDaemon(t, harness.Options{})
	before := sysvarChangedAt(t, h)

	var written time.Time
	restartThroughTheGate(t, h, func() {
		st := h.CCU().V().State()
		st.SetSystemVariable(pushedSysvar, 23.0)
		sv, ok := st.SystemVariable(pushedSysvar)
		if !ok {
			t.Fatalf("simulator lost %s", pushedSysvar)
		}
		written = time.Unix(0, int64(sv.Timestamp*float64(time.Second)))
		time.Sleep(2500 * time.Millisecond)
	}, 23)

	after := sysvarChangedAt(t, h)
	b, errB := time.Parse(time.RFC3339, before)
	a, errA := time.Parse(time.RFC3339, after)
	if errB != nil || errA != nil {
		t.Fatalf("parse %q / %q: %v %v", before, after, errB, errA)
	}
	if !a.After(b) {
		t.Errorf("last_changed_at after a change while down = %s, want later than %s", after, before)
	}
	// The CCU reports the write as a whole-second age, so the daemon's
	// time is within a second of the write; the first observation is at
	// least 2.5 s later.
	if d := a.Sub(written); d < -time.Second || d > time.Second {
		t.Errorf("last_changed_at = %s, want the CCU write time %s (±1 s), off by %s", after, written.UTC().Format(time.RFC3339Nano), d)
	}
}

// A change the CCU pushed after the last scan is stored when the daemon
// stops, so the restart keeps its time. The scan interval is an hour here:
// without the store on stop, the table still holds the boot scan's value,
// and the second process stamps its own first observation.
func TestE2ESysvarPushedChangeSurvivesARestartBeforeTheNextScan(t *testing.T) {
	t.Parallel()
	on := true
	h := startSysvarDaemon(t, harness.Options{SysvarValueChange: &on})
	waitLog(t, h, `"msg":"hub.sysvar_value_change.active"`)
	h.CCU().V().State().SetSystemVariable(pushedSysvar, 23.0)
	waitSysvarValue(t, h, 23, 10*time.Second)
	pushed := sysvarChangedAt(t, h)

	restartThroughTheGate(t, h, nil, 23)

	if after := sysvarChangedAt(t, h); after != pushed {
		t.Errorf("last_changed_at after restart = %s, want the pushed change's %s", after, pushed)
	}
}
