// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// sbomFilename is the name a browser saves the document under.
const sbomFilename = "openccu-loom-sbom.cdx.json"

// errNoSBOM marks a build without an archive, which is a documented state
// rather than a failure.
var errNoSBOM = errors.New("no SBOM archive in this build")

// SBOMSource hands out the software bill of materials of this build.
type SBOMSource interface {
	// SBOMArchive returns the gzip-compressed CycloneDX JSON document and
	// whether the build carries one. The bytes must not change afterwards:
	// the handler asks once and serves what it got.
	SBOMArchive() ([]byte, bool)
}

// sbomDocument is an archive that is known to decompress.
type sbomDocument struct {
	gzipped []byte
	// digest identifies the archive. The plain document follows from the
	// archive, so one digest is enough to validate both variants.
	digest string
	// plain decompresses on the first call and keeps the result. Browsers
	// take the gzip variant, so most daemons never hold the plain one; where
	// a client does ask for it, keeping it is cheaper than decompressing
	// again on each of its requests, conditional ones included.
	plain func() ([]byte, error)
}

// loadSBOM fetches the archive and reads it through once, so that a damaged
// one is reported as an error instead of reaching a client as a 200 that its
// decoder rejects.
func loadSBOM(src SBOMSource) (*sbomDocument, error) {
	if src == nil {
		return nil, errNoSBOM
	}
	archive, ok := src.SBOMArchive()
	if !ok {
		return nil, errNoSBOM
	}
	if err := gunzipTo(io.Discard, archive); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(archive)
	return &sbomDocument{
		gzipped: archive,
		digest:  hex.EncodeToString(sum[:]),
		plain: sync.OnceValues(func() ([]byte, error) {
			var buf bytes.Buffer
			err := gunzipTo(&buf, archive)
			return buf.Bytes(), err
		}),
	}, nil
}

// gunzipTo writes the decompressed archive to w. It reads to the end, which
// is where gzip keeps the checksum.
func gunzipTo(w io.Writer, archive []byte) error {
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("open SBOM archive: %w", err)
	}
	//nolint:gosec // G110: the archive is part of the binary, not input.
	if _, err := io.Copy(w, zr); err != nil {
		return fmt.Errorf("decompress SBOM archive: %w", err)
	}
	return nil
}

// SBOM serves the CycloneDX document of this build (GET /api/v1/sbom),
// gzip-compressed as stored or plain, depending on Accept-Encoding. Any
// non-empty `download` query value makes a browser save it as a file.
func SBOM(src SBOMSource) http.HandlerFunc {
	load := sync.OnceValues(func() (*sbomDocument, error) { return loadSBOM(src) })
	return func(w http.ResponseWriter, r *http.Request) {
		doc, err := load()
		if errors.Is(err, errNoSBOM) {
			problem.Write(w, http.StatusNotFound, problem.New(problem.TypeNotFound, r,
				"No SBOM in this build", "This binary was built without `make sbom`."))
			return
		}
		var body []byte
		zipped := acceptsGzip(r.Header)
		if err == nil {
			if zipped {
				body = doc.gzipped
			} else {
				body, err = doc.plain()
			}
		}
		if err != nil {
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "SBOM is unreadable", err)
			return
		}

		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("Vary", "Accept-Encoding")
		// The URL outlives the build, so a stored copy has to be revalidated
		// or the Licenses page would show the previous release after an
		// update. Private, because the route sits behind authentication.
		h.Set("Cache-Control", "private, no-cache")
		// The variants differ byte for byte, so a strong validator must not
		// be shared between them.
		if zipped {
			h.Set("Content-Encoding", "gzip")
			h.Set("ETag", `"`+doc.digest+`-gzip"`)
		} else {
			h.Set("ETag", `"`+doc.digest+`"`)
		}
		if r.URL.Query().Get("download") != "" {
			h.Set("Content-Disposition", ContentDispositionAttachment(sbomFilename))
		}

		// A server may ignore Range. ServeContent would answer an
		// unsatisfiable one with a text/plain error, and the contract knows
		// neither that nor partial content.
		r = r.Clone(r.Context())
		r.Header.Del("Range")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	}
}

// acceptsGzip reports whether the request accepts a gzip-coded response
// (RFC 9110, section 12.5.3). `*` stands for every coding the header does
// not name, so it admits gzip unless gzip has an entry of its own. Without
// the header any coding is acceptable, the plain document included; that one
// is chosen, because a client that does not mention codings may not decode
// them.
func acceptsGzip(h http.Header) bool {
	wildcard := false
	for entry := range strings.SplitSeq(strings.Join(h.Values("Accept-Encoding"), ","), ",") {
		coding, params, _ := strings.Cut(entry, ";")
		switch strings.ToLower(strings.TrimSpace(coding)) {
		case "gzip", "x-gzip": // Equivalent by RFC 9110, section 8.4.1.3.
			return positiveWeight(params)
		case "*":
			wildcard = positiveWeight(params)
		}
	}
	return wildcard
}

// positiveWeight reports whether the parameter of an Accept-Encoding entry
// leaves the coding acceptable: no weight means 1. A malformed weight counts
// as a refusal, since every client can read the plain document.
func positiveWeight(params string) bool {
	params = strings.TrimSpace(params)
	if params == "" {
		return true
	}
	name, value, _ := strings.Cut(params, "=")
	if !strings.EqualFold(strings.TrimSpace(name), "q") {
		return false
	}
	q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return err == nil && q > 0
}
