// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package security

import (
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// The handlers in this file serve hidden incidents: a silent panic the
// visibility setting keeps off every surface on site. They report and do
// nothing else. No class, zone or severity moves, because each of those is
// shown and retained; and no report they send is retained, whatever the
// visibility is by now — an incident that opened hidden stays hidden until
// it ends.

// onCovertTriggered reports a hidden incident, once per trigger event.
func (s *Service) onCovertTriggered(e hmevent.AlarmTriggeredEvent) {
	s.notifyCovert(reportInput{
		Verb:       hmenum.SecurityVerbTriggered,
		Sources:    e.Sources,
		ZoneID:     e.ZoneID,
		ZoneName:   e.ZoneName,
		Mode:       e.Mode,
		IncidentID: e.IncidentID,
	})
}

// onCovertStateChanged reports the end of a hidden incident. Its start is
// reported by the trigger event, which names the sources.
func (s *Service) onCovertStateChanged(e hmevent.AlarmStateChangedEvent) {
	if e.To == hmenum.AlarmZoneStateTriggered {
		return
	}
	s.notifyCovert(reportInput{
		Verb:       hmenum.SecurityVerbCleared,
		ZoneID:     e.ZoneID,
		ZoneName:   e.ZoneName,
		Mode:       e.Mode,
		IncidentID: e.IncidentID,
	})
}

// notifyCovert completes and sends a report about a hidden incident, if
// the visibility setting allows one at all.
func (s *Service) notifyCovert(in reportInput) {
	if !s.settings.DuressVisibility.AllowsNotification() {
		return
	}
	s.mu.Lock()
	slug := s.agg.zones[in.ZoneID].Slug
	s.mu.Unlock()
	if slug == "" {
		slug = zoneSlugFallback(in.ZoneName, in.ZoneID)
	}
	in.Class = hmenum.SecurityClassPanic
	in.ZoneSlug = slug
	in.At = time.Now()
	in.Retainable = false
	s.notify(in, false)
}
