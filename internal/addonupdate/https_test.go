// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package addonupdate

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTheUpdaterSpeaksHTTPSOnly pins that neither an address in the release
// data nor a redirect moves a download to an unencrypted connection.
func TestTheUpdaterSpeaksHTTPSOnly(t *testing.T) {
	t.Parallel()
	asked := 0
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusFound))
	defer secure.Close()

	for name, client := range map[string]*http.Client{
		"downloader": (&Downloader{}).httpClient(), "checker": (&Checker{}).httpClient(),
	} {
		guard, ok := client.Transport.(httpsOnly)
		if !ok {
			t.Fatalf("%s: transport is %T, want the https guard", name, client.Transport)
		}
		if _, isTransport := guard.next.(*http.Transport); !isTransport || guard.next == http.DefaultTransport {
			t.Errorf("%s: the guard does not sit on a transport of its own", name)
		}
	}
	direct := &Downloader{HTTPClient: newHTTPSClient(downloadTimeout)}
	redirected := &Downloader{HTTPClient: &http.Client{Transport: httpsOnly{next: secure.Client().Transport}}}
	for name, err := range map[string]error{
		"address":  direct.download(t.Context(), plain.URL, io.Discard, 1),
		"redirect": redirected.download(t.Context(), secure.URL, io.Discard, 1),
	} {
		if !errors.Is(err, ErrNotHTTPS) {
			t.Errorf("%s: err=%v, want ErrNotHTTPS", name, err)
		}
	}
	if asked != 0 {
		t.Errorf("%d unencrypted requests", asked)
	}
}

// TestTheChecksumFileIsBounded pins that the file read into memory may be as
// large as a checksum file, not as an archive.
func TestTheChecksumFileIsBounded(t *testing.T) {
	t.Parallel()
	line := strings.Repeat("a", 64) + "  asset\n"
	for size, tooLarge := range map[int]bool{maxChecksumBytes: false, maxChecksumBytes + 1: true} {
		body := line + strings.Repeat("\n", size-len(line))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
		d := &Downloader{HTTPClient: srv.Client()}
		_, err := d.fetchChecksum(t.Context(), ReleaseInfo{
			Asset: ReleaseAsset{Name: "asset"}, ChecksumsAsset: ReleaseAsset{DownloadURL: srv.URL},
		})
		srv.Close()
		if errors.Is(err, ErrDownloadTooLarge) != tooLarge || !tooLarge && err != nil {
			t.Errorf("%d bytes: err=%v, want too large = %v", size, err, tooLarge)
		}
	}
}
