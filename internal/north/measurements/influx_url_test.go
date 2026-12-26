// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package measurements

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// exportOnce sends one sample to endpoint with the production HTTP client and
// returns what the exporter logged.
func exportOnce(t *testing.T, endpoint string) string {
	t.Helper()
	var log bytes.Buffer
	e := NewInfluxExporter(InfluxConfig{
		Endpoint: endpoint, Token: "write-token", FlushInterval: time.Hour,
		Logger: slog.New(slog.NewTextHandler(&log, nil)),
	})
	e.Export(Sample{CentralName: "ccuA", Parameter: "TEMPERATURE", Value: 21, TS: time.Unix(1, 0)})
	if err := e.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	return log.String()
}

// TestInfluxURLLoginIsNotSent pins that the write token is what authenticates
// the exporter, also when the URL carries a login.
func TestInfluxURLLoginIsNotSent(t *testing.T) {
	t.Parallel()
	var authorization []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Values("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	exportOnce(t, "http://anna:exp0rt-pass@"+strings.TrimPrefix(srv.URL, "http://"))
	if len(authorization) != 1 || authorization[0] != "Token write-token" {
		t.Errorf("Authorization = %q, want the write token alone", authorization)
	}
}

func TestInfluxFailureNamesNoURL(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	for reason, endpoint := range map[string]string{
		"refused":            "http://anna:exp0rt-pass@" + host + "/path-token",
		"invalid URL escape": "http://anna:exp0rt-pass%zz@host/path-token",
	} {
		log := exportOnce(t, endpoint)
		if !strings.Contains(log, reason) {
			t.Errorf("the log does not say %q:\n%s", reason, log)
		}
		for _, secret := range []string{"anna", "exp0rt-pass", "path-token"} {
			if strings.Contains(log, secret) {
				t.Errorf("the log shows %q:\n%s", secret, log)
			}
		}
	}
}
