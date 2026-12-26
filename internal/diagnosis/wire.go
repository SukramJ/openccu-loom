// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"maps"
	"slices"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// ToAPI is the wire form of a diagnosis, shared by REST, the WebSocket
// broadcast and MCP so the three surfaces cannot drift. Lists are never
// null on the wire.
func ToAPI(d *hmevent.Diagnosis) hmapi.Diagnosis {
	ph := maps.Clone(d.Placeholders)
	if ph == nil {
		ph = map[string]string{}
	}
	return hmapi.Diagnosis{
		Key:            d.Key,
		Code:           d.Code,
		Parent:         nonNil(d.Parent),
		Kind:           d.Kind,
		Severity:       d.Severity,
		Responsibility: d.Responsibility,
		Shared:         nonNil(d.Shared),
		Likely:         d.Likely,
		Scope: hmapi.DiagnosisScope{
			Central:     d.Scope.CentralName,
			InterfaceID: d.Scope.InterfaceID,
			Device:      d.Scope.Device,
		},
		Placeholders: ph,
		ReportID:     d.ReportID,
		State:        string(d.State),
		Since:        d.Since.UTC(),
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}
