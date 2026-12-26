// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import (
	"log/slog"
	"sync"
)

// Shared-channel arbitration: the same device channel may be enrolled
// as an output in more than one zone. Every successful sustained fire
// records a demand (keyed by the enrolled row id, so a re-fire of the
// same row stays one demand); every stop attempt for a row releases
// its demand first and then only writes the device OFF when no OTHER
// zone still demands the channel. The device therefore keeps sounding
// until the last demanding zone stops — silencing one zone must never
// kill another zone's active alarm on a shared siren.
//
// The bookkeeping is in-memory by design: after a daemon restart all
// demands are gone and every stop proceeds, which is the safe
// direction (device off).

// demandRec records one enrolled row's active claim on its channel.
type demandRec struct {
	channelKey string
	zoneID     string
}

// demandChannelKey scopes a demand to the physical target: the same
// channel address on two centrals is two different devices.
func demandChannelKey(centralName, channelAddress string) string {
	return centralName + "|" + channelAddress
}

// holdChannel makes a write to a channel and the bookkeeping that goes with
// it one step, and returns the function that ends it. The watchdog stops on
// its own goroutine: without this, a stop decided just before an incident
// fires can reach the device just after the fire and leave a running alarm
// dark and silent. The caller must not hold m.mu.
func (m *Manager) holdChannel(inst *instance) (release func()) {
	key := demandChannelKey(inst.row.CentralName, inst.row.ChannelAddress)
	m.mu.Lock()
	l, ok := m.writes[key]
	if !ok {
		l = &sync.Mutex{}
		m.writes[key] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// noteDemand records that the instance's row holds its channel. Called
// after a successful sustained fire write. Idempotent per row id.
func (m *Manager) noteDemand(inst *instance) {
	m.mu.Lock()
	m.demands[inst.row.ID] = demandRec{
		channelKey: demandChannelKey(inst.row.CentralName, inst.row.ChannelAddress),
		zoneID:     inst.row.ZoneID,
	}
	m.mu.Unlock()
}

// releaseDemandForeignRemains drops the row's own demand and reports
// whether another zone still demands the same channel. Callers skip
// the device OFF write (and its verify chain — read-back would keep
// seeing the intentionally-still-active device and escalate a fault)
// when it returns true.
func (m *Manager) releaseDemandForeignRemains(inst *instance) bool {
	key := demandChannelKey(inst.row.CentralName, inst.row.ChannelAddress)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.demands, inst.row.ID)
	for _, rec := range m.demands {
		if rec.channelKey == key && rec.zoneID != inst.row.ZoneID {
			return true
		}
	}
	return false
}

// pruneDemands drops demands and incident claims whose enrolled row no
// longer exists after a Reload (output or zone deleted mid-alarm) so a
// stale one can never block another zone's stop forever.
func (m *Manager) pruneDemands(rowIDs map[string]struct{}) {
	m.mu.Lock()
	for id := range m.demands {
		if _, ok := rowIDs[id]; !ok {
			delete(m.demands, id)
		}
	}
	for id := range m.claims {
		if _, ok := rowIDs[id]; !ok {
			delete(m.claims, id)
		}
	}
	m.mu.Unlock()
}

// logSharedStopDeferred emits the visibility breadcrumb for a skipped
// OFF write on a shared channel.
func (m *Manager) logSharedStopDeferred(inst *instance) {
	m.log.Info("alarm.output_stop_deferred_shared",
		slog.String("output", inst.row.ID),
		slog.String("zone", inst.row.ZoneID),
		slog.String("channel", inst.row.ChannelAddress))
}
