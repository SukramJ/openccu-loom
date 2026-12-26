//go:build e2e

// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// e2eDiagnosis is the slice of the diagnosis wire form this test reads.
type e2eDiagnosis struct {
	Key   string `json:"key"`
	Code  string `json:"code"`
	State string `json:"state"`
	Scope struct {
		Central     string `json:"central"`
		InterfaceID string `json:"interface_id"`
	} `json:"scope"`
}

// TestE2EDiagnosisLifecycleFollowsTheCCU walks a central's reachability
// diagnoses through the production order: the CCU boots not ready, so the
// central-wide `ccu-booting` diagnosis opens and is served on REST and
// broadcast; once the CCU serves it clears. Stopping the interface
// process opens a reachability diagnosis; starting it again clears it.
//
// What it pins is the wiring, not the classifier: the liveness poller of
// the bring-up generation, the recorder fed from the connection watcher,
// the registry's open set behind GET /diagnoses and the WebSocket sink.
// Any one of them unwired leaves REST empty or the broadcast silent.
func TestE2EDiagnosisLifecycleFollowsTheCCU(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{
		AuthMode:                harness.AuthSession,
		StartCCUNotReady:        true,
		CheckConnectionInterval: 2 * time.Second,
	})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	wsc, err := h.REST().DialWS("/api/v1/events")
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer wsc.Close()
	// The first probe runs as the bring-up starts, before this test can
	// subscribe: replay from the start, as a reconnecting client does.
	var fromStart uint64
	if err := wsc.Subscribe([]string{"system.ccu-e2e.diagnoses"}, &fromStart, 10*time.Second); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	centralKey := func(d e2eDiagnosis) bool { return d.Scope.InterfaceID == "" }

	// 1. The CCU is booting.
	booting := awaitOpen(t, h, 60*time.Second, func(d e2eDiagnosis) bool {
		return centralKey(d) && d.Code == "ccu-booting"
	})
	awaitBroadcast(t, wsc, 30*time.Second, func(d e2eDiagnosis) bool {
		return d.Key == booting.Key && d.Code == "ccu-booting" && d.State == "open"
	})

	// 2. The CCU serves: the diagnosis clears on REST and on the wire. The
	// liveness poller re-probes on its own cadence, so this can take one
	// interval.
	h.SetCCUReady(true)
	awaitBroadcast(t, wsc, 90*time.Second, func(d e2eDiagnosis) bool {
		return d.Key == booting.Key && d.State == "cleared"
	})
	awaitAbsent(t, h, 10*time.Second, func(d e2eDiagnosis) bool { return d.Key == booting.Key })

	// 3. The interface process stops: a reachability diagnosis opens. Its
	// codes do not name an interface, so it is the central's.
	// The default mock serves every interface from its one XML-RPC server,
	// which godevccu names "".
	if err := h.CCU().V().StopInterface(""); err != nil {
		t.Fatalf("stop HmIP-RF: %v", err)
	}
	broken := awaitOpen(t, h, 60*time.Second, centralKey)
	if !slices.Contains([]string{"ccu-unreachable", "ccu-not-answering", "recovery-exhausted", "circuit-open"}, broken.Code) {
		t.Fatalf("a stopped interface process opened %q on %s, want a reachability code", broken.Code, broken.Key)
	}
	awaitBroadcast(t, wsc, 30*time.Second, func(d e2eDiagnosis) bool {
		return d.Key == broken.Key && d.State == "open"
	})

	// 4. It starts again: the daemon re-registers and the diagnosis clears.
	if err := h.CCU().V().StartInterface("", false); err != nil {
		t.Fatalf("start HmIP-RF: %v", err)
	}
	awaitBroadcast(t, wsc, 90*time.Second, func(d e2eDiagnosis) bool {
		return d.Key == broken.Key && d.State == "cleared"
	})
	awaitAbsent(t, h, 10*time.Second, func(d e2eDiagnosis) bool { return d.Key == broken.Key })
}

func listDiagnoses(t *testing.T, h *harness.Harness) []e2eDiagnosis {
	t.Helper()
	req, err := h.REST().NewRequest(http.MethodGet, "/api/v1/diagnoses", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/diagnoses: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/diagnoses: status %d", resp.StatusCode)
	}
	var body struct {
		Items []e2eDiagnosis `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode diagnoses: %v", err)
	}
	return body.Items
}

func awaitOpen(t *testing.T, h *harness.Harness, within time.Duration, match func(e2eDiagnosis) bool) e2eDiagnosis {
	t.Helper()
	deadline := time.Now().Add(within)
	var last []e2eDiagnosis
	for time.Now().Before(deadline) {
		last = listDiagnoses(t, h)
		for _, d := range last {
			if d.State == "open" && match(d) {
				return d
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("no matching open diagnosis on GET /diagnoses within %s; open set: %+v", within, last)
	return e2eDiagnosis{}
}

func awaitAbsent(t *testing.T, h *harness.Harness, within time.Duration, match func(e2eDiagnosis) bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	var last []e2eDiagnosis
	for time.Now().Before(deadline) {
		last = listDiagnoses(t, h)
		if !slices.ContainsFunc(last, match) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("diagnosis still open on GET /diagnoses after %s: %+v", within, last)
}

func awaitBroadcast(t *testing.T, wsc *harness.WSClient, within time.Duration, match func(e2eDiagnosis) bool) {
	t.Helper()
	var seen []e2eDiagnosis
	_, err := wsc.NextEvent(within, func(ev harness.PushedEvent) bool {
		if ev.Type != "diagnosis.changed" {
			return false
		}
		var d e2eDiagnosis
		if json.Unmarshal(ev.Payload, &d) != nil {
			return false
		}
		seen = append(seen, d)
		return match(d)
	})
	if err != nil {
		t.Fatalf("no matching diagnosis.changed broadcast within %s (%v); seen: %+v", within, err, seen)
	}
}
