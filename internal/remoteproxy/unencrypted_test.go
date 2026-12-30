// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package remoteproxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestAnUnencryptedInstanceNeedsAllowHTTP pins that nothing reaches an http://
// instance without the option, neither a page nor a probe nor a pairing, and
// that every one of them says what to do.
func TestAnUnencryptedInstanceNeedsAllowHTTP(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		var calls atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			_, _ = w.Write([]byte(`{"status":"healthy"}`))
		}))
		t.Cleanup(upstream.Close)
		srv := boxTServer(t, Options{Instances: []Instance{{Name: "alpha", URL: upstream.URL, AllowHTTP: allowed}}})
		h := srv.Handler()

		page := httptest.NewRecorder()
		h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
		probe := srv.poller.probe(t.Context(), srv.instances[0])
		_, view := boxTPairCall(t, h, http.MethodPost, "/-/pair/alpha", nil)
		if allowed {
			if page.Code != http.StatusOK || probe.Status != "healthy" || view.Error == statusUnencrypted || calls.Load() < 3 {
				t.Errorf("allowed: page %d, probe %q, pairing %+v, %d calls", page.Code, probe.Status, view, calls.Load())
			}
			continue
		}
		if page.Code != http.StatusBadGateway || !strings.Contains(page.Body.String(), "allow_http") {
			t.Errorf("page = %d %s", page.Code, page.Body.String())
		}
		if probe.Status != statusUnencrypted || view.Error != statusUnencrypted || calls.Load() != 0 {
			t.Errorf("probe %q, pairing %+v, %d calls", probe.Status, view, calls.Load())
		}
	}
	for _, loc := range []locale{localeEN, localeDE} {
		if !strings.Contains(loc.statusLabels[statusUnencrypted], "allow_http") || !strings.Contains(loc.pairErrors[statusUnencrypted], "allow_http") {
			t.Errorf("%s does not say what to do", loc.Lang)
		}
	}
}

// TestProbesFollowNoRedirect pins that the token of an instance does not go
// where its answer points.
func TestProbesFollowNoRedirect(t *testing.T) {
	var elsewhere atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			elsewhere.Add(1)
			_, _ = w.Write([]byte(`{"status":"healthy"}`))
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(upstream.Close)
	ip := pollTNewInstanceProxy(t, "alpha", upstream.URL, "tok")
	st := newPoller([]*instanceProxy{ip}, pollTLogger()).probe(t.Context(), ip)
	if st.Status != statusUnreachable || elsewhere.Load() != 0 {
		t.Errorf("status = %q, %d requests to the other address", st.Status, elsewhere.Load())
	}
	if resp, err := boxPairingClient(nil).Get(upstream.URL + "/x"); err != nil || resp.StatusCode != http.StatusFound || resp.Body.Close() != nil {
		t.Errorf("pairing call: %v, %v", resp, err)
	}
}

// TestAWithdrawnPairingLeavesNoToken pins the two ways an answer comes too
// late: the approval of a pairing that was withdrawn, and the refusal of a
// token that a new pairing has replaced.
func TestAWithdrawnPairingLeavesNoToken(t *testing.T) {
	ip := pollTNewInstanceProxy(t, "alpha", "http://127.0.0.1:1", "")
	withdrawn, current := &pairSession{state: boxPairPending}, &pairSession{state: boxPairPending}
	ip.session = current
	if stored, err := ip.setPaired(withdrawn, pairedCredential{Token: "old"}); stored || err != nil || ip.authToken() != "" {
		t.Errorf("withdrawn: stored = %t, %v, token %q", stored, err, ip.authToken())
	}
	if _, ok := ip.store.get("alpha"); ok {
		t.Error("the token of the withdrawn pairing is stored")
	}
	if stored, err := ip.setPaired(current, pairedCredential{Token: "new"}); !stored || err != nil {
		t.Fatalf("current: stored = %t, %v", stored, err)
	}
	ip.forgetPairedToken("old", "refused")
	if ip.authToken() != "new" {
		t.Error("the refusal of the old token dropped the new one")
	}
	ip.forgetPairedToken("new", "refused")
	if ip.authToken() != "" {
		t.Error("a refused token stays")
	}
}
