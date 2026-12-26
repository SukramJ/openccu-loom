// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

const testTokenFile = "/run/box.api"

func tokenFileRowSvc() *fakeCentralAdminService {
	return &fakeCentralAdminService{centrals: map[string]sqlite.CentralRow{
		"box": {
			Name: "box", Host: "box.local", SystemType: "openccu-lite",
			APITokenFile: testTokenFile, Enabled: true,
			Interfaces: []config.InterfaceSpec{{Name: "HmIP-RF"}},
		},
	}}
}

// TestUpdateCentral_TokenFile pins what an update does to the path of the
// token file: a payload that never mentions it keeps it, and one that
// supplies another token source, or leaves openccu-lite, drops it.
func TestUpdateCentral_TokenFile(t *testing.T) {
	t.Parallel()
	const lite = `{"host":"box.local","enabled":true,"interfaces":[{"name":"HmIP-RF"}]`
	for name, tc := range map[string]struct {
		body string
		want string
	}{
		"omitted":          {lite + `}`, testTokenFile},
		"masked token":     {lite + `,"api_token_plain":"***"}`, testTokenFile},
		"cleared variable": {lite + `,"api_token_env":""}`, testTokenFile},
		"replaced":         {lite + `,"api_token_file":"/run/other.api"}`, "/run/other.api"},
		"new token":        {lite + `,"api_token_plain":"` + testLiteToken + `"}`, ""},
		"new variable":     {lite + `,"api_token_env":"BOX_TOKEN"}`, ""},
		"paired":           {lite + `,"pairing_id":"p1"}`, ""},
		"other system":     {lite + `,"system_type":"ccu","username":"Admin"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			svc := tokenFileRowSvc()
			req := withChiParam(httptest.NewRequest(http.MethodPut, "/admin/centrals/box", strings.NewReader(tc.body)), "name", "box")
			w := httptest.NewRecorder()
			UpdateCentral(svc, nil, &pairedOnboarding{}).ServeHTTP(w, req)
			if w.Code != http.StatusNoContent {
				t.Fatalf("PUT = %d %s", w.Code, w.Body.String())
			}
			if got := svc.centrals["box"].APITokenFile; got != tc.want {
				t.Errorf("stored api_token_file = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGetCentral_TokenFileHiddenFromViewer pins that the path of the token
// file goes with the other fields that say how the system is reached.
func TestGetCentral_TokenFileHiddenFromViewer(t *testing.T) {
	t.Parallel()
	for role, want := range map[auth.Role]string{auth.RoleViewer: "", auth.RoleAdmin: testTokenFile} {
		w := centralRowRequest(t, GetCentral(tokenFileRowSvc()), "/api/v1/centrals/box", &auth.Identity{Subject: "x", Role: role})
		var row sqlite.CentralRow
		if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if row.APITokenFile != want {
			t.Errorf("role %v: api_token_file = %q, want %q", role, row.APITokenFile, want)
		}
	}
}

// TestUpdateCentral_NewTokenReplacesTheVariable pins that a token supplied
// for a central that reads its token from an environment variable takes
// effect: the variable wins where the token is read, so keeping its name
// would leave the new token unused.
func TestUpdateCentral_NewTokenReplacesTheVariable(t *testing.T) {
	t.Parallel()
	const lite = `{"host":"box.local","enabled":true,"interfaces":[{"name":"HmIP-RF"}]`
	for name, tc := range map[string]struct{ body, want string }{
		"omitted":      {lite + `}`, "BOX_TOKEN"},
		"masked token": {lite + `,"api_token_plain":"***"}`, "BOX_TOKEN"},
		"new token":    {lite + `,"api_token_plain":"` + testLiteToken + `"}`, ""},
		"paired":       {lite + `,"pairing_id":"p1"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			svc := tokenFileRowSvc()
			row := svc.centrals["box"]
			row.APITokenFile, row.APITokenEnv = "", "BOX_TOKEN"
			svc.centrals["box"] = row
			req := withChiParam(httptest.NewRequest(http.MethodPut, "/admin/centrals/box", strings.NewReader(tc.body)), "name", "box")
			w := httptest.NewRecorder()
			UpdateCentral(svc, nil, &pairedOnboarding{}).ServeHTTP(w, req)
			if w.Code != http.StatusNoContent {
				t.Fatalf("PUT = %d %s", w.Code, w.Body.String())
			}
			if got := svc.centrals["box"].APITokenEnv; got != tc.want {
				t.Errorf("stored api_token_env = %q, want %q", got, tc.want)
			}
		})
	}
}
