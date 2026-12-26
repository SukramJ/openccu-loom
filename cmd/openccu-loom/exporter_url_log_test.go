// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestExporterStartLinesNameSchemeAndHostOnly starts the measurement and the
// trace exporter with a login and a token in their URLs and reads the log.
func TestExporterStartLinesNameSchemeAndHostOnly(t *testing.T) {
	const url = "http://anna:exp0rt-pass@127.0.0.1:9/path-token"
	for name, tc := range map[string]struct {
		message string
		start   func(t *testing.T, logger *slog.Logger)
	}{
		"measurements": {"measurements.enabled", func(t *testing.T, logger *slog.Logger) {
			t.Helper()
			t.Setenv("LOOM_TEST_WRITE_TOKEN", "write-token")
			exporter := buildMeasurementExporter(config.NorthMeasurements{
				Enabled: new(true), Endpoint: url, TokenEnv: "LOOM_TEST_WRITE_TOKEN",
			}, logger)
			if exporter == nil {
				t.Fatal("no exporter")
			}
			if err := exporter.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
		}},
		"tracing": {"otlp.trace.enabled", func(t *testing.T, logger *slog.Logger) {
			t.Helper()
			cfg := &config.Config{DataDir: t.TempDir()}
			cfg.North.REST.Tracing.OTLPEndpoint = url
			_, teardown := wireSharedInfrastructure(t.Context(), cfg, logger, central.NewRegistry(), &reloadDeps{}, nil)
			teardown()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			tc.start(t, slog.New(slog.NewTextHandler(&log, nil)))
			got := log.String()
			if !strings.Contains(got, tc.message) || !strings.Contains(got, "endpoint=http://127.0.0.1:9 ") &&
				!strings.Contains(got, "endpoint=http://127.0.0.1:9\n") {
				t.Errorf("no line %s with scheme and host:\n%s", tc.message, got)
			}
			for _, secret := range []string{"anna", "exp0rt-pass", "path-token"} {
				if strings.Contains(got, secret) {
					t.Errorf("the log shows %q:\n%s", secret, got)
				}
			}
		})
	}
}
