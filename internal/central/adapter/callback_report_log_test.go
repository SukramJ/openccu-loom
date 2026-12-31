// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestCallbackReportsAreLoggedWithinLimits pins, through the callback itself,
// that a flood of reports writes a bounded number of lines and that the next
// one says how many are missing.
func TestCallbackReportsAreLoggedWithinLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		h := &CallbackHandlers{logger: slog.New(slog.NewTextHandler(&log, nil))}
		report := func() {
			t.Helper()
			if err := h.DeleteDevices(t.Context(), "x-HmIP-RF", nil); err != nil {
				t.Fatal(err)
			}
		}
		for range reportLogBurst + 50 {
			report()
		}
		if got := strings.Count(log.String(), "callback.delete_devices"); got != reportLogBurst {
			t.Fatalf("%d lines, want %d", got, reportLogBurst)
		}
		if err := h.UpdateDevice(t.Context(), "x-HmIP-RF", "A", 7); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(log.String(), "callback.update_device") {
			t.Error("a flood of one kind silences another")
		}
		log.Reset()
		time.Sleep(reportLogEvery)
		report()
		if !strings.Contains(log.String(), "left_out=50") {
			t.Errorf("log = %q, want the number of lines left out", log.String())
		}
	})
}
