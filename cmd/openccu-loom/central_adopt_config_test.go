// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import "github.com/SukramJ/openccu-loom/internal/config"

// centralConfigFor resolves one central's connection config the way the
// orchestrator holds it: the row a runtime adopt was performed with first,
// then the boot config. Reports false for a name that is neither. The
// adopt tests read the live configuration through it.
func (o *centralOrchestrator) centralConfigFor(name string) (config.CentralConfig, bool) {
	if o == nil || name == "" {
		return config.CentralConfig{}, false
	}
	o.mu.Lock()
	h := o.handles[name]
	o.mu.Unlock()
	if h != nil {
		return h.cc, true
	}
	if o.cfg != nil {
		for i := range o.cfg.Centrals {
			if o.cfg.Centrals[i].Name == name {
				return o.cfg.Centrals[i], true
			}
		}
	}
	return config.CentralConfig{}, false
}
