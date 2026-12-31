// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestWSAllowedOriginsKeepsTheCheckOn pins that the list is nil, which switches
// the check off, only when CSRF protection is, whatever the listen address.
func TestWSAllowedOriginsKeepsTheCheckOn(t *testing.T) {
	t.Parallel()
	for _, listen := range []string{":8119", ":http", "", "127.0.0.1:0"} {
		cfg := config.Default()
		cfg.North.REST.Listen = listen
		if wsAllowedOrigins(cfg) == nil {
			t.Errorf("listen %q: the origin check is off", listen)
		}
		off := false
		cfg.North.REST.CSRFEnabled = &off
		if got := wsAllowedOrigins(cfg); got != nil {
			t.Errorf("listen %q without CSRF protection: %v, want nil", listen, got)
		}
	}
}
