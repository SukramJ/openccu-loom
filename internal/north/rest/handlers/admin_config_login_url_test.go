// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// exporterURLs are the two exporter addresses that can carry a login: one is
// a plain field of a section without secrets, the other one is nested.
var exporterURLs = map[string]struct {
	section configstore.Section
	set     func(cfg *config.Config, url string)
	get     func(cfg *config.Config) string
	body    func(url string) string
}{
	"measurements": {
		section: configstore.SectionMeasurements,
		set:     func(cfg *config.Config, url string) { cfg.North.Measurements.Endpoint = url },
		get:     func(cfg *config.Config) string { return cfg.North.Measurements.Endpoint },
		body:    func(url string) string { return `{"bucket":"new","endpoint":"` + url + `"}` },
	},
	"tracing": {
		section: configstore.SectionREST,
		set:     func(cfg *config.Config, url string) { cfg.North.REST.Tracing.OTLPEndpoint = url },
		get:     func(cfg *config.Config) string { return cfg.North.REST.Tracing.OTLPEndpoint },
		body:    func(url string) string { return `{"cors":["new"],"tracing":{"otlp_endpoint":"` + url + `"}}` },
	},
}

// TestExporterURLLogin reads each address with its login masked, sends it
// back and sends others that carry the mask.
func TestExporterURLLogin(t *testing.T) {
	t.Parallel()
	const stored = "https://anna:exp0rt-pass@store.example/base"
	const masked = "https://***@store.example/base"
	for name, field := range exporterURLs {
		service := func(t *testing.T) *fakeConfigAdminSvc {
			t.Helper()
			cfg := mqttSectionConfig()
			field.set(cfg, stored)
			row, ok, err := configstore.MarshalSection(field.section, cfg)
			if err != nil || !ok {
				t.Fatalf("marshal %s: %v %v", field.section, ok, err)
			}
			return &fakeConfigAdminSvc{
				getSectionRow:   sqlitestore.SectionRow{Section: string(field.section), ValueJSON: row},
				effectiveResult: &configstore.EffectiveResult{Config: cfg},
			}
		}
		t.Run(name+"/answers mask it", func(t *testing.T) {
			t.Parallel()
			fake := service(t)
			effective := httptest.NewRecorder()
			GetEffectiveConfig(fake).ServeHTTP(effective, httptest.NewRequest(http.MethodGet, "/api/v1/config/effective", http.NoBody))
			for answer, w := range map[string]*httptest.ResponseRecorder{
				"effective": effective, "section": getSection(fake, string(field.section)),
			} {
				body := w.Body.String()
				if !strings.Contains(body, masked) || strings.Contains(body, "anna") || strings.Contains(body, "exp0rt-pass") {
					t.Errorf("%s = %d, want %s and no login: %s", answer, w.Code, masked, body)
				}
			}
		})
		for url, want := range map[string]string{
			masked:                             stored,
			"https://bert:n3w@store.example":   "https://bert:n3w@store.example",
			"https://store.example/base":       "https://store.example/base",
			"https://***@other.example/base":   "",
			"https://***:n3w@store.example":    "",
			"https://anna:***@store.example/x": "",
			"<unparsable endpoint>":            "",
		} {
			t.Run(name+"/save "+url, func(t *testing.T) {
				t.Parallel()
				fake := service(t)
				w := putSection(fake, string(field.section), field.body(url))
				if want == "" {
					if w.Code != http.StatusBadRequest || fake.putCalled {
						t.Errorf("save = %d, stored %s; want it refused", w.Code, fake.putJSON)
					}
					return
				}
				saved := &config.Config{}
				if !json.Valid(fake.putJSON) {
					t.Fatalf("save = %d %s, stored %q", w.Code, w.Body.String(), fake.putJSON)
				}
				if err := configstore.ApplySectionToConfig(field.section, fake.putJSON, saved); err != nil {
					t.Fatal(err)
				}
				if got := field.get(saved); got != want {
					t.Errorf("stored URL = %q, want %q", got, want)
				}
			})
		}
	}
}
