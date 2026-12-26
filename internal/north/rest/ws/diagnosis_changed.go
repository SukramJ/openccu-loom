// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"sync"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/wiring"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// DiagnosisTopic is the topic a central's diagnosis changes ride.
func DiagnosisTopic(centralName string) string {
	return "system." + centralName + ".diagnoses"
}

// DiagnosisChangedSubscriber bridges per-central
// [hmevent.DiagnosisChangedEvent] from the domain bus to the WebSocket
// [*Hub] as `diagnosis.changed`, whose payload is the diagnosis itself
// ([hmapi.Diagnosis]). There is no WebSocket list command: a client reads
// the open set from `GET /diagnoses` and reconciles against it, so a frame
// missed across a reconnect costs nothing.
type DiagnosisChangedSubscriber struct {
	reg *central.Registry
	hub *Hub
	// remove detaches the registry observer Start installed, together with
	// every per-central subscription it attached — see the field on
	// [SystemStatusSubscriber] for the full ownership rule.
	remove func()
}

// NewDiagnosisChangedSubscriber returns a subscriber bound to reg and hub.
func NewDiagnosisChangedSubscriber(reg *central.Registry, hub *Hub) *DiagnosisChangedSubscriber {
	return &DiagnosisChangedSubscriber{reg: reg, hub: hub}
}

// Start subscribes to every central the registry holds now and to every one
// registered later.
func (s *DiagnosisChangedSubscriber) Start() {
	if s.reg == nil || s.hub == nil {
		return
	}
	s.remove = s.reg.OnRegisterDeclared(wiring.Seam{
		Name:         "ws.diagnosis_changed",
		Collaborator: "*ws.DiagnosisChangedSubscriber",
		Phase:        wiring.PhasePerCentral,
		Why:          "a client reconciling against GET /diagnoses learns that the open set moved only from this push; without it a CCU fault opened after the page loaded stays invisible until a reload",
	}, s.StartCentral)
}

// StartCentral attaches this subscriber to a single central's event bus and
// returns the unwire (nil when there was nothing to attach). It is the
// observer the registry runs per central.
func (s *DiagnosisChangedSubscriber) StartCentral(u *central.Unit) func() {
	if s == nil || s.hub == nil || u == nil || u.EventBus == nil {
		return nil
	}
	hub := s.hub
	// Seed and changes are ordered here, not on the bus: a change published
	// on another goroutine can be delivered after the call that made it
	// returned, so the open set read below may already be older than a
	// change still on its way. A key a change has reached since the
	// subscription is not seeded; for every other key no change can
	// overtake the seed, because both publish under mu.
	var (
		mu      sync.Mutex
		changed = map[string]bool{}
	)
	unsubscribe := u.EventBus.Subscribe(func(e hmevent.DiagnosisChangedEvent) {
		mu.Lock()
		defer mu.Unlock()
		changed[e.Diagnosis.Key] = true
		hub.Publish(Event{
			Kind:    KindChange,
			Topic:   DiagnosisTopic(e.Diagnosis.Scope.CentralName),
			Type:    string(hmevent.EventTypeDiagnosisChanged),
			When:    e.Timestamp(),
			Payload: diagnosis.ToAPI(&e.Diagnosis),
		})
	})
	// The central's bring-up starts before this sink attaches, so a
	// diagnosis can already be open: it goes on the hub as a first
	// observation, which a client resuming from an earlier cursor replays.
	if u.Diagnoses != nil {
		open := u.Diagnoses.Open()
		mu.Lock()
		for i := range open {
			d := &open[i]
			if changed[d.Key] {
				continue
			}
			hub.Publish(Event{
				Kind:    KindInitial,
				Topic:   DiagnosisTopic(d.Scope.CentralName),
				Type:    string(hmevent.EventTypeDiagnosisChanged),
				When:    d.Since,
				Payload: diagnosis.ToAPI(d),
			})
		}
		mu.Unlock()
	}
	return unsubscribe
}

// Stop removes the registry observer and drops every subscription it
// attached — including the ones for centrals adopted after Start.
func (s *DiagnosisChangedSubscriber) Stop() {
	if s.remove != nil {
		s.remove()
		s.remove = nil
	}
}
