// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/httpx"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// ccuImagePath is the CCU web-server directory that serves the 250px
// device artwork.
const ccuImagePath = "/config/img/devices/250"

// iconContentType is what the route answers with, whatever type the CCU names:
// the artwork is PNG, and another type would let the CCU's answer run as a
// page of this daemon.
const iconContentType = "image/png"

// pngSignature begins every PNG file.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// maxIconBytes caps a single icon download so a misbehaving upstream
// cannot exhaust memory. Real device PNGs are a few KB.
const maxIconBytes = 1 << 20 // 1 MiB

// safeIconName guards the upstream path: flat PNG names, optionally a
// coupling subdirectory. Combined with an explicit ".." check this
// prevents path traversal into other CCU web-server directories.
var safeIconName = regexp.MustCompile(`^[\w\-./]+\.png$`)

// deviceIconProxy resolves a device address to its model-icon image.
// The embedded data snapshot is consulted first (see [ccudata.DeviceImage]);
// only a filename the snapshot does not carry is proxied from the CCU
// that owns the device, caching the bytes (icons are effectively static).
type deviceIconProxy struct {
	// locate maps a device address to its icon filename and central name,
	// consulting only the central a bound request names.
	locate   func(ctx context.Context, address string) (filename, centralName string, ok bool)
	resolve  adapter.CentralConfigResolver
	secure   *http.Client
	insecure *http.Client
	// negativeTTL bounds how long a failed fetch is remembered.
	negativeTTL time.Duration

	mu    sync.RWMutex
	cache map[string]cachedIcon // address → bytes (empty data = known-missing)
}

// negativeIconTTL bounds a cached miss. A CCU that is briefly
// unreachable — a reboot, a restarted web server — must not leave its
// devices without artwork until the daemon restarts, while remembering
// the miss for a few minutes still keeps an unreachable CCU from being
// re-dialled on every render of the device list.
const negativeIconTTL = 5 * time.Minute

type cachedIcon struct {
	data []byte
	// expires bounds a negative entry. A successful fetch carries the
	// zero time and never expires — the artwork is static.
	expires time.Time
}

// newDeviceIconProxy wires the proxy against the live central registry.
// resolve looks up a central's connection config against the live
// central-config source (see [adapter.CentralConfigResolver]) so a
// central adopted at runtime is served without a daemon restart.
func newDeviceIconProxy(reg *central.Registry, resolve adapter.CentralConfigResolver) *deviceIconProxy {
	locate := func(ctx context.Context, address string) (string, string, bool) {
		if reg == nil {
			return "", "", false
		}
		// Scoped, not List: the virtual-remote roots and INT000* devices
		// repeat on every CCU, and a request bound to one central must get
		// that central's artwork and fetch it from that CCU.
		for _, unit := range reg.Scoped(ctx) {
			if unit == nil || unit.ModelRegistry == nil {
				continue
			}
			if dev, found := unit.ModelRegistry.Get(address); found && dev != nil {
				return dev.ModelIcon, unit.Name(), true
			}
		}
		return "", "", false
	}
	return newDeviceIconProxyWith(locate, resolve)
}

// newDeviceIconProxyWith is the testable constructor — it takes the
// address→(filename, central) resolver directly instead of a registry.
func newDeviceIconProxyWith(
	locate func(ctx context.Context, address string) (filename, centralName string, ok bool),
	resolve adapter.CentralConfigResolver,
) *deviceIconProxy {
	return &deviceIconProxy{
		locate:      locate,
		resolve:     resolve,
		negativeTTL: negativeIconTTL,
		secure:      httpx.StayOnOrigin(httpx.NewDirectClient(15 * time.Second)),
		insecure: httpx.StayOnOrigin(&http.Client{
			Timeout:   15 * time.Second,
			Transport: insecureIconTransport(),
		}),
		cache: map[string]cachedIcon{},
	}
}

// insecureIconTransport is the daemon's direct transport with certificate
// verification relaxed: a clone of the stdlib default without its proxy, so
// dial and TLS timeouts and HTTP/2 survive. Building a bare &http.Transport{} instead would drop
// all of them, and leaving Transport nil would put this opt-in-insecure
// client on the process-wide default transport shared with every other
// caller. See [httpx.NewDirectTransport].
func insecureIconTransport() *http.Transport {
	t := httpx.NewDirectTransport()
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit per-central opt-in via TLSInsecureSkipVerify
	return t
}

// Icon implements handlers.DeviceIconProxy. A cached hit short-circuits
// the upstream fetch; a cached miss does the same until it expires, so a
// transient CCU outage costs the artwork for minutes, not for the rest
// of the daemon's lifetime.
//
// The route sits behind AuthRequire (the SPA's <img> carries the
// same-origin session cookie; see the router's mount comment), so an
// anonymous caller cannot reach it — but an authenticated one still must
// not grow the cache without bound by requesting random addresses in a
// loop. An unknown address therefore NEVER creates a cache entry: only
// addresses that resolve to a real device are cached, which naturally
// bounds the map to the device fleet.
func (p *deviceIconProxy) Icon(ctx context.Context, address string) (data []byte, contentType string, ok bool) {
	if p == nil || p.locate == nil || address == "" {
		return nil, "", false
	}
	filename, centralName, known := p.locate(ctx, address)
	if !known {
		return nil, "", false
	}
	// Embedded snapshot first. openccu-lite has no WebUI, so the upstream
	// path 404s there for every device; the snapshot is a byte-identical
	// copy of the WebUI's image tree and costs no network round trip. The
	// CCU stays the source for a filename newer than the snapshot — a
	// firmware that ships a device the embedded data predates. An embed
	// hit needs no cache entry: the bytes already live in the binary.
	if data, ok := ccudata.DeviceImage(filename); ok {
		return data, iconContentType, true
	}
	p.mu.RLock()
	// Keyed by central as well: an address that repeats across CCUs has one
	// artwork per CCU, and a bound request must not get another CCU's entry.
	key := centralName + "|" + address
	c, cached := p.cache[key]
	p.mu.RUnlock()
	if cached && (c.expires.IsZero() || time.Now().Before(c.expires)) {
		return c.data, iconContentType, len(c.data) > 0
	}

	data = p.fetch(ctx, filename, centralName)
	entry := cachedIcon{data: data}
	if len(data) == 0 {
		ttl := p.negativeTTL
		if ttl <= 0 {
			ttl = negativeIconTTL
		}
		entry.expires = time.Now().Add(ttl)
	}
	p.mu.Lock()
	p.cache[key] = entry
	p.mu.Unlock()
	return data, iconContentType, len(data) > 0
}

// fetch pulls the icon for an already-resolved device from its CCU.
// Returns nil on any failure so Icon caches the (known-device) miss and
// does not hammer an unreachable CCU on every request.
func (p *deviceIconProxy) fetch(ctx context.Context, filename, centralName string) []byte {
	if filename == "" || strings.Contains(filename, "..") || !safeIconName.MatchString(filename) {
		return nil
	}
	if p.resolve == nil {
		return nil
	}
	cc, ok := p.resolve(ctx, centralName)
	if !ok || cc.Host == "" {
		return nil
	}
	url := ccuImageBaseURL(cc) + ccuImagePath + "/" + filename
	client := p.secure
	if cc.TLS && cc.TLSInsecureSkipVerify {
		client = p.insecure
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil
	}
	// A CCU with authentication enabled protects its web-server paths.
	// Sending the central's credentials mirrors the XML-RPC client
	// (go-hmrpc's xmlrpc.WithBasicAuth) so the icon still
	// resolves when the daemon runs off-box (e.g. as an HA add-on)
	// against such a CCU; a CCU that does not require auth ignores the
	// header.
	if cc.Username != "" {
		req.SetBasicAuth(cc.Username, cc.Password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := httpx.ReadLimited(resp.Body, maxIconBytes)
	if err != nil || !bytes.HasPrefix(body, pngSignature) {
		return nil
	}
	return body
}

// ccuImageBaseURL builds the CCU web-server base URL (scheme://host:port).
// Mirrors the JSON-RPC endpoint scheme (internal/central/adapter
// hub_wiring.go): the hmenum defaults, overridable via JSONRPCPort.
func ccuImageBaseURL(cc config.CentralConfig) string {
	scheme, port := "http", hmenum.DefaultJSONRPCPort
	if cc.TLS {
		scheme, port = "https", hmenum.DefaultJSONRPCTLSPort
	}
	if cc.JSONRPCPort > 0 {
		port = cc.JSONRPCPort
	}
	return fmt.Sprintf("%s://%s:%d", scheme, cc.Host, port)
}
