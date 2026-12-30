// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package devicefirmware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestOutboundRequestsArePinned compares every request to eQ-3's server
// verbatim: method, path, query and each header. docs/privacy.md documents
// exactly this set, so the two change together or this test fails.
func TestOutboundRequestsArePinned(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := make([]string, 0, len(r.Header))
		for name, values := range r.Header {
			headers = append(headers, name+": "+strings.Join(values, ", "))
		}
		slices.Sort(headers)
		got = append(got, r.Method+" "+r.URL.RequestURI()+"\n"+strings.Join(headers, "\n"))
		_, _ = fmt.Fprint(w, `callback([])`)
	}))
	defer srv.Close()
	src := Source{BaseURL: srv.URL}

	if _, err := src.Releases(t.Context(), "3.89.16"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := src.Download(t.Context(), "3.89.16", Release{Type: "HmIP-SAM", Version: "1.4.6"}); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"GET /firmware/api/firmware/search/DEVICE?product=HM-CCU3&version=3.89.16\nAccept-Encoding: gzip\nUser-Agent: openccu-loom",
		"GET /firmware/download?cmd=download&product=HmIP-SAM&serial=0\nAccept-Encoding: gzip\nUser-Agent: openccu-loom",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the requests to eQ-3 changed; docs/privacy.md describes them:\n got %q\nwant %q", got, want)
	}
}
