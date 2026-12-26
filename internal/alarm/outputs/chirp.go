// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"context"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sirencdp "github.com/SukramJ/openccu-loom/internal/model/custom/siren"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// chirpDuration bounds one confirmation-tone emission. The tones are
// intrinsically short; the finite duration keeps the atomic paramset
// write bounded either way (S1 applies to every acoustic write).
const chirpDuration = time.Second

// Chirp implements engine.OutputPort: best-effort confirmation
// squawks and countdown ticks on the zone's chirp outputs. Chirps
// degrade first (S5): emissions are rate-limited per output, ticks
// thin to an accelerating pattern, and every chirp is suppressed
// while a time-bounded alarm activation of the zone is in flight —
// chirp radio budget must never compete with a stop. A steady alarm
// light has no such bound and does not suppress chirps.
func (m *Manager) Chirp(ctx context.Context, zoneID string, req engine.ChirpRequest) error {
	if isTick(req.Kind) && !tickDue(req.Remaining) {
		return nil
	}
	m.mu.Lock()
	instances := append([]*instance(nil), m.byZone[zoneID]...)
	m.mu.Unlock()
	m.chirpOn(ctx, zoneID, instances, req.Kind)
	return nil
}

// chirpOn plays one chirp on every chirp output among instances. The tone
// that announces a pre-alarm is exempt from the rate limit: it comes once per
// incident, and a countdown tick just before it must not swallow it.
func (m *Manager) chirpOn(ctx context.Context, zoneID string, instances []*instance, kind engine.ChirpKind) {
	m.mu.Lock()
	zoneBusy := false
	for _, act := range m.active {
		if act.zoneID == zoneID {
			zoneBusy = true
			break
		}
	}
	m.mu.Unlock()
	if zoneBusy {
		return
	}
	now := time.Now()
	for _, inst := range instances {
		if inst.row.Class != hmenum.AlarmOutputClassChirp {
			continue
		}
		m.mu.Lock()
		last := m.lastChirp[inst.row.ID]
		tooSoon := now.Sub(last) < chirpMinGap && kind != engine.ChirpPreAlarm
		if !tooSoon {
			m.lastChirp[inst.row.ID] = now
		}
		m.mu.Unlock()
		if tooSoon {
			continue
		}
		if err := m.emitChirp(ctx, inst, kind); err != nil {
			m.log.Debug("alarm chirp emission failed", "output", inst.row.ID, "error", err)
		}
	}
}

// emitChirp plays one chirp on one output: an ASIR confirmation tone
// or an MP3 soundfile, both at low priority.
func (m *Manager) emitChirp(ctx context.Context, inst *instance, kind engine.ChirpKind) error {
	if inst.cfg.SoundfileIndex > 0 {
		dev, err := m.resolver.Sound(inst.row.CentralName, inst.row.ChannelAddress)
		if err != nil {
			return err
		}
		return dev.PlayChirp(ctx, inst.cfg.SoundfileIndex, chirpVolume(inst), hmenum.CommandPriorityLow)
	}
	tone := m.chirpTone(inst, kind)
	if tone == "" {
		return nil
	}
	dev, err := m.resolver.Siren(inst.row.CentralName, inst.row.ChannelAddress)
	if err != nil {
		return err
	}
	// The selection pointer is what reaches the wire; without it the
	// device replays its last-observed selection — after a full alarm
	// that would be a slice of the alarm tone instead of the chirp.
	return dev.TurnOn(ctx, sirencdp.OnConfig{
		Duration: chirpDuration, AcousticSelection: &tone, AcousticTone: tone,
	}, hmenum.CommandPriorityLow)
}

// chirpVolume resolves the configured MP3 chirp volume, defaulting to
// half scale when the output leaves it unset.
func chirpVolume(inst *instance) float64 {
	if inst.cfg.Volume != nil {
		return *inst.cfg.Volume
	}
	return 0.5
}

// chirpTone resolves the configured tone label for a chirp kind.
func (m *Manager) chirpTone(inst *instance, kind engine.ChirpKind) string {
	switch kind {
	case engine.ChirpArmSquawk:
		return inst.cfg.ChirpArmTone
	case engine.ChirpDisarmSquawk:
		return inst.cfg.ChirpDisarmTone
	case engine.ChirpCountdownTick, engine.ChirpEntryWarning, engine.ChirpChime, engine.ChirpPreAlarm:
		return inst.cfg.ChirpTickTone
	default:
		return ""
	}
}

// isTick reports whether the kind is a countdown tick.
func isTick(kind engine.ChirpKind) bool {
	return kind == engine.ChirpCountdownTick || kind == engine.ChirpEntryWarning
}

// tickDue implements the accelerating countdown pattern: one tick
// every ten seconds until the final ten, then every other second.
func tickDue(remaining time.Duration) bool {
	s := int(remaining.Round(time.Second).Seconds())
	if s <= 0 {
		return false
	}
	if s <= 10 {
		return s%2 == 0
	}
	return s%10 == 0
}
