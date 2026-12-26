// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
)

const fallbackClientID = "supervisor-fallback"

// gateHook is a broker login that refuses every CONNECT while closed is set,
// and always the user name "wrong". It also asks, at every CONNECT, how many
// of the daemon's clients still hold a link: they share one client id, so any
// number above zero is two connections under it.
type gateHook struct {
	mochi.HookBase
	closed   atomic.Bool
	attempts atomic.Int64
	overlaps atomic.Int64

	mu       sync.Mutex
	clients  []mqtt.Client
	liveSubs int
	peakSubs int
}

func (h *gateHook) ID() string { return "gate" }

func (h *gateHook) Provides(b byte) bool {
	return b == mochi.OnConnectAuthenticate || b == mochi.OnACLCheck
}

func (h *gateHook) OnACLCheck(*mochi.Client, string, bool) bool { return true }

func (h *gateHook) OnConnectAuthenticate(cl *mochi.Client, _ packets.Packet) bool {
	if cl.ID != fallbackClientID {
		return true
	}
	h.attempts.Add(1)
	h.mu.Lock()
	for _, c := range h.clients {
		if cs, ok := c.(mqtt.ConnectionStatus); ok && cs.IsConnected() {
			h.overlaps.Add(1)
		}
	}
	h.mu.Unlock()
	return !h.closed.Load() && string(cl.Properties.Username) != "wrong"
}

// subscribers is a [SubscriberBuilder] that counts the live subscriber sets.
func (h *gateHook) subscribers(_ context.Context, c mqtt.Client, _ *mqtt.Bridge) (func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients = append(h.clients, c)
	h.liveSubs++
	h.peakSubs = max(h.peakSubs, h.liveSubs)
	return sync.OnceFunc(func() {
		h.mu.Lock()
		h.liveSubs--
		h.mu.Unlock()
	}), nil
}

func (h *gateHook) subs() (live, peak int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.liveSubs, h.peakSubs
}

// startGatedSupervisor boots a supervisor against a broker guarded by a
// [gateHook] and returns both with the configuration it runs on.
func startGatedSupervisor(t *testing.T) (*mqttSupervisor, *gateHook, *config.Config) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := mochi.New(&mochi.Options{Logger: supervisorLogger()})
	gate := &gateHook{}
	if err := srv.AddHook(gate, nil); err != nil {
		t.Fatalf("broker: add gate: %v", err)
	}
	if err := srv.AddListener(listeners.NewNet("fallback-test", ln)); err != nil {
		t.Fatalf("broker: add listener: %v", err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { closeTestBroker(t, srv) })

	s := newSup(t)
	s.retryDelay = 20 * time.Millisecond
	s.retryMaxDelay = 20 * time.Millisecond
	s.SetSubscriberBuilder(gate.subscribers)
	cfg := brokerMQTTCfg("tcp://"+ln.Addr().String(), fallbackClientID)
	cfg.North.MQTT.TopicBase = "before"
	if err := s.Start(t.Context(), cfg); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { s.Shutdown(context.Background()) })
	return s, gate, cfg
}

// runsOn reports whether a connected stack with topic base is live behind the
// Wiring every publisher holds.
func runsOn(s *mqttSupervisor, base string) bool {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil || cur.cfg.TopicBase != base || s.Wiring().Bridge() != cur.bridge {
		return false
	}
	cs, ok := cur.client.(mqtt.ConnectionStatus)
	return ok && cs.IsConnected()
}

func (h *gateHook) assertNeverDoubled(t *testing.T) {
	t.Helper()
	if n := h.overlaps.Load(); n != 0 {
		t.Errorf("%d CONNECTs arrived while an earlier client still held a link under the same client id", n)
	}
	if live, peak := h.subs(); live != 1 || peak != 1 {
		t.Errorf("subscriber sets: %d live, %d at most at once, want 1 and 1", live, peak)
	}
}

// TestSwapUnderTheSameClientIDFallsBackToTheRunningConfiguration saves a
// configuration the broker refuses. The two stacks share a client id, so the
// running one had to stop first; it has to come back.
//
// The request that carried the save ends before the swap does, which must not
// cost the bridge its return.
func TestSwapUnderTheSameClientIDFallsBackToTheRunningConfiguration(t *testing.T) {
	t.Parallel()
	s, gate, running := startGatedSupervisor(t)

	refused := *running
	refused.North.MQTT.TopicBase = "after"
	refused.North.MQTT.Username = "wrong"
	refused.North.MQTT.Password = "wrong"
	reqCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Swap(reqCtx, &refused); err == nil {
		t.Error("Swap to a configuration the broker refuses returned nil, want the connect error")
	}
	if !runsOn(s, "before") {
		t.Fatal("no connected stack on the previous configuration after the refused swap; MQTT is off")
	}
	gate.assertNeverDoubled(t)
}

// TestSwapFallbackIsRetriedUntilTheBrokerAccepts refuses the previous
// configuration too, as a broker that restarts during the save does.
func TestSwapFallbackIsRetriedUntilTheBrokerAccepts(t *testing.T) {
	t.Parallel()
	s, gate, running := startGatedSupervisor(t)

	next := *running
	next.North.MQTT.TopicBase = "after"
	gate.closed.Store(true)
	if err := s.Swap(t.Context(), &next); err == nil {
		t.Error("Swap against a closed broker returned nil, want the connect error")
	}
	if s.Wiring().Bridge() != nil {
		t.Error("the Wiring still routes to the bridge of a stopped stack")
	}
	tried := gate.attempts.Load()
	waitForCond(t, 5*time.Second, func() bool { return gate.attempts.Load() > tried })

	gate.closed.Store(false)
	waitForCond(t, 5*time.Second, func() bool {
		live, _ := gate.subs()
		return live == 1 && runsOn(s, "before")
	})
	gate.assertNeverDoubled(t)
}

// TestDisablingMQTTEndsAPendingRetry switches MQTT off while the supervisor
// still waits for the broker. The retry must not bring the bridge back.
func TestDisablingMQTTEndsAPendingRetry(t *testing.T) {
	t.Parallel()
	s, gate, running := startGatedSupervisor(t)

	next := *running
	next.North.MQTT.TopicBase = "after"
	gate.closed.Store(true)
	_ = s.Swap(t.Context(), &next)
	if err := s.Swap(t.Context(), mqttCfg(false)); err != nil {
		t.Fatalf("Swap to a disabled configuration: %v", err)
	}
	gate.closed.Store(false)
	tried := gate.attempts.Load()
	time.Sleep(200 * time.Millisecond) // ten retry delays
	if n := gate.attempts.Load(); n != tried {
		t.Errorf("%d connects after MQTT was switched off", n-tried)
	}
	if s.Wiring().Bridge() != nil {
		t.Error("MQTT is on again after it was switched off")
	}
}
