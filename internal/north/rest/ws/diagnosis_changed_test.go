// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/ccu"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

func TestDiagnosisChangedSubscriberNilSafe(t *testing.T) {
	t.Parallel()
	s := NewDiagnosisChangedSubscriber(nil, nil)
	s.Start()
	s.Stop()
}

// TestDiagnosisChangedSinkFansOutEveryEventType drives a real central's
// diagnosis recorder and asserts that every change it publishes — an
// opening, a code change on the same key, a clearing — reaches the hub as
// one `diagnosis.changed` frame on the central's diagnosis topic, carrying
// the diagnosis in its wire form. A sink that dropped one state would leave
// a client's Repairs issue open, or never open it.
func TestDiagnosisChangedSinkFansOutEveryEventType(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	reg := central.NewRegistry()
	cu, err := central.New(central.Config{Name: "test-ccu"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(cu); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	sub := NewDiagnosisChangedSubscriber(reg, hub)
	sub.Start()
	t.Cleanup(sub.Stop)

	const iface = "test-ccu-HmIP-RF"
	cu.Diagnoses.ObserveTopology(diagnosis.Topology{
		Host:       "ccu.example",
		Interfaces: []diagnosis.InterfaceTopology{{ID: iface, ListenerBound: true, Port: 8120}},
	})
	lost := ccu.StateChanged{Interface: "HmIP-RF", To: ccu.StateReconnecting, Cause: ccu.CausePingFailed, Err: hmerr.ErrNoConnection}
	cu.Diagnoses.ObserveConnection(iface, lost)
	cu.Diagnoses.ObserveConnection(iface, ccu.RecoveryFailed{Interface: "HmIP-RF", Err: hmerr.ErrNoConnection})
	cu.Diagnoses.ObserveConnection(iface, ccu.StateChanged{Interface: "HmIP-RF", To: ccu.StateConnected})

	want := []struct{ code, state string }{
		{diagnosis.CodeCCUUnreachable, string(hmevent.DiagnosisOpen)},
		{diagnosis.CodeRecoveryExhausted, string(hmevent.DiagnosisOpen)},
		{diagnosis.CodeRecoveryExhausted, string(hmevent.DiagnosisCleared)},
	}
	topic := DiagnosisTopic("test-ccu")
	deadline := time.Now().Add(2 * time.Second)
	var frames []Event
	for time.Now().Before(deadline) {
		frames = hub.Replay(0, func(t string) bool { return t == topic }).Events
		if len(frames) >= len(want) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(frames) != len(want) {
		t.Fatalf("%d frames on %s, want %d", len(frames), topic, len(want))
	}
	for i, w := range want {
		ev := frames[i]
		if ev.Type != string(hmevent.EventTypeDiagnosisChanged) {
			t.Fatalf("frame %d type %q", i, ev.Type)
		}
		p, ok := ev.Payload.(hmapi.Diagnosis)
		if !ok {
			t.Fatalf("frame %d payload %T, want hmapi.Diagnosis", i, ev.Payload)
		}
		if p.Code != w.code || p.State != w.state || p.Scope.Central != "test-ccu" || p.Key != "test-ccu/ccu-reachability" {
			t.Errorf("frame %d = %s/%s on %s, want %s/%s", i, p.Code, p.State, p.Key, w.code, w.state)
		}
	}
}

// TestDiagnosisChangedSinkSeedsWhatOpenedBeforeItAttached pins the boot
// order: a central's bring-up starts before the WebSocket sinks attach, so
// its first diagnosis opens with nobody listening. The sink puts the open
// set on the hub as first observations when it attaches; without that a
// client resuming from an earlier cursor never sees the diagnosis.
func TestDiagnosisChangedSinkSeedsWhatOpenedBeforeItAttached(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	reg := central.NewRegistry()
	cu, err := central.New(central.Config{Name: "test-ccu"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	if err := reg.Register(cu); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	const iface = "test-ccu-HmIP-RF"
	cu.Diagnoses.ObserveTopology(diagnosis.Topology{
		Host:       "ccu.example",
		Interfaces: []diagnosis.InterfaceTopology{{ID: iface, ListenerBound: true, Port: 8120}},
	})
	cu.Diagnoses.ObserveConnection(iface, ccu.RecoveryFailed{Interface: "HmIP-RF", Err: hmerr.ErrNoConnection})

	sub := NewDiagnosisChangedSubscriber(reg, hub)
	sub.Start()
	t.Cleanup(sub.Stop)

	frames := hub.Replay(0, func(t string) bool { return t == DiagnosisTopic("test-ccu") }).Events
	if len(frames) != 1 {
		t.Fatalf("%d frames after attaching, want the one open diagnosis", len(frames))
	}
	if frames[0].Kind != KindInitial {
		t.Errorf("seed kind %q, want %q", frames[0].Kind, KindInitial)
	}
	if p, _ := frames[0].Payload.(hmapi.Diagnosis); p.Code != diagnosis.CodeRecoveryExhausted || p.State != "open" {
		t.Errorf("seed payload %+v", frames[0].Payload)
	}
}
