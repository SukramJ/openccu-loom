// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package devicefirmware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/httpx"
)

// eQ-3 publishes the device firmware files on the server the CCU's WebUI asks
// for them (../OpenCCU-Base/www/webui/webui.js:26523-26527 and :31682-31692).
// A CCU before version 3 uses another host name.
const (
	sourceBaseURL     = "https://ccu3-update.homematic.com"
	sourceBaseURLCCU2 = "https://update.homematic.com"

	sourceIndexTimeout    = 20 * time.Second
	sourceDownloadTimeout = 2 * time.Minute
	maxIndexBytes         = 1 << 20
)

// ErrSourceUnavailable reports that eQ-3's server did not answer or answered
// something this package cannot read.
var ErrSourceUnavailable = errors.New("the eQ-3 firmware server is not available")

// Release is the current firmware eQ-3 publishes for one device type.
type Release struct {
	// Type is the device type in the server's spelling, which a download
	// names.
	Type    string
	Version string
}

// Offer is a published firmware that is newer than what devices of the
// central run.
type Offer struct {
	Release
	// Installed is the oldest firmware among those devices, and Devices
	// their number.
	Installed string
	Devices   int
	// Stored reports that the CCU already stores this version.
	Stored bool
}

// Installation is the firmware one device runs.
type Installation struct {
	Type    string
	Version string
}

// Source reads eQ-3's firmware server. The server learns the CCU's version
// and the device type of a download; the WebUI's `serial=0` stands for the
// serial number.
type Source struct {
	// BaseURL overrides the server; empty selects it by the CCU's version.
	BaseURL string
}

var sourceClient = sync.OnceValue(func() *http.Client {
	c := httpx.NewClient(sourceDownloadTimeout)
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if first := via[0].URL; req.URL.Scheme != first.Scheme || req.URL.Host != first.Host {
			return fmt.Errorf("redirected to %s", req.URL.Host)
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return c
})

// Releases returns what eQ-3 publishes for a CCU of the given version. The
// server leaves out what needs a newer CCU.
func (s Source) Releases(ctx context.Context, systemVersion string) ([]Release, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceIndexTimeout)
	defer cancel()
	major, _, _ := strings.Cut(systemVersion, ".")
	raw, _, err := s.get(ctx, systemVersion, "/firmware/api/firmware/search/DEVICE",
		url.Values{"product": {"HM-CCU" + major}, "version": {systemVersion}}, maxIndexBytes)
	if err != nil {
		return nil, err
	}
	return parseReleases(raw)
}

// Download fetches the firmware file of a release.
func (s Source) Download(ctx context.Context, systemVersion string, r Release) (filename string, data []byte, err error) {
	// One byte more than allowed, so [Inspect] sees that it is too large.
	data, header, err := s.get(ctx, systemVersion, "/firmware/download",
		url.Values{"cmd": {"download"}, "serial": {"0"}, "product": {r.Type}}, MaxBytes+1)
	if err != nil {
		return "", nil, err
	}
	if _, params, err := mime.ParseMediaType(header.Get("Content-Disposition")); err == nil {
		filename = params["filename"]
	}
	return SafeFilename(filename), data, nil
}

func (s Source) get(ctx context.Context, systemVersion, route string, query url.Values, limit int64) ([]byte, http.Header, error) {
	base := s.BaseURL
	if base == "" {
		base = sourceBaseURL
		if OlderVersion(systemVersion, "3") {
			base = sourceBaseURLCCU2
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+route+"?"+query.Encode(), http.NoBody)
	if err != nil {
		return nil, nil, fmt.Errorf("device firmware source: %w", err)
	}
	req.Header.Set("User-Agent", "openccu-loom")
	resp, err := sourceClient().Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrSourceUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("%w: HTTP %d", ErrSourceUnavailable, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrSourceUnavailable, err)
	}
	return raw, resp.Header, nil
}

// parseReleases reads the index, a script that hands one JSON array to a
// function of the WebUI.
func parseReleases(raw []byte) ([]Release, error) {
	from, to := bytes.IndexByte(raw, '('), bytes.LastIndexByte(raw, ')')
	if from < 0 || to < from {
		return nil, fmt.Errorf("%w: the index is not the expected script", ErrSourceUnavailable)
	}
	var rows []struct {
		Type    string `json:"type"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw[from+1:to], &rows); err != nil {
		return nil, fmt.Errorf("%w: index: %w", ErrSourceUnavailable, err)
	}
	out := make([]Release, 0, len(rows))
	for _, r := range rows {
		if _, ok := versionParts(r.Version); ok && r.Type != "" {
			out = append(out, Release(r))
		}
	}
	return out, nil
}

// Offers returns, by device type, the releases that are newer than the
// firmware of at least one device. Unlike the WebUI, which offers every
// version that differs, it leaves out an older one.
func Offers(releases []Release, installed []Installation, stored []File) []Offer {
	byType := make(map[string]Release, len(releases))
	for _, r := range releases {
		// The index names some types twice; the newer version counts.
		if have, ok := byType[typeKey(r.Type)]; !ok || OlderVersion(have.Version, r.Version) {
			byType[typeKey(r.Type)] = r
		}
	}
	offers := map[string]*Offer{}
	for _, d := range installed {
		key := typeKey(d.Type)
		r, ok := byType[key]
		if !ok && key == "hmip-hap-b1" {
			// The HmIP-HAP-B1 takes the HmIP-HAP's firmware (webui.js:26729).
			r, ok = byType["hmip-hap"]
		}
		if !ok || !runsOlder(d.Version, r.Version) {
			continue
		}
		o := offers[r.Type]
		if o == nil {
			o = &Offer{Release: r, Installed: d.Version, Stored: slices.ContainsFunc(stored, func(f File) bool {
				return typeKey(f.Name) == typeKey(r.Type) && f.Version == r.Version
			})}
			offers[r.Type] = o
		}
		o.Devices++
		if OlderVersion(d.Version, o.Installed) {
			o.Installed = d.Version
		}
	}
	out := make([]Offer, 0, len(offers))
	for _, o := range offers {
		out = append(out, *o)
	}
	slices.SortFunc(out, func(a, b Offer) int { return strings.Compare(a.Type, b.Type) })
	return out
}

// typeKey is the form in which device types are compared. The sources spell
// them differently: upper and lower case, and a space or an underscore before
// the last part (webui.js:26722-26727).
func typeKey(t string) string {
	key := strings.ToLower(strings.TrimSpace(t))
	if i := strings.LastIndexByte(key, '_'); i >= 0 {
		key = key[:i] + " " + key[i+1:]
	}
	if key == "hmip-hap-js1" {
		return "hmip-hap js1"
	}
	return key
}

// runsOlder reports whether a device that runs have can get want. A device
// that reports two parts, as BidCos devices do, is compared on those
// (webui.js:26767-26772).
func runsOlder(have, want string) bool {
	if strings.Count(have, ".") == 1 {
		if parts := strings.SplitN(want, ".", 3); len(parts) == 3 {
			want = parts[0] + "." + parts[1]
		}
	}
	return OlderVersion(have, want)
}

// OlderVersion reports whether the dotted version have is older than want. A
// version with a part that is not a number is not compared.
func OlderVersion(have, want string) bool {
	h, okH := versionParts(have)
	w, okW := versionParts(want)
	if !okH || !okW {
		return false
	}
	for i, n := range w {
		switch {
		case i >= len(h):
			if n > 0 {
				return true
			}
		case h[i] != n:
			return h[i] < n
		}
	}
	return false
}

func versionParts(v string) ([]int, bool) {
	fields := strings.Split(v, ".")
	out := make([]int, len(fields))
	for i, p := range fields {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// SafeFilename reduces a file name from outside to characters that are safe
// in the form the CCU receives and in a file name on it.
func SafeFilename(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(c rune) rune {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '.', c == '_', c == '-':
			return c
		}
		return '_'
	}, name)
	if name = strings.TrimLeft(name, "."); name == "" {
		return "firmware.tgz"
	}
	return name
}
