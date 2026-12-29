// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package devicefirmware

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestSourceReadsTheServer(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/firmware/api/firmware/search/DEVICE", func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("product") != "HM-CCU3" || q.Get("version") != "3.89.16.20261223" {
			t.Errorf("index query = %v", q)
		}
		// The start and one row of the server's answer, with an entry no
		// version can be read from.
		_, _ = io.WriteString(w, `homematic.com.setDeviceFirmwareVersions([{"type":"HmIP-SMI55","version":"1.2.4"},{"type":"X","version":"n/a"}]);`)
	})
	// The server redirects the call to the path with a slash.
	mux.HandleFunc("/firmware/download", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/firmware/download/?"+r.URL.RawQuery, http.StatusMovedPermanently)
	})
	mux.HandleFunc("/firmware/download/", func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); q.Get("product") {
		case "HmIP-SMI55":
			if q.Get("cmd") != "download" || q.Get("serial") != "0" {
				t.Errorf("download query = %v", q)
			}
			w.Header().Set("Content-Disposition", "attachment; filename=HmIP_SMI55.tgz")
			_, _ = io.WriteString(w, "DATA")
		case "elsewhere":
			http.Redirect(w, r, "http://127.0.0.1:1/x", http.StatusFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s := Source{BaseURL: srv.URL}
	ctx := context.Background()

	got, err := s.Releases(ctx, "3.89.16.20261223")
	if err != nil || !slices.Equal(got, []Release{{Type: "HmIP-SMI55", Version: "1.2.4"}}) {
		t.Fatalf("Releases = %v, %v", got, err)
	}
	name, data, err := s.Download(ctx, "3.89.16", got[0])
	if err != nil || name != "HmIP_SMI55.tgz" || string(data) != "DATA" {
		t.Errorf("Download = %q %q %v", name, data, err)
	}
	for _, typ := range []string{"HmIP-NOSUCH", "elsewhere"} {
		if _, _, err := s.Download(ctx, "3.89.16", Release{Type: typ}); !errors.Is(err, ErrSourceUnavailable) {
			t.Errorf("Download of %s = %v, want ErrSourceUnavailable", typ, err)
		}
	}
	for _, body := range []string{"<html></html>", "f({);", ""} {
		if _, err := parseReleases([]byte(body)); !errors.Is(err, ErrSourceUnavailable) {
			t.Errorf("parseReleases(%q) = %v, want ErrSourceUnavailable", body, err)
		}
	}
}

func TestOffersNamesWhatIsNewerForADevice(t *testing.T) {
	t.Parallel()
	releases := []Release{
		{"HmIP-FSM", "1.22.8"},
		{"HmIP-STHD_L9D", "1.2.8"},
		{"HmIP-HAP", "3.0.18"},
		{"HmIP-HAP-JS1", "3.0.18"},
		{"HM-LC-Sw1-Pl-DN-R1", "2.6.0"},
		{"HM-LC-Dim1TPBU-FM", "2.9.1"},
		{"HM-LC-Dim1TPBU-FM", "2.9.2"},
		{"HmIP-PSM", "2.6.2"},
	}
	installed := []Installation{
		{"HmIP-FSM", "1.22.0"},
		{"HMIP-FSM", "1.20.4"}, // the same type, spelled as some devices report it
		{"HmIP-FSM", "1.22.8"}, // up to date
		{"HmIP-STHD L9D", "1.0.0"},
		{"HmIP-HAP-B1", "2.0.0"}, // takes the HmIP-HAP's firmware
		{"HmIP-HAP JS1", "2.0.0"},
		{"HM-LC-Sw1-Pl-DN-R1", "2.6"}, // two parts: up to date
		{"HM-LC-Dim1TPBU-FM", "2.8"},
		{"HmIP-PSM", "2.24.0"}, // newer than published
		{"HmIP-UNKNOWN", "1.0.0"},
		{"HmIP-PSM", ""},
	}
	stored := []File{{Name: "HMIP-HAP", Version: "3.0.18"}, {Name: "HmIP-FSM", Version: "1.22.0"}}
	want := []Offer{
		{Release{"HM-LC-Dim1TPBU-FM", "2.9.2"}, "2.8", 1, false},
		{Release{"HmIP-FSM", "1.22.8"}, "1.20.4", 2, false},
		{Release{"HmIP-HAP", "3.0.18"}, "2.0.0", 1, true},
		{Release{"HmIP-HAP-JS1", "3.0.18"}, "2.0.0", 1, false},
		{Release{"HmIP-STHD_L9D", "1.2.8"}, "1.0.0", 1, false},
	}
	if got := Offers(releases, installed, stored); !slices.Equal(got, want) {
		t.Errorf("Offers =\n%+v\nwant\n%+v", got, want)
	}
}

func TestSafeFilename(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"HmIP_STHD_update_3_2_0_260422.tgz": "HmIP_STHD_update_3_2_0_260422.tgz",
		`C:\fw\a b.tgz`:                     "a_b.tgz",
		"../../etc/x.tgz":                   "x.tgz",
		"..":                                "firmware.tgz",
		"":                                  "firmware.tgz",
		"gerät.tgz":                         "ger_t.tgz",
	} {
		if got := SafeFilename(in); got != want {
			t.Errorf("SafeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}
