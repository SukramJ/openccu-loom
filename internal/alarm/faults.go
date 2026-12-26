// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"slices"
	"strings"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// faults holds what makes the alarm system unhealthy, by where it comes
// from. The output drivers report their own changes; a zone or sensor with an
// unreadable configuration is found when the engine loads. The system is
// healthy only when none of them has anything outstanding.
type faults struct {
	mu      sync.Mutex
	outputs bool                             // an output has failed
	sensors map[string]string                // unreadable sensor ID → zone ID
	zones   map[string]engine.UnreadableZone // unreadable zones by ID
}

// setOutputs takes the health of the output drivers and reports whether it
// is the health of the whole system: an output that works again does not make
// up for a zone or sensor that does not protect.
func (f *faults) setOutputs(healthy bool) (announce bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outputs = !healthy
	return !healthy || len(f.sensors)+len(f.zones) == 0
}

// setConfig takes the unreadable zones and sensors. It returns what to call
// the ones not known yet, and whether the last fault of the system went away.
func (f *faults) setConfig(
	unreadable map[string]engine.UnreadableZone, sensors map[string]string,
) (added []string, recovered bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	beforeZones, beforeSensors := f.zones, f.sensors
	f.zones, f.sensors = unreadable, sensors
	for id, z := range unreadable {
		if _, known := beforeZones[id]; !known {
			added = append(added, "zone "+z.Name)
		}
	}
	for id := range sensors {
		if _, known := beforeSensors[id]; !known {
			added = append(added, "sensor "+id)
		}
	}
	slices.Sort(added)
	had := len(beforeZones)+len(beforeSensors) > 0
	return added, had && len(unreadable)+len(sensors) == 0 && !f.outputs
}

// runningConfig returns the configuration the engine goes on with for a zone
// whose stored one cannot be read, nil when there is none.
func (f *faults) runningConfig(zoneID string) *engine.ZoneConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.zones[zoneID].Running
}

// onOutputHealth takes the health the output manager reports for the system.
func (s *Service) onOutputHealth(healthy bool, note string) {
	if s.faults.setOutputs(healthy) {
		s.outputHealth(healthy, note)
	}
}

// refreshConfigFaults shows a zone or sensor with an unreadable
// configuration in the health: a part of the protection is missing, or will
// be after the next restart, until the configuration is repaired or removed.
// The engine has logged and journaled it. The panel of the zone stays
// available, because the zone still protects, and a surface that shows it
// unavailable can neither disarm nor silence it.
func (s *Service) refreshConfigFaults() {
	added, recovered := s.faults.setConfig(s.engine.UnreadableZones(), s.engine.UnreadableSensors())
	switch {
	case len(added) > 0:
		s.outputHealth(false, "alarm configuration unreadable: "+strings.Join(added, ", "))
	case recovered:
		s.outputHealth(true, "alarm configuration readable again")
	}
}

// zoneConfig reads the configuration of a stored zone. When it cannot be
// read, the one the engine goes on with counts: a panel that dropped its code
// requirement, or a schedule that no longer arms, would undo the protection
// the zone still has.
func (s *Service) zoneConfig(row *sqlitestore.AlarmZoneRow) (engine.ZoneConfig, error) {
	cfg, err := engine.ParseZoneConfig(row.ConfigJSON)
	if err != nil {
		if running := s.faults.runningConfig(row.ID); running != nil {
			return *running, nil
		}
	}
	return cfg, err
}
