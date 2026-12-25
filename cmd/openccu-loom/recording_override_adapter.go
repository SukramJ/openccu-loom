// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"

	"github.com/SukramJ/openccu-loom/internal/north/measurements"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
)

// recordingOverrideAdapter bridges the in-memory recording overlay to the
// REST handler interface.
type recordingOverrideAdapter struct {
	overlay *measurements.RecordingOverrides
}

// newRecordingOverrideAdapter returns a handler service over the overlay,
// or a genuine-nil interface while measurement forwarding is switched off,
// so the REST route is not mounted. The overlay itself exists either way:
// removals purge its rows whatever the switch says.
func newRecordingOverrideAdapter(o *measurements.RecordingOverrides, enabled bool) handlers.RecordingOverrideService {
	if o == nil || !enabled {
		return nil
	}
	return &recordingOverrideAdapter{overlay: o}
}

func (a *recordingOverrideAdapter) Effective(
	_ context.Context, central, iface, channel, parameter string,
) (record bool, source string, err error) {
	record, source = a.overlay.Effective(central, iface, channel, parameter)
	return record, source, nil
}

func (a *recordingOverrideAdapter) Set(
	ctx context.Context, central, iface, channel, parameter string, record bool, updatedBy string,
) error {
	return a.overlay.Set(ctx, central, iface, channel, parameter, record, updatedBy)
}

func (a *recordingOverrideAdapter) Clear(
	ctx context.Context, central, iface, channel, parameter, _ string,
) error {
	return a.overlay.Clear(ctx, central, iface, channel, parameter)
}
