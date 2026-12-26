// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine

import "github.com/SukramJ/openccu-loom/pkg/hmevent"

// IncidentSources returns the sources the incident a zone shows has
// accumulated, oldest first, for the tests outside this package. The daemon
// gets them with every output cycle ([FireOptions.Sources]).
func (e *Engine) IncidentSources(zoneID string) []hmevent.SecuritySourceRef {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.zones[zoneID]
	if !ok {
		return nil
	}
	if shown := a.shownTracks(); len(shown) > 0 {
		return shown[0].sourcesCopy()
	}
	return nil
}
