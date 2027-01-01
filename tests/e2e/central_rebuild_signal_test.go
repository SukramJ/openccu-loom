// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// The tests in this file pin what a WebSocket client is told when the whole
// model of a central is torn down and built again. assets/wsapi.json
// documents it at `central.readiness_changed` and at `resume`.

// rebuildFrame is what these tests read of a frame: the name of a control
// frame or the type of an event, and whether a readiness event says ready.
type rebuildFrame struct {
	name  string
	ready bool
	seq   uint64
}

const readinessChanged = "central.readiness_changed"

// nextRebuildFrame reads one frame; ok is false once timeout passes without one.
func nextRebuildFrame(t *testing.T, ws *harness.WSClient, timeout time.Duration) (f rebuildFrame, ok bool) {
	t.Helper()
	op, ev, err := ws.NextFrame(timeout)
	if err != nil {
		return rebuildFrame{}, false
	}
	if op != "event" {
		return rebuildFrame{name: op}, true
	}
	f = rebuildFrame{name: ev.Type, seq: ev.Seq}
	if ev.Type == readinessChanged {
		var p struct {
			Ready bool `json:"ready"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			t.Fatalf("decode %s: %v", ev.Type, err)
		}
		f.ready = p.Ready
	}
	return f, true
}

// dialEvents opens an event stream on every topic.
func dialEvents(t *testing.T, f *holdFixture, since *uint64) *harness.WSClient {
	t.Helper()
	ws, err := f.h.REST().DialWS("/api/v1/events")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	if err := ws.Subscribe([]string{"*"}, since, 10*time.Second); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	return ws
}

// checkRebuildOrder asserts the order of a rebuild's events: the old model
// leaves, ready turns false, the new model arrives, ready turns true.
func checkRebuildOrder(t *testing.T, frames []rebuildFrame) {
	t.Helper()
	var removed, created, notReady, ready int
	for _, f := range frames {
		switch {
		case f.name == "device.removed":
			removed++
			if notReady > 0 {
				t.Error("device.removed of the old model after the central left ready")
			}
		case f.name == "device.created":
			created++
			if notReady == 0 {
				t.Error("device.created of the new model before the central left ready")
			}
			if ready > 0 {
				t.Error("device.created of the new model after the central was ready again")
			}
		case f.name == readinessChanged && f.ready:
			ready++
		case f.name == readinessChanged:
			notReady++
		}
	}
	if removed == 0 || created == 0 || notReady == 0 || ready == 0 {
		t.Errorf("removed %d, created %d, not ready %d, ready %d: want each at least once", removed, created, notReady, ready)
	}
}

func TestE2EAModelRebuildIsSignalledOverReadiness(t *testing.T) {
	t.Parallel()
	for name, rebuild := range map[string]func(f *holdFixture){
		"restart after an edit": func(f *holdFixture) { f.put(f.toggleTLSSkip(true)) },
		"cache reset": func(f *holdFixture) {
			status, body := f.do(http.MethodPost, "/api/v1/admin/cache/clear",
				map[string]string{"kind": "central", "central": adoptedCentralName})
			if status != http.StatusOK {
				f.t.Fatalf("cache clear: status %d, body %s", status, body)
			}
		},
		"off and on": func(f *holdFixture) {
			f.put(func(row map[string]any) { row["enabled"] = false })
			f.put(func(row map[string]any) { row["enabled"] = true })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newHoldFixture(t, []string{"HmIP-BSM", "HmIP-BROLL"}, nil)
			ws := dialEvents(t, f, nil)
			rebuild(f)

			var frames []rebuildFrame
			var ready, resync bool
			for !ready || !resync {
				fr, ok := nextRebuildFrame(t, ws, holdBudget)
				if !ok {
					t.Fatalf("stream ended: ready again %v, replay_lost %v", ready, resync)
				}
				frames = append(frames, fr)
				ready = ready || fr.name == readinessChanged && fr.ready
				resync = resync || fr.name == "replay_lost"
			}
			checkRebuildOrder(t, frames)

			// A client that was away during the rebuild reads it from the replay.
			var since uint64
			for _, fr := range frames {
				if fr.seq > 0 {
					since = fr.seq - 1
					break
				}
			}
			late := dialEvents(t, f, &since)
			var replayed []rebuildFrame
			for {
				fr, ok := nextRebuildFrame(t, late, 30*time.Second)
				if !ok {
					t.Fatal("the resume was not answered")
				}
				if fr.name == "replay_lost" {
					t.Fatal("the resume answered replay_lost, want the rebuild's events")
				}
				if fr.name == "replay_done" {
					break
				}
				replayed = append(replayed, fr)
			}
			checkRebuildOrder(t, replayed)
		})
	}
}

// A lost and restored connection to the CCU keeps the model, so the central
// must not look rebuilt. That the daemon reports it unhealthy and healthy
// again is the control that the connection was really lost.
func TestE2EAReconnectDoesNotLeaveReady(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{CheckConnectionInterval: 4 * time.Second})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	f := &holdFixture{t: t, h: h}
	f.await("the daemon listing a device", func() bool { return findBSMDevice(t, h) != "" })
	ws := dialEvents(t, f, nil)

	// The boot may still be announcing itself: start from a ready central.
	for ok := true; ok; {
		_, ok = nextRebuildFrame(t, ws, holdQuiet)
	}
	ws = dialEvents(t, f, nil)

	awaitHealthy := func(want bool) {
		t.Helper()
		for {
			op, ev, err := ws.NextFrame(2 * holdBudget)
			if err != nil {
				t.Fatalf("no system.status_changed with healthy=%v: %v", want, err)
			}
			if op != "event" {
				continue
			}
			var p struct {
				Healthy bool `json:"healthy"`
				Ready   bool `json:"ready"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				t.Fatalf("decode %s: %v", ev.Type, err)
			}
			switch {
			case ev.Type == readinessChanged && !p.Ready:
				t.Fatal("the central left ready on a reconnect")
			case ev.Type == "device.removed" || ev.Type == "device.created":
				t.Fatalf("%s on a reconnect", ev.Type)
			case ev.Type == "system.status_changed" && p.Healthy == want:
				return
			}
		}
	}
	if err := h.CCU().Stop(); err != nil {
		t.Fatalf("stop mock CCU: %v", err)
	}
	awaitHealthy(false)
	if err := h.CCU().V().Start(); err != nil {
		t.Fatalf("restart mock CCU: %v", err)
	}
	awaitHealthy(true)
}
