// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ssdp

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/SukramJ/openccu-loom/internal/httpx"
)

const (
	maxDescriptionBytes = 64 * 1024
	fetchTimeout        = 5 * time.Second
	// scanFetchTimeout ends the fetches of one scan, so responders that do not
	// serve their description cannot hold up the next scan.
	scanFetchTimeout = 30 * time.Second
	// maxConcurrentFetches keeps one slow responder from delaying the others
	// while a scan stays light on a small host.
	maxConcurrentFetches = 4
	// maxEntries is twice what one scan can find, so making room never drops a
	// central that answered in the current scan.
	maxEntries = 2 * maxLocationsPerScan
	// staleAfter drops a CCU that has not answered for this long, so a central
	// taken off the network disappears from the list within a few scans.
	staleAfter = 5 * time.Minute
)

// entryKey identifies a found central by serial and host. Two hosts that report
// the same serial are two entries, so the operator sees both addresses and
// neither replaces the other.
type entryKey struct{ serial, host string }

// Discoverer runs the periodic SSDP scan and holds the set of currently-seen
// central units. It follows the Start/Stop lifecycle of the mDNS advertiser so
// the daemon wires and tears it down the same way. List() is safe for
// concurrent reads from REST handlers while the scan loop writes.
type Discoverer struct {
	interval time.Duration
	logger   *slog.Logger
	http     *http.Client
	// sourceIPs / search are the probe seams. Both default to the real
	// network path; a test replaces them because the scan loop is otherwise
	// only observable against a live LAN segment.
	sourceIPs func() []net.IP
	search    func(ctx context.Context, srcIP net.IP) ([]answer, error)

	mu     sync.RWMutex
	found  map[entryKey]DiscoveredCCU
	cancel context.CancelFunc
	done   chan struct{}
}

// New builds a Discoverer scanning every interval. A nil logger defaults to
// slog.Default(); interval ≤ 0 falls back to 60s.
func New(interval time.Duration, logger *slog.Logger) *Discoverer {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 60 * time.Second
	}
	return &Discoverer{
		interval:  interval,
		logger:    logger,
		http:      newDescriptionClient(),
		sourceIPs: multicastSourceIPs,
		search:    searchFrom,
		found:     make(map[entryKey]DiscoveredCCU),
	}
}

// newDescriptionClient returns the client that fetches device descriptions. It
// connects directly, because the responder is on the local network, and it
// returns a redirect as the response instead of following it: a description is
// served by the responder itself.
func newDescriptionClient() *http.Client {
	transport := httpx.NewTransport()
	transport.Proxy = nil
	return &http.Client{
		Timeout:       fetchTimeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Start launches the scan loop in the background and returns immediately. The
// loop runs until the passed ctx is cancelled or Stop is called.
func (d *Discoverer) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	d.mu.Lock()
	d.cancel = cancel
	d.done = make(chan struct{})
	d.mu.Unlock()
	go d.loop(ctx)
	return nil
}

// Stop cancels the scan loop and waits for it to exit.
func (d *Discoverer) Stop() error {
	d.mu.Lock()
	cancel, done := d.cancel, d.done
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	return nil
}

func (d *Discoverer) loop(ctx context.Context) {
	defer close(d.done)
	d.scan(ctx) // initial scan so the UI has data without waiting a full interval
	t := time.NewTicker(d.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.scan(ctx)
		}
	}
}

// scan runs one full discovery cycle: M-SEARCH on every source interface,
// fetch + parse each responder's device description, refresh the found-set, and
// drop entries that have gone stale.
func (d *Discoverer) scan(ctx context.Context) {
	var set answerSet
	for _, ip := range d.sourceIPs() {
		// One probe blocks for the M-SEARCH read deadline, and a cancelled
		// context does not shorten a deadline that is already set, so without
		// this check shutdown waits out every remaining interface in turn.
		if ctx.Err() != nil {
			break
		}
		answers, err := d.search(ctx, ip)
		if err != nil {
			d.logger.Debug("discovery.ssdp.search_failed",
				slog.String("src", ip.String()), slog.String("err", err.Error()))
			continue
		}
		for _, a := range answers {
			set.add(a)
		}
	}

	now := time.Now()
	fetchCtx, cancel := context.WithTimeout(ctx, scanFetchTimeout)
	defer cancel()
	var fetches errgroup.Group
	fetches.SetLimit(maxConcurrentFetches)
	for _, a := range set.answers {
		if fetchCtx.Err() != nil {
			break
		}
		fetches.Go(func() error {
			if ccu, ok := d.fetch(fetchCtx, a.location); ok {
				ccu.LastSeen = now
				d.store(ccu)
			}
			return nil
		})
	}
	_ = fetches.Wait() // the fetches report no error; a missing description is no entry

	d.mu.Lock()
	for key := range d.found {
		if now.Sub(d.found[key].LastSeen) > staleAfter {
			delete(d.found, key)
		}
	}
	d.mu.Unlock()
}

// store adds or refreshes ccu. A full list makes room by dropping the entry
// that has not answered for the longest time.
func (d *Discoverer) store(ccu DiscoveredCCU) {
	key := entryKey{serial: ccu.Serial, host: ccu.Host}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, known := d.found[key]; !known && len(d.found) >= maxEntries {
		var oldest entryKey
		var oldestSeen time.Time
		for k := range d.found {
			if seen := d.found[k].LastSeen; oldestSeen.IsZero() || seen.Before(oldestSeen) {
				oldest, oldestSeen = k, seen
			}
		}
		delete(d.found, oldest)
	}
	d.found[key] = ccu
}

// fetch GETs a device-description URL and parses it into a DiscoveredCCU.
func (d *Discoverer) fetch(ctx context.Context, loc string) (DiscoveredCCU, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, http.NoBody)
	if err != nil {
		return DiscoveredCCU{}, false
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return DiscoveredCCU{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return DiscoveredCCU{}, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDescriptionBytes))
	if err != nil {
		return DiscoveredCCU{}, false
	}
	return parseDeviceDescription(body, loc)
}

// List returns the currently-seen central units, sorted by name, serial and
// host for a stable display order. Never returns nil.
func (d *Discoverer) List() []DiscoveredCCU {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]DiscoveredCCU, 0, len(d.found))
	for key := range d.found {
		out = append(out, d.found[key])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		if out[i].Serial != out[j].Serial {
			return out[i].Serial < out[j].Serial
		}
		return out[i].Host < out[j].Host
	})
	return out
}
