// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package observability_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/observability"
)

// exportSpanTo sends one span to endpoint with the production HTTP client and
// returns what the exporter logged.
func exportSpanTo(t *testing.T, endpoint string) string {
	t.Helper()
	var log bytes.Buffer
	exp := observability.NewOTLPHTTPExporter(observability.OTLPHTTPConfig{
		Endpoint: endpoint, FlushInterval: time.Hour,
		Logger: slog.New(slog.NewTextHandler(&log, nil)),
	})
	sp, _ := observability.StartSpan(context.Background(), "url_test", nil)
	exp.ExportSpan(sp)
	if err := exp.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	return log.String()
}

func TestOTLPSendsTheURLLoginAsBasicAuth(t *testing.T) {
	t.Parallel()
	var user, password string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		user, password, _ = r.BasicAuth()
	}))
	defer srv.Close()
	exportSpanTo(t, "http://anna:exp0rt-pass@"+strings.TrimPrefix(srv.URL, "http://"))
	if user != "anna" || password != "exp0rt-pass" {
		t.Errorf("request as %q:%q, want the login of the URL", user, password)
	}
}

func TestOTLPFailureNamesNoURL(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	for reason, endpoint := range map[string]string{
		"refused":            "http://anna:exp0rt-pass@" + host + "/path-token",
		"invalid URL escape": "http://anna:exp0rt-pass%zz@host/path-token",
	} {
		log := exportSpanTo(t, endpoint)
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

// TestOTLPRedirectIsAFailure pins that a redirect is reported and not followed:
// the page behind it would answer without having got the spans.
func TestOTLPRedirectIsAFailure(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.Handle("/v1/traces", http.RedirectHandler("/page", http.StatusFound))
	mux.HandleFunc("/page", func(http.ResponseWriter, *http.Request) {})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if log := exportSpanTo(t, srv.URL); !strings.Contains(log, "status=302") {
		t.Errorf("the log does not report the redirect: %q", log)
	}
}
