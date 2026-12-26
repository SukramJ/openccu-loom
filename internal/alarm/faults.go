// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// faults holds what makes the alarm system unhealthy, by where it comes
// from. The output drivers report their own changes; a zone or sensor with an
// unreadable configuration is found when the engine loads. The system, and a
// zone, is healthy only when none of them has anything outstanding.
type faults struct {
	mu          sync.Mutex
	outputs     bool                             // an output has failed
	outputZones map[string]bool                  // zones with a failed output
	sensors     map[string]string                // unreadable sensor ID → zone ID
	zones       map[string]engine.UnreadableZone // unreadable zones by ID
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

// setOutputZone takes the health of one zone's outputs and returns the health
// of the zone.
func (f *faults) setOutputZone(zoneID string, healthy bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outputZones == nil {
		f.outputZones = map[string]bool{}
	}
	f.outputZones[zoneID] = !healthy
	return f.zoneHealthyLocked(zoneID)
}

// setConfig takes the unreadable zones and sensors. It returns what to call
// the ones not known yet, the health of every zone that had or has one, and
// whether the last fault of the system went away.
func (f *faults) setConfig(
	unreadable map[string]engine.UnreadableZone, sensors map[string]string,
) (added []string, zones map[string]bool, recovered bool) {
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
	zones = map[string]bool{}
	for _, list := range []map[string]engine.UnreadableZone{beforeZones, unreadable} {
		for zoneID := range list {
			zones[zoneID] = f.zoneHealthyLocked(zoneID)
		}
	}
	for _, list := range []map[string]string{beforeSensors, sensors} {
		for zoneID := range maps.Values(list) {
			zones[zoneID] = f.zoneHealthyLocked(zoneID)
		}
	}
	had := len(beforeZones)+len(beforeSensors) > 0
	return added, zones, had && len(unreadable)+len(sensors) == 0 && !f.outputs
}

// runningConfig returns the configuration the engine goes on with for a zone
// whose stored one cannot be read, nil when there is none.
func (f *faults) runningConfig(zoneID string) *engine.ZoneConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.zones[zoneID].Running
}

// zoneHealthyLocked tells whether a zone has no fault. The caller holds f.mu.
func (f *faults) zoneHealthyLocked(zoneID string) bool {
	if _, unreadable := f.zones[zoneID]; unreadable || f.outputZones[zoneID] {
		return false
	}
	for z := range maps.Values(f.sensors) {
		if z == zoneID {
			return false
		}
	}
	return true
}

// onOutputHealth takes the health the output manager reports for the system.
func (s *Service) onOutputHealth(healthy bool, note string) {
	if s.faults.setOutputs(healthy) {
		s.outputHealth(healthy, note)
	}
}

// onOutputZone takes the health the output manager reports for one zone.
func (s *Service) onOutputZone(zoneID string, healthy bool) {
	s.setPanelZoneHealth(zoneID, s.faults.setOutputZone(zoneID, healthy))
}

// refreshConfigFaults shows a zone or sensor with an unreadable
// configuration the way a failed output shows: a part of the protection is
// missing, or will be after the next restart, until the configuration is
// repaired or removed. The engine has logged and journaled it.
func (s *Service) refreshConfigFaults() {
	added, zones, recovered := s.faults.setConfig(s.engine.UnreadableZones(), s.engine.UnreadableSensors())
	switch {
	case len(added) > 0:
		s.outputHealth(false, "alarm configuration unreadable: "+strings.Join(added, ", "))
	case recovered:
		s.outputHealth(true, "alarm configuration readable again")
	}
	for zoneID, healthy := range zones {
		s.setPanelZoneHealth(zoneID, healthy)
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
