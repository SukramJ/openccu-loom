// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
)

// heldSearcher reports each scan it is asked for on started and holds it
// until release delivers or the scan's context ends.
type heldSearcher struct {
	started chan string
	release chan struct{}
	ended   chan error
}

func newHeldSearcher() *heldSearcher {
	return &heldSearcher{started: make(chan string, 8), release: make(chan struct{}), ended: make(chan error, 8)}
}

func (s *heldSearcher) SearchWiredDevices(ctx context.Context, centralName, _ string) (int, error) {
	s.started <- centralName
	var err error
	select {
	case <-s.release:
	case <-ctx.Done():
		err = ctx.Err()
	}
	s.ended <- err
	return 1, err
}

// recv receives from ch or fails after a deadline.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// awaitIdleBus waits until the runner has no scan on the bus.
func awaitIdleBus(t *testing.T, r *DeviceSearchRunner, centralName, iface string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		_, busy := r.running[deviceSearchKey{centralName, iface}]
		r.mu.Unlock()
		if !busy {
			return
		}
	}
	t.Fatal("the scan never left the running set")
}

// TestDeviceSearchRunnerRunsOneScanPerBus pins what a press may do: it
// returns while the scan runs, a second one during it starts nothing, another
// central's bus is not affected, and a press after the scan starts a new one.
func TestDeviceSearchRunnerRunsOneScanPerBus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newHeldSearcher()
		r := NewDeviceSearchRunner(t.Context(), s, slog.New(slog.DiscardHandler))
		press := func(centralName string) {
			t.Helper()
			// The command's own context ends as soon as its handler returns; the
			// scan must not end with it.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err := r.StartDeviceSearch(ctx, centralName, "BidCos-Wired"); err != nil {
				t.Fatalf("StartDeviceSearch(%s): %v", centralName, err)
			}
		}
		press("ccu-01")
		recv(t, s.started, "the first scan")
		press("ccu-01")
		synctest.Wait()
		if n := len(s.started); n != 0 {
			t.Fatalf("%d more scans started while one was running on that bus, want none", n)
		}
		press("ccu-02")
		if got := recv(t, s.started, "the other central's scan"); got != "ccu-02" {
			t.Fatalf("a second scan started on %s while one was running there", got)
		}
		close(s.release)
		for range 2 {
			if err := recv(t, s.ended, "the end of a scan"); err != nil {
				t.Fatalf("the scan ended with its command: %v", err)
			}
		}
		awaitIdleBus(t, r, "ccu-01", "BidCos-Wired")
		press("ccu-01")
		recv(t, s.started, "a scan after the first one ended")
	})
}

// TestDeviceSearchRunnerEndsWithTheDaemon pins that a scan does not outlive
// the lifecycle context.
func TestDeviceSearchRunnerEndsWithTheDaemon(t *testing.T) {
	t.Parallel()
	s := newHeldSearcher()
	lifecycle, stop := context.WithCancel(t.Context())
	r := NewDeviceSearchRunner(lifecycle, s, slog.New(slog.DiscardHandler))
	if err := r.StartDeviceSearch(t.Context(), "ccu-01", "BidCos-Wired"); err != nil {
		t.Fatalf("StartDeviceSearch: %v", err)
	}
	recv(t, s.started, "the scan")
	stop()
	if err := recv(t, s.ended, "the end of the scan"); !errors.Is(err, context.Canceled) {
		t.Fatalf("scan ended with %v, want context.Canceled", err)
	}
}

// TestDeviceSearchRunnerRefusesAnInterfaceWithoutABus pins that the caller
// hears about an interface that cannot be searched.
func TestDeviceSearchRunnerRefusesAnInterfaceWithoutABus(t *testing.T) {
	t.Parallel()
	s := newHeldSearcher()
	r := NewDeviceSearchRunner(t.Context(), s, slog.New(slog.DiscardHandler))
	if err := r.StartDeviceSearch(t.Context(), "ccu-01", "HmIP-RF"); !errors.Is(err, backends.ErrUnsupported) {
		t.Fatalf("err = %v, want backends.ErrUnsupported", err)
	}
	if len(s.started) != 0 {
		t.Fatal("a scan started on an interface without a bus")
	}
}
