// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestAFaultDuringARecoveryIsAnnouncedLast lets an output fail while the
// repair of a sensor is being announced. The healthy message was right when it
// was decided, but it must not arrive after the failure: nothing would correct
// it until the next change.
func TestAFaultDuringARecoveryIsAnnouncedLast(t *testing.T) {
	t.Parallel()
	f := newZoneFaultFixture(t)
	f.zone("eg", readableZone)
	f.sensor(unreadableZone)
	announcing, goOn := make(chan struct{}), make(chan struct{})
	announce := f.svc.outputHealth
	f.svc.outputHealth = func(healthy bool, note string) {
		if healthy {
			close(announcing)
			<-goOn
		}
		announce(healthy, note)
	}
	f.start()
	var mu sync.Mutex
	var bus []bool
	f.svc.Bus().Subscribe(func(e hmevent.AlarmHealthChangedEvent) {
		mu.Lock()
		bus = append(bus, e.Healthy)
		mu.Unlock()
	})

	f.sensor(`{"modes":["full"]}`)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := f.svc.Reload(t.Context()); err != nil {
			t.Errorf("Reload: %v", err)
		}
	}()
	<-announcing
	f.svc.onOutputHealth(false, "siren unreachable")
	close(goOn)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the recovery was never announced")
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []bool{true, false}; !slices.Equal(bus, want) {
		t.Errorf("announced %v, want %v", bus, want)
	}
	if f.svc.Healthy() {
		t.Error("the alarm system shows as healthy although an output failed")
	}
}
