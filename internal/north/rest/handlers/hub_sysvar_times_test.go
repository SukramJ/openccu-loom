// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// The sysvar list carries the model's change and seen times in the data
// point format, and omits both for a variable never observed.
func TestListSysvars_CarriesTheChangeTime(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	seen := hub.NewSysvar("test-ccu", "Modus", "", hmenum.HubValueTypeInteger, nil)
	seen.OnValue(hmtypes.IntValue(1))
	h.PutSysvar(seen)
	h.PutSysvar(hub.NewSysvar("test-ccu", "Leer", "", hmenum.HubValueTypeInteger, nil))

	w := httptest.NewRecorder()
	ListSysvars(&testHubIndex{h: h}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/sysvars", http.NoBody))
	var body []SysvarSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, w.Body.String())
	}
	byName := map[string]SysvarSummary{}
	for _, s := range body {
		byName[s.Name] = s
	}
	want := seen.LastChangedAt().UTC().Format("2006-01-02T15:04:05.000Z")
	if got := byName["Modus"].LastChangedAt; got != want {
		t.Errorf("last_changed_at = %q, want %q", got, want)
	}
	if _, err := time.Parse(time.RFC3339, byName["Modus"].LastSeenAt); err != nil {
		t.Errorf("last_seen_at %q: %v", byName["Modus"].LastSeenAt, err)
	}
	if l := byName["Leer"]; l.LastChangedAt != "" || l.LastSeenAt != "" {
		t.Errorf("unobserved variable reports times %q / %q", l.LastChangedAt, l.LastSeenAt)
	}
}
