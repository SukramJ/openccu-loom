// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"context"
	"slices"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// SoundingOutput describes one output found sounding during
// reconciliation.
type SoundingOutput struct {
	OutputID      string
	SharedWithCCU bool
}

// Sounding reads the live active-state of every siren-capable output
// of the zone (S4 reconciliation input). Only observed-active outputs
// are reported; unobserved states count as silent — reconciliation
// must not stop or adopt on stale guesses.
func (m *Manager) Sounding(ctx context.Context, zoneID string) []SoundingOutput {
	m.mu.Lock()
	instances := append([]*instance(nil), m.byZone[zoneID]...)
	m.mu.Unlock()

	var out []SoundingOutput
	for _, inst := range instances {
		if m.isSounding(inst) {
			out = append(out, SoundingOutput{OutputID: inst.row.ID, SharedWithCCU: inst.cfg.SharedWithCCU})
		}
	}
	_ = ctx
	return out
}

// isSounding reads one instance's live activity.
func (m *Manager) isSounding(inst *instance) bool {
	switch inst.row.Class {
	case hmenum.AlarmOutputClassAcousticSiren, hmenum.AlarmOutputClassOpticalSiren, hmenum.AlarmOutputClassChirp:
		dev, err := m.resolver.Siren(inst.row.CentralName, inst.row.ChannelAddress)
		if err != nil {
			return false
		}
		aActive, _, aObs := dev.AcousticState()
		oActive, _, oObs := dev.OpticalState()
		return (aObs && aActive) || (oObs && oActive)
	case hmenum.AlarmOutputClassSwitchedSiren:
		dev, err := m.resolver.Actuator(inst.row.CentralName, inst.row.ChannelAddress)
		if err != nil {
			return false
		}
		on, observed := dev.IsOn()
		return observed && on
	case hmenum.AlarmOutputClassSmokeSounder:
		dev, err := m.resolver.SmokeSounder(inst.row.CentralName, inst.row.ChannelAddress)
		if err != nil {
			return false
		}
		active, observed := dev.IsActive()
		return observed && active && dev.IsIntrusion()
	default:
		return false
	}
}

// AdoptBounded arms the stop watchdog for outputs adopted as an
// incident (S4 adopt-before-stop): the elapsed sounding time is
// unknown, so the full bounded duration is accounted on the ledger
// (over-counting is the safe direction) and the stop lands at
// now + bound at the latest.
func (m *Manager) AdoptBounded(ctx context.Context, zoneID string, incidentID int64, outputIDs []string) {
	m.mu.Lock()
	instances := append([]*instance(nil), m.byZone[zoneID]...)
	m.mu.Unlock()
	wanted := map[string]bool{}
	for _, id := range outputIDs {
		wanted[id] = true
	}
	for _, inst := range instances {
		if !wanted[inst.row.ID] {
			continue
		}
		s, ok := m.stopperFor(inst)
		if !ok {
			continue
		}
		d := inst.cfg.acousticDuration(m.defaultSiren)
		// Only acoustic classes consume the acoustic ledger; adopted
		// optical/light activations are bounded but not budgeted.
		if incidentID != 0 && inst.row.Class.Acoustic() {
			if err := m.ledger.AddAcousticMS(ctx, incidentID, d.Milliseconds()); err != nil {
				m.outputFailed(ctx, zoneID, "acoustic_ledger_failed", inst.row.ID, incidentID, err)
			}
		}
		m.claimFor(inst, incidentID, d, s)
	}
}

// BoundSounding gives every sounding output of a zone the engine had to
// leave out the stop its alarm would have had. An output whose stop is still
// to come keeps it, so a repeated pass does not extend the time.
//
// With an incident that includes the smoke detectors that have not reported
// yet. A CCU can be ready without their value, their tone has no end of its
// own, and no later pass is certain. An unneeded stop does no harm.
func (m *Manager) BoundSounding(ctx context.Context, zoneID string, incidentID int64) {
	var ids []string
	for _, so := range m.Sounding(ctx, zoneID) {
		m.mu.Lock()
		_, bounded := m.active[so.OutputID]
		m.mu.Unlock()
		if bounded {
			continue
		}
		ids = append(ids, so.OutputID)
		m.journalEntry(ctx, hmenum.AlarmJournalClassTrigger, zoneID, "sounding_siren_adopted", so.OutputID, incidentID, nil)
	}
	if incidentID != 0 {
		ids = append(ids, m.unreadSmokeSounders(zoneID)...)
	}
	m.AdoptBounded(ctx, zoneID, incidentID, ids)
}

// unreadSmokeSounders returns the smoke detectors of the zone that are there
// but have not reported their state, and have no stop to come.
func (m *Manager) unreadSmokeSounders(zoneID string) []string {
	m.mu.Lock()
	instances := slices.DeleteFunc(slices.Clone(m.byZone[zoneID]), func(inst *instance) bool {
		return inst.row.Class != hmenum.AlarmOutputClassSmokeSounder || m.active[inst.row.ID] != nil
	})
	m.mu.Unlock()
	var ids []string
	for _, inst := range instances {
		dev, err := m.resolver.SmokeSounder(inst.row.CentralName, inst.row.ChannelAddress)
		if err != nil {
			continue
		}
		if _, observed := dev.IsActive(); !observed {
			ids = append(ids, inst.row.ID)
		}
	}
	return ids
}

// StopUnowned stops every sounding output of a disarmed zone that has
// no declared third-party owner (S4: only a siren whose owning zone
// is disarmed, with no always-hot link and no shared-with-CCU flag,
// is stopped immediately).
func (m *Manager) StopUnowned(ctx context.Context, zoneID string) {
	m.mu.Lock()
	instances := append([]*instance(nil), m.byZone[zoneID]...)
	m.mu.Unlock()
	for _, inst := range instances {
		if inst.cfg.SharedWithCCU || !m.isSounding(inst) {
			continue
		}
		s, ok := m.stopperFor(inst)
		if !ok {
			continue
		}
		if err := m.stopAndVerify(ctx, inst, s, 0); err != nil {
			m.outputFailed(ctx, zoneID, "output_stop_failed", inst.row.ID, 0, err)
			continue
		}
		m.journalFault(ctx, zoneID, "reconcile_stopped_unowned_siren", inst.row.ID, 0, nil)
	}
}
