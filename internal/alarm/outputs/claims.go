// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"context"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Claims: which incident keeps which output on. A zone can have more
// than one incident running — a smoke alarm beside an intrusion — and
// both may fire the same output. Every successful fire records a claim of
// its incident on the enrolled row; an output is switched off only when
// the last incident claiming it has ended, so the end of one alarm never
// cuts off the other.
//
// A claim runs until the end of the time its incident fired the output
// for. For an acoustic output that is exactly the time the incident
// reserved on its ledger, so keeping an output on for the longest claim
// never makes it sound longer than its incidents paid for.
//
// The bookkeeping is in-memory by design, like the shared-channel
// demands: after a restart no row is claimed and every stop proceeds,
// which is the safe direction (device off).

// steadyClaim is the end of a claim without a deadline: an alarm light
// stays on until its incident ends.
var steadyClaim time.Time

// claimLive reports whether a claim ending at until still holds at now.
func claimLive(until, now time.Time) bool {
	return until.Equal(steadyClaim) || until.After(now)
}

// claimFor records that the incident keeps the row on for d from now and
// arms the row's stop for the end of its longest claim. A later fire of
// the same incident replaces its earlier claim, as it replaces the write.
// The end of that earlier claim is returned, for a caller that claims
// ahead of a write which may fail.
func (m *Manager) claimFor(inst *instance, incidentID int64, d time.Duration, s stopper) (earlier time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	earlier = m.claims[inst.row.ID][incidentID]
	m.setClaimLocked(inst.row.ID, incidentID, time.Now().Add(d))
	m.armLongestClaimLocked(inst, s)
	return earlier
}

// claimSteady records that the incident keeps the row on until it ends. An
// earlier incident's stop may still be waiting for its read-back; that is
// dropped, or it would find the output on and switch it off again.
func (m *Manager) claimSteady(inst *instance, incidentID int64) {
	m.mu.Lock()
	m.setClaimLocked(inst.row.ID, incidentID, steadyClaim)
	m.cancelWatchdogLocked(inst.row.ID)
	m.mu.Unlock()
}

func (m *Manager) setClaimLocked(rowID string, incidentID int64, until time.Time) {
	if m.claims[rowID] == nil {
		m.claims[rowID] = map[int64]time.Time{}
	}
	m.claims[rowID][incidentID] = until
}

// armLongestClaimLocked arms the row's stop for the end of its longest
// live claim, replacing the stop armed before. It reports whether any
// claim holds the row; a claim without a deadline holds it without a
// stop, because only the end of its incident ends it. The caller holds
// m.mu.
func (m *Manager) armLongestClaimLocked(inst *instance, s stopper) bool {
	now := time.Now()
	held := false
	var longest time.Time
	var owner int64
	for incidentID, until := range m.claims[inst.row.ID] {
		if !claimLive(until, now) {
			continue
		}
		held = true
		if until.After(longest) {
			longest, owner = until, incidentID
		}
	}
	if longest.After(now) {
		m.armStopWatchdogLocked(inst, owner, longest.Sub(now), s)
	}
	return held
}

// withdrawClaim takes back a claim whose activation write failed and
// reinstates the incident's earlier one. The stop goes back to what the
// claims then need: an output an earlier fire already switched on must
// not lose its only bound to the failed write of a later one.
func (m *Manager) withdrawClaim(inst *instance, incidentID int64, earlier time.Time, s stopper) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if earlier.After(time.Now()) {
		m.claims[inst.row.ID][incidentID] = earlier
	} else {
		delete(m.claims[inst.row.ID], incidentID)
	}
	if m.armLongestClaimLocked(inst, s) {
		return
	}
	m.cancelWatchdogLocked(inst.row.ID)
	// Nothing is sounding, so the channel demand has to be given back as
	// well, or it would keep another zone's stop from being written.
	delete(m.demands, inst.row.ID)
}

// longestClaim returns the longest time any live claim still holds a row
// of the zone on the instance's channel, and the row it holds. Only rows
// match accepts count, and not the claims of the incident except (0
// leaves none out). Rows, not only the instance's own: the device behind
// a channel keeps one duration, whichever row wrote it.
func (m *Manager) longestClaim(
	inst *instance, match func(hmenum.AlarmOutputClass) bool, except int64,
) (time.Duration, *instance) {
	key := demandChannelKey(inst.row.CentralName, inst.row.ChannelAddress)
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	var longest time.Duration
	var owner *instance
	for _, other := range m.byZone[inst.row.ZoneID] {
		if !match(other.row.Class) || demandChannelKey(other.row.CentralName, other.row.ChannelAddress) != key {
			continue
		}
		for incidentID, until := range m.claims[other.row.ID] {
			if except != 0 && incidentID == except {
				continue
			}
			if d := until.Sub(now); d > longest {
				longest, owner = d, other
			}
		}
	}
	return longest, owner
}

// acousticClass and opticalSirenClass select the rows a write for the
// respective half of a channel has to respect.
func acousticClass(class hmenum.AlarmOutputClass) bool { return class.Acoustic() }

func opticalSirenClass(class hmenum.AlarmOutputClass) bool {
	return class == hmenum.AlarmOutputClassOpticalSiren
}

// heldBySibling reports whether switching the instance off would also
// switch off what another row of the zone still claims on the same
// channel: an ASIR takes one stop for tone and flash together, and its
// confirmation chirps share the channel as well.
//
// A tone gives way to nothing but another tone. When only a flash or a
// light is still claimed, the stop goes ahead: the reserved acoustic time
// is over, and sounding on for the sake of a light would break the bound.
// The siren stopper then keeps the flash where the device can.
func (m *Manager) heldBySibling(inst *instance) bool {
	key := demandChannelKey(inst.row.CentralName, inst.row.ChannelAddress)
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, other := range m.byZone[inst.row.ZoneID] {
		if other.row.ID == inst.row.ID ||
			demandChannelKey(other.row.CentralName, other.row.ChannelAddress) != key {
			continue
		}
		if inst.row.Class.Acoustic() && !other.row.Class.Acoustic() {
			continue
		}
		for _, until := range m.claims[other.row.ID] {
			if claimLive(until, now) {
				return true
			}
		}
	}
	return false
}

// StopIncident implements the end of one incident: its claims are
// released, and every stoppable output of the zone no other incident
// claims is switched off. An output still claimed stays on, with its stop
// moved to the end of the claims that remain.
//
// An output nobody claims is stopped as well, like in [Manager.StopAll]:
// after a restart the claims are gone while a device may still be on.
func (m *Manager) StopIncident(ctx context.Context, zoneID string, incidentID int64) error {
	m.mu.Lock()
	instances := append([]*instance(nil), m.byZone[zoneID]...)
	// All of them first: a row further down the list must not hold a
	// shared channel for the incident that is ending.
	for _, inst := range instances {
		delete(m.claims[inst.row.ID], incidentID)
	}
	m.mu.Unlock()
	return m.stopUnclaimed(ctx, zoneID, incidentID, instances)
}

// stillClaimed reports whether an incident still claims the row, and
// moves the row's stop to the end of its longest remaining claim.
func (m *Manager) stillClaimed(inst *instance, s stopper) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.armLongestClaimLocked(inst, s)
}
