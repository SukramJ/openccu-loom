// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

func fakeHostPort(t *testing.T, f *litefake.Fake) (host string, port int) {
	t.Helper()
	u, err := url.Parse(f.URL())
	if err != nil {
		t.Fatal(err)
	}
	host, p, _ := net.SplitHostPort(u.Host)
	port, _ = strconv.Atoi(p)
	return host, port
}

// TestLiteProbeNamesTheBoxInterfaces pins that the probe passes on the
// interface names the box gives without a credential, and that a box
// which names none is told apart from one that offers none: absent, not
// an empty list.
func TestLiteProbeNamesTheBoxInterfaces(t *testing.T) {
	t.Parallel()
	f := startTestFake(t, litefake.Options{})
	host, port := fakeHostPort(t, f)
	o := NewLiteOnboarding("loom-test", nil, "en", slog.New(slog.DiscardHandler))

	res, err := o.Probe(context.Background(), hmapi.CentralProbeRequest{Host: host, Port: port})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.Lite == nil || !slices.Equal(res.Lite.Interfaces, []string{"BidCos-RF", "HmIP-RF", "VirtualDevices"}) {
		t.Fatalf("probe = %+v, want the box's three interfaces sorted", res.Lite)
	}

	f.Deviate(litefake.DeviateVersionNoInterfaces, true)
	res, err = o.Probe(context.Background(), hmapi.CentralProbeRequest{Host: host, Port: port})
	if err != nil {
		t.Fatalf("Probe of a box that names no interfaces: %v", err)
	}
	if res.Lite == nil || res.Lite.Interfaces != nil {
		t.Fatalf("probe = %+v, want no interfaces member", res.Lite)
	}
	raw, err := json.Marshal(res.Lite)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "interfaces") {
		t.Errorf("wire form %s carries an interfaces member for a box that named none", raw)
	}
}

// TestLiteProbeIdentifiesABoxBehindAnUnknownCertificate pins the first
// contact over HTTPS: a box whose certificate no CA signed is still
// identified, with the fingerprint it presented to pin, and a pairing
// started with that pin reaches the box while a different pin, or none,
// is refused as bad input.
func TestLiteProbeIdentifiesABoxBehindAnUnknownCertificate(t *testing.T) {
	t.Parallel()
	f := startTestFake(t, litefake.Options{TLS: true})
	host, port := fakeHostPort(t, f)
	fp := occulited.Fingerprint(f.Certificate())
	o := NewLiteOnboarding("loom-test", nil, "en", slog.New(slog.DiscardHandler))
	ctx := context.Background()

	res, err := o.Probe(ctx, hmapi.CentralProbeRequest{Host: host, Port: port, TLS: true})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.SystemType != "openccu-lite" || !res.Ready || res.Lite == nil || !res.Lite.PairingAvailable {
		t.Errorf("probe = %+v, want a ready openccu-lite box offering pairing", res)
	}
	if res.TLSFingerprint != fp {
		t.Errorf("fingerprint = %q, want the presented certificate's %q", res.TLSFingerprint, fp)
	}

	started, err := o.StartPairing(ctx, hmapi.CentralPairingRequest{Host: host, Port: port, TLS: true, TLSFingerprint: res.TLSFingerprint})
	if err != nil {
		t.Fatalf("StartPairing with the probed pin: %v", err)
	}
	if len(started.Code) != 6 {
		t.Errorf("pairing started = %+v, want a six-digit code", started)
	}

	other := "00" + fp[2:]
	if other == fp {
		other = "11" + fp[2:]
	}
	_, err = o.StartPairing(ctx, hmapi.CentralPairingRequest{Host: host, Port: port, TLS: true, TLSFingerprint: other})
	if !errors.Is(err, hmerr.ErrValidation) || !strings.Contains(err.Error(), "other than the pinned one") {
		t.Errorf("StartPairing with a wrong pin: %v, want a validation error naming the pin", err)
	}
	_, err = o.StartPairing(ctx, hmapi.CentralPairingRequest{Host: host, Port: port, TLS: true})
	if !errors.Is(err, hmerr.ErrValidation) || !strings.Contains(err.Error(), "pin its fingerprint") {
		t.Errorf("StartPairing over HTTPS without a pin: %v, want a validation error asking for the pin", err)
	}
}

// TestLiteProbeOverPlainHTTP pins the probe without TLS: the box is
// identified and no fingerprint is reported.
func TestLiteProbeOverPlainHTTP(t *testing.T) {
	t.Parallel()
	h, port := fakeHostPort(t, startTestFake(t, litefake.Options{}))
	o := NewLiteOnboarding("loom-test", nil, "en", slog.New(slog.DiscardHandler))

	res, err := o.Probe(context.Background(), hmapi.CentralProbeRequest{Host: h, Port: port})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.SystemType != "openccu-lite" || !res.Ready || res.TLSFingerprint != "" {
		t.Errorf("probe = %+v, want a ready openccu-lite box without a fingerprint", res)
	}
}

// TestLiteOnboardingRefusesAnAddressThatIsNotAHost pins the host rule on the
// onboarding: the address goes into the request URL, and an unauthenticated
// first-run wizard reaches this code. A host carrying credentials would
// otherwise still reach the named server — "loom@" + host passes
// JoinHostPort unchanged and becomes URL userinfo — so the negative control
// is the plain host, which the same fake answers.
func TestLiteOnboardingRefusesAnAddressThatIsNotAHost(t *testing.T) {
	t.Parallel()
	f := startTestFake(t, litefake.Options{})
	h, port := fakeHostPort(t, f)
	o := NewLiteOnboarding("loom-test", nil, "en", slog.New(slog.DiscardHandler))
	ctx := context.Background()

	for _, host := range []string{"loom@" + h, "http://" + h, h + "/api#", h + "?x="} {
		if _, err := o.Probe(ctx, hmapi.CentralProbeRequest{Host: host, Port: port}); !errors.Is(err, hmerr.ErrValidation) {
			t.Errorf("Probe(host %q) = %v, want a validation error", host, err)
		}
		if _, err := o.StartPairing(ctx, hmapi.CentralPairingRequest{Host: host, Port: port}); !errors.Is(err, hmerr.ErrValidation) {
			t.Errorf("StartPairing(host %q) = %v, want a validation error", host, err)
		}
	}
	for _, p := range []int{-1, 65536} {
		if _, err := o.Probe(ctx, hmapi.CentralProbeRequest{Host: h, Port: p}); !errors.Is(err, hmerr.ErrValidation) {
			t.Errorf("Probe(port %d) = %v, want a validation error", p, err)
		}
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Fatalf("a refused address still reached the server: %d calls, first %+v", len(calls), calls[0])
	}

	if _, err := o.Probe(ctx, hmapi.CentralProbeRequest{Host: h, Port: port}); err != nil {
		t.Fatalf("Probe of the plain host: %v", err)
	}
	if len(f.Calls()) == 0 {
		t.Fatal("the plain host reached no server — the check above measured nothing")
	}
}

// TestLiteBaseURLTakesAnIPv6LiteralInItsURLForm covers the bracketed form
// the host rule accepts ("[::1]"): JoinHostPort brackets on its own.
func TestLiteBaseURLTakesAnIPv6LiteralInItsURLForm(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"::1", "[::1]"} {
		if got := liteBaseURL(host, 8181, false); got != "http://[::1]:8181" {
			t.Errorf("liteBaseURL(%q) = %q", host, got)
		}
	}
}

// TestLitePairingSessionExpiresWithItsToken pins the TTL that bounds how long
// an approved pairing's token stays in the daemon's memory: the session is
// still handed out at exactly liteSessionTTL and is gone, token and all, one
// nanosecond later.
func TestLitePairingSessionExpiresWithItsToken(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		o := NewLiteOnboarding("loom-test", nil, "en", slog.New(slog.DiscardHandler))
		o.mu.Lock()
		o.sessions["s1"] = &liteSession{fingerprint: "fp", created: time.Now(), state: "approved", token: "olt_token"}
		o.mu.Unlock()

		time.Sleep(liteSessionTTL)
		if token, _, err := o.PairingToken("s1"); err != nil || token != "olt_token" {
			t.Fatalf("PairingToken at exactly the TTL = %q, %v; want the token", token, err)
		}

		time.Sleep(time.Nanosecond)
		if _, _, err := o.PairingToken("s1"); !errors.Is(err, hmerr.ErrPairingNotFound) {
			t.Fatalf("PairingToken past the TTL: %v, want ErrPairingNotFound", err)
		}
		o.mu.Lock()
		left := len(o.sessions)
		o.mu.Unlock()
		if left != 0 {
			t.Fatalf("sessions after the TTL = %d, want 0 — the token must not outlive its session", left)
		}
	})
}

// TestPairingStatusRepeatsNothingOfTheAnswer pins that a failed poll says no
// more than that: whoever may ask for the status could otherwise read what
// any address the daemon reaches answers.
func TestPairingStatusRepeatsNothingOfTheAnswer(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"inside words", `{"error":{"code":"inside","message":"inside words"}}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		client, err := occulited.New(occulited.Config{BaseURL: srv.URL, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		o := NewLiteOnboarding("loom-test", nil, "en", slog.New(slog.DiscardHandler))
		o.sessions["s1"] = &liteSession{client: client, pairing: &occulited.Pairing{ID: "p"}, created: time.Now(), state: "pending"}
		got, err := o.PairingStatus(t.Context(), "s1", 0)
		if err != nil || got.State != "error" || got.Error == "" || strings.Contains(got.Error, "inside") {
			t.Errorf("%s: %+v, %v", body, got, err)
		}
	}
}
