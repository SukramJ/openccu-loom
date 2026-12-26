// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

const sbomJSON = `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"name":"chi"}]}`

// fakeSBOMSource is a build with the given archive; nil means none.
type fakeSBOMSource struct {
	archive []byte
	calls   atomic.Int32
}

func (f *fakeSBOMSource) SBOMArchive() ([]byte, bool) {
	f.calls.Add(1)
	return f.archive, f.archive != nil
}

func gzipSBOM(t *testing.T, doc string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := io.WriteString(zw, doc); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// getSBOM sends one request; header holds name/value pairs.
func getSBOM(h http.Handler, query string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sbom"+query, http.NoBody)
	for i := 0; i < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestSBOM_NegotiatesContentEncoding(t *testing.T) {
	t.Parallel()
	archive := gzipSBOM(t, sbomJSON)
	h := handlers.SBOM(&fakeSBOMSource{archive: archive})

	tests := []struct {
		name   string
		accept []string // one entry per header line
		gzip   bool
	}{
		{"browser", []string{"gzip, deflate, br, zstd"}, true},
		{"case and spacing", []string{"br , GZIP ; Q=0.5"}, true},
		{"second header line", []string{"br", "gzip"}, true},
		{"x-gzip is gzip", []string{"x-gzip"}, true},
		// RFC 9110, 12.5.3: "*" matches every coding not listed explicitly.
		{"wildcard admits gzip", []string{"*"}, true},
		{"wildcard refused", []string{"*;q=0"}, false},
		{"own entry beats wildcard", []string{"gzip;q=0, *"}, false},
		{"own entry beats refused wildcard", []string{"*;q=0, gzip"}, true},
		// RFC 9110, 12.5.3: without the header any coding is acceptable; the
		// plain document is the one every client can read.
		{"absent header", nil, false},
		// RFC 9110, 12.5.3: an empty value asks for no coding.
		{"empty header", []string{""}, false},
		{"gzip refused", []string{"gzip;q=0"}, false},
		{"gzip refused with decimals", []string{"gzip; q=0.000, br"}, false},
		{"identity", []string{"identity"}, false},
		{"other coding", []string{"br"}, false},
		{"malformed weight", []string{"gzip;q=high"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var header []string
			for _, line := range tc.accept {
				header = append(header, "Accept-Encoding", line)
			}
			w := getSBOM(h, "", header...)

			wantBody, wantEncoding := []byte(sbomJSON), ""
			if tc.gzip {
				wantBody, wantEncoding = archive, "gzip"
			}
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", w.Code)
			}
			if got := w.Header().Get("Content-Encoding"); got != wantEncoding {
				t.Errorf("Content-Encoding = %q, want %q", got, wantEncoding)
			}
			if !bytes.Equal(w.Body.Bytes(), wantBody) {
				t.Errorf("body = %q, want %q", w.Body.Bytes(), wantBody)
			}
			if got := w.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := w.Header().Get("Vary"); got != "Accept-Encoding" {
				t.Errorf("Vary = %q, want Accept-Encoding", got)
			}
			if got := w.Header().Get("Cache-Control"); got != "private, no-cache" {
				t.Errorf("Cache-Control = %q, want private, no-cache", got)
			}
		})
	}
}

func TestSBOM_ValidatorIsPerVariantAndPerBuild(t *testing.T) {
	t.Parallel()
	seen := map[string]string{}
	for build, doc := range map[string]string{"old": sbomJSON, "new": sbomJSON + "\n"} {
		h := handlers.SBOM(&fakeSBOMSource{archive: gzipSBOM(t, doc)})
		for _, coding := range []string{"gzip", "identity"} {
			name := build + "/" + coding
			tag := getSBOM(h, "", "Accept-Encoding", coding).Header().Get("ETag")
			if tag == "" {
				t.Fatalf("%s: no ETag", name)
			}
			if other, dup := seen[tag]; dup {
				t.Errorf("%s and %s share the validator %s", name, other, tag)
			}
			seen[tag] = name
		}
	}
}

func TestSBOM_ConditionalRequest(t *testing.T) {
	t.Parallel()
	h := handlers.SBOM(&fakeSBOMSource{archive: gzipSBOM(t, sbomJSON)})
	for coding, other := range map[string]string{"gzip": "identity", "identity": "gzip"} {
		tag := getSBOM(h, "", "Accept-Encoding", coding).Header().Get("ETag")
		otherTag := getSBOM(h, "", "Accept-Encoding", other).Header().Get("ETag")
		tests := []struct {
			name, ifNoneMatch string
			want              int
		}{
			{"same", tag, http.StatusNotModified},
			{"list", `"stale", ` + tag, http.StatusNotModified},
			{"weak", "W/" + tag, http.StatusNotModified},
			{"any", "*", http.StatusNotModified},
			{"stale", `"stale"`, http.StatusOK},
			{"other variant", otherTag, http.StatusOK},
		}
		for _, tc := range tests {
			t.Run(coding+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				w := getSBOM(h, "", "Accept-Encoding", coding, "If-None-Match", tc.ifNoneMatch)
				if w.Code != tc.want {
					t.Fatalf("status = %d, want %d", w.Code, tc.want)
				}
				if w.Code != http.StatusNotModified {
					return
				}
				if w.Body.Len() != 0 {
					t.Errorf("304 carries a body of %d bytes", w.Body.Len())
				}
				// A cache needs both to find the stored variant again.
				if w.Header().Get("ETag") != tag || w.Header().Get("Vary") != "Accept-Encoding" {
					t.Errorf("304 headers = %v, want ETag %s and Vary", w.Header(), tag)
				}
			})
		}
	}
}

func TestSBOM_RangeIsIgnored(t *testing.T) {
	t.Parallel()
	h := handlers.SBOM(&fakeSBOMSource{archive: gzipSBOM(t, sbomJSON)})
	for _, rng := range []string{"bytes=0-3", "bytes=999999-"} {
		w := getSBOM(h, "", "Range", rng)
		if w.Code != http.StatusOK || w.Body.String() != sbomJSON {
			t.Errorf("Range %s: status = %d, body = %q, want 200 with the whole document", rng, w.Code, w.Body)
		}
	}
}

func TestSBOM_DownloadOnlyAddsContentDisposition(t *testing.T) {
	t.Parallel()
	h := handlers.SBOM(&fakeSBOMSource{archive: gzipSBOM(t, sbomJSON)})
	for query, attached := range map[string]bool{
		"":                     false,
		"?download=":           false,
		"?download=1":          true,
		"?download=0":          true,
		"?download=other.json": true,
	} {
		w := getSBOM(h, query)
		if w.Code != http.StatusOK || w.Body.String() != sbomJSON {
			t.Errorf("%q: status = %d, body = %q, want 200 with the document", query, w.Code, w.Body)
		}
		cd := w.Header().Get("Content-Disposition")
		if !attached {
			if cd != "" {
				t.Errorf("%q: Content-Disposition = %q, want none", query, cd)
			}
			continue
		}
		kind, params, err := mime.ParseMediaType(cd)
		if err != nil || kind != "attachment" || params["filename"] != "openccu-loom-sbom.cdx.json" {
			t.Errorf("%q: Content-Disposition = %q (%v), want attachment openccu-loom-sbom.cdx.json", query, cd, err)
		}
	}
}

func decodeSBOMProblem(t *testing.T, w *httptest.ResponseRecorder, status int) problem.Details {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d", w.Code, status)
	}
	if got := w.Header().Get("Content-Type"); got != problem.ContentType {
		t.Errorf("Content-Type = %q, want %q", got, problem.ContentType)
	}
	for _, name := range []string{"ETag", "Content-Encoding", "Content-Disposition"} {
		if got := w.Header().Get(name); got != "" {
			t.Errorf("%s = %q on a problem response, want none", name, got)
		}
	}
	var p problem.Details
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatalf("body is not a problem document: %v", err)
	}
	return p
}

func TestSBOM_BuildWithoutArchiveIsNotFound(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]handlers.SBOMSource{
		"nil source": nil,
		"no archive": &fakeSBOMSource{},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := getSBOM(handlers.SBOM(src), "?download=1", "Accept-Encoding", "gzip")
			p := decodeSBOMProblem(t, w, http.StatusNotFound)
			if p.Title != "No SBOM in this build" || !strings.Contains(p.Detail, "built without `make sbom`") {
				t.Errorf("title = %q, detail = %q", p.Title, p.Detail)
			}
		})
	}
}

func TestSBOM_UnreadableArchiveIsServerError(t *testing.T) {
	t.Parallel()
	good := gzipSBOM(t, sbomJSON)
	badSum := bytes.Clone(good)
	badSum[len(badSum)-8] ^= 0xff // the trailer starts with the checksum
	for name, archive := range map[string][]byte{
		"not gzip":  []byte(sbomJSON),
		"empty":     {},
		"truncated": good[:len(good)/2],
		"checksum":  badSum,
	} {
		for _, coding := range []string{"gzip", "identity"} {
			t.Run(name+"/"+coding, func(t *testing.T) {
				t.Parallel()
				h := handlers.SBOM(&fakeSBOMSource{archive: archive})
				for range 2 { // the outcome is kept, so a repeat must not differ
					w := getSBOM(h, "?download=1", "Accept-Encoding", coding)
					p := decodeSBOMProblem(t, w, http.StatusInternalServerError)
					if p.Title != "SBOM is unreadable" || p.Detail != "" {
						t.Errorf("title = %q, detail = %q, want the static title alone", p.Title, p.Detail)
					}
				}
			})
		}
	}
}

func TestSBOM_ReadsTheArchiveOnceOnFirstRequest(t *testing.T) {
	t.Parallel()
	src := &fakeSBOMSource{archive: gzipSBOM(t, sbomJSON)}
	h := handlers.SBOM(src)
	if got := src.calls.Load(); got != 0 {
		t.Fatalf("archive read %d times before the first request, want 0", got)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			coding := []string{"gzip", "identity"}[i%2]
			if w := getSBOM(h, "", "Accept-Encoding", coding); w.Code != http.StatusOK {
				t.Errorf("%s: status = %d, want 200", coding, w.Code)
			}
		})
	}
	wg.Wait()
	if got := src.calls.Load(); got != 1 {
		t.Errorf("archive read %d times for 8 requests, want 1", got)
	}
}
