// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package webhook

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// deliverTo runs the bridge with its production HTTP client against url,
// publishes one event, waits until arrived reports done, and returns
// everything the bridge logged.
func deliverTo(t *testing.T, url string, arrived <-chan struct{}) string {
	t.Helper()
	var log bytes.Buffer
	u := makeCentral(t, "ccuA")
	o := NewOutbound(makeRegistry(t, u), config.NorthWebhook{Enabled: true, URL: url},
		slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		WithBackoff(nil))
	if err := o.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	u.EventBus.Publish(datapointEvent("HmIP-RF", "ABC:1", "STATE", hmtypes.BoolValue(true), hmtypes.NoneValue()))
	deadline := time.After(10 * time.Second)
	for done := false; !done; {
		select {
		case <-arrived:
			done = true
		case <-deadline:
			t.Fatal("no delivery")
		case <-time.After(5 * time.Millisecond):
			done = o.failed.Load() > 0
		}
	}
	if err := o.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	return log.String()
}

func assertNoCredentialIn(t *testing.T, log string) {
	t.Helper()
	for _, secret := range []string{"anna", "h00k-pass", "path-token", "query-token", "next-token"} {
		if strings.Contains(log, secret) {
			t.Errorf("the log shows %q:\n%s", secret, log)
		}
	}
}

// TestOutboundSendsTheURLLoginAsBasicAuth pins that a user name and a
// password in the URL reach the endpoint, and that the log names scheme and
// host only.
func TestOutboundSendsTheURLLoginAsBasicAuth(t *testing.T) {
	t.Parallel()
	arrived := make(chan struct{})
	var user, password, uri string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		user, password, _ = r.BasicAuth()
		uri = r.RequestURI
		close(arrived)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	log := deliverTo(t, "http://anna:h00k-pass@"+host+"/hook/path-token?key=query-token", arrived)
	if user != "anna" || password != "h00k-pass" || uri != "/hook/path-token?key=query-token" {
		t.Errorf("request to %q as %q:%q, want the login and the path of the URL", uri, user, password)
	}
	assertNoCredentialIn(t, log)
	if !strings.Contains(log, "url="+srv.URL+" ") {
		t.Errorf("the start line does not name %s:\n%s", srv.URL, log)
	}
}

// TestOutboundFailureNamesNoURL reads the log of deliveries that fail in the
// HTTP client, whose errors quote the URL.
func TestOutboundFailureNamesNoURL(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedHost := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://anna:h00k-pass@%zz/next-token")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(redirect.Close)

	for name, tc := range map[string]struct{ url, reason string }{
		"connection refused":                         {"http://anna:h00k-pass@" + closedHost + "/path-token?key=query-token", "refused"},
		"redirect to an address that does not parse": {redirect.URL + "/path-token", "failed to parse Location header"},
		"URL that does not parse":                    {"http://anna:h00k-pass%zz@host/path-token", "invalid URL escape"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			log := deliverTo(t, tc.url, nil)
			assertNoCredentialIn(t, log)
			if !strings.Contains(log, "delivery_failed") || !strings.Contains(log, tc.reason) {
				t.Errorf("the log does not say why the delivery failed (%s):\n%s", tc.reason, log)
			}
		})
	}
}
