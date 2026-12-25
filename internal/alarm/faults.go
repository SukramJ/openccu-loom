// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package alarm

import (
	"maps"
	"slices"
	"strings"
	"sync"
)

// faults holds what makes the alarm system unhealthy, by where it comes
// from. The output drivers report their own changes; a sensor with an
// unreadable configuration is found when the engine loads. The system, and a
// zone, is healthy only when neither has anything outstanding.
type faults struct {
	mu          sync.Mutex
	outputs     bool              // an output has failed
	outputZones map[string]bool   // zones with a failed output
	sensors     map[string]string // unreadable sensor ID → zone ID
}

// setOutputs takes the health of the output drivers and reports whether it
// is the health of the whole system: an output that works again does not make
// up for a sensor that does not protect.
func (f *faults) setOutputs(healthy bool) (announce bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outputs = !healthy
	return !healthy || len(f.sensors) == 0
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

// setSensors takes the unreadable sensors. It returns the ones not known yet,
// the health of every zone that had or has one, and whether the last fault of
// the system went away.
func (f *faults) setSensors(sensors map[string]string) (added []string, zones map[string]bool, recovered bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := f.sensors
	f.sensors = sensors
	for id := range sensors {
		if _, known := before[id]; !known {
			added = append(added, id)
		}
	}
	slices.Sort(added)
	zones = map[string]bool{}
	for _, list := range []map[string]string{before, sensors} {
		for zoneID := range maps.Values(list) {
			zones[zoneID] = f.zoneHealthyLocked(zoneID)
		}
	}
	return added, zones, len(before) > 0 && len(sensors) == 0 && !f.outputs
}

// zoneHealthyLocked tells whether a zone has no fault. The caller holds f.mu.
func (f *faults) zoneHealthyLocked(zoneID string) bool {
	if f.outputZones[zoneID] {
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

// refreshSensorFaults shows a sensor the engine had to leave out the way a
// failed output shows: the zone lacks a part of its protection until the
// configuration is repaired or the sensor removed. The engine has logged and
// journaled it.
func (s *Service) refreshSensorFaults() {
	added, zones, recovered := s.faults.setSensors(s.engine.UnreadableSensors())
	switch {
	case len(added) > 0:
		s.outputHealth(false, "alarm sensor configuration unreadable: "+strings.Join(added, ", "))
	case recovered:
		s.outputHealth(true, "alarm sensor configuration readable again")
	}
	for zoneID, healthy := range zones {
		s.setPanelZoneHealth(zoneID, healthy)
	}
}
