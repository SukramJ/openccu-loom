// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// wiredDeviceSearcher is the search the runner drives;
// [DeviceAdminDomain] implements it.
type wiredDeviceSearcher interface {
	SearchWiredDevices(ctx context.Context, centralName, interfaceID string) (int, error)
}

// DeviceSearchRunner starts wired-bus scans in the background for callers
// that must not wait for one: the MQTT command plane runs its commands on a
// few workers, and a scan that held one would delay the commands queued
// behind it. It implements [mqtt.DeviceSearchSink].
//
// One scan runs per central and interface; a start during it does nothing.
// Each scan owns one goroutine that ends with the scan or with the lifecycle
// context, whichever comes first.
type DeviceSearchRunner struct {
	lifecycle context.Context //nolint:containedctx // the daemon lifetime every background scan is bound to
	searcher  wiredDeviceSearcher
	logger    *slog.Logger

	mu      sync.Mutex
	running map[deviceSearchKey]struct{}
}

// deviceSearchKey names one bus.
type deviceSearchKey struct{ central, iface string }

// NewDeviceSearchRunner builds the runner. lifecycle bounds every scan it
// starts and has to outlive the calls to it: pass the daemon's context, not a
// request's.
func NewDeviceSearchRunner(lifecycle context.Context, searcher wiredDeviceSearcher, logger *slog.Logger) *DeviceSearchRunner {
	if logger == nil {
		logger = slog.Default()
	}
	return &DeviceSearchRunner{
		lifecycle: lifecycle, searcher: searcher, logger: logger, running: map[deviceSearchKey]struct{}{},
	}
}

// StartDeviceSearch implements [mqtt.DeviceSearchSink]. It returns once the
// scan has started, or at once when one already runs on that bus. What the
// scan finds joins the inbox; the count and a failure are logged. The error
// is for an interface that has no bus to search.
//
// The scan keeps ctx's values but not its end: ctx belongs to the command
// that started it.
func (r *DeviceSearchRunner) StartDeviceSearch(ctx context.Context, centralName, interfaceID string) error {
	if !hmenum.Interface(interfaceID).SupportsDeviceSearch() {
		return fmt.Errorf("search devices: interface %s: %w", interfaceID, backends.ErrUnsupported)
	}
	attrs := []any{slog.String("central", centralName), slog.String("interface", interfaceID)}
	key := deviceSearchKey{centralName, interfaceID}
	r.mu.Lock()
	_, busy := r.running[key]
	if !busy {
		r.running[key] = struct{}{}
	}
	r.mu.Unlock()
	if busy {
		r.logger.Debug("device_search.already_running", attrs...)
		return nil
	}

	scan, cancel := context.WithCancel(context.WithoutCancel(ctx))
	unbind := context.AfterFunc(r.lifecycle, cancel) //nolint:contextcheck // the daemon lifetime ends the scan, the command does not
	go func() {
		defer func() {
			unbind()
			cancel()
			r.mu.Lock()
			delete(r.running, key)
			r.mu.Unlock()
		}()
		r.logger.Info("device_search.start", attrs...)
		found, err := r.searcher.SearchWiredDevices(scan, centralName, interfaceID)
		if err != nil {
			r.logger.Warn("device_search.failed", append(attrs, slog.String("err", err.Error()))...)
			return
		}
		r.logger.Info("device_search.done", append(attrs, slog.Int("found", found))...)
	}()
	return nil
}
