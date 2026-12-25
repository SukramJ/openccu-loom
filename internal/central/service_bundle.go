// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package central

import (
	"context"
	"sync"

	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// serviceBundle groups the runtime service-dispatch closures that are
// populated by the hub-wiring adapter after the JSON-RPC session is
// established. Keeping them in a named struct shrinks the [Unit]
// surface and makes the wiring concern explicit.
//
// Access is always through a pointer (embedded as Unit.services); the
// mutex must never be copied.
type serviceBundle struct {
	mu sync.RWMutex

	createBackupFn func(ctx context.Context) (BackupArchive, error)
	system         SystemServices
	renameDeviceFn func(ctx context.Context, address, name string) error
	// renameDeviceBatchFn persists a device rename together with its
	// channel renames in one go. Optional: without it every address is
	// handed to renameDeviceFn on its own, which is correct but makes the
	// backend resolve the CCU's whole inventory once per address.
	renameDeviceBatchFn func(ctx context.Context, rename DeviceRename) error
	// deviceIngestFn materialises announced device descriptions into the
	// domain model (channels, data points, custom data points, values).
	// Both paths that turn an announcement into a device use it: the
	// hot-plug callback and the operator accepting a deferred device.
	deviceIngestFn   func(ctx context.Context, interfaceID string, descriptions []hmproto.DeviceDescription) error
	loadAndRefreshFn func(ctx context.Context) error
}
