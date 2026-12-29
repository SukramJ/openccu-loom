// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/configstore"
)

// TestDeviceFirmwareCheckJobReachesEveryCentral pins that a central present
// at boot and one adopted later both get the job.
func TestDeviceFirmwareCheckJobReachesEveryCentral(t *testing.T) {
	t.Parallel()
	reg := central.NewRegistry()
	boot := registerSeamEffectCentral(t, reg, "boot")
	_, stop := wireDeviceFirmwareCheck(reg, nil, func(context.Context) bool { return false }, discardTestLogger())
	t.Cleanup(stop)
	adopted := registerSeamEffectCentral(t, reg, "adopted")
	assertHasSchedulerJob(t, boot, "central.device_firmware_check")
	assertHasSchedulerJob(t, adopted, "central.device_firmware_check")
}

// TestDeviceFirmwareCheckFollowsTheSavedSwitch pins both values of
// device_firmware.daily_check: off by default, and a saved change applies
// without a restart.
func TestDeviceFirmwareCheckFollowsTheSavedSwitch(t *testing.T) {
	t.Parallel()
	yamlBase := config.Default()
	bootstrap := &config.BootstrapConfig{DataDir: yamlBase.DataDir, Logging: yamlBase.Logging, Listen: config.BootstrapListen{REST: yamlBase.North.REST.Listen}}
	sections := &oneSectionLoader{section: string(configstore.SectionDeviceFirmware), value: []byte(`{}`)}
	store := configstore.New(bootstrap, sections, emptyCentralLoader{}, configstore.WithBaseConfig(yamlBase))
	enabled := deviceFirmwareCheckResolver(config.Clone(yamlBase), &auditOverlay{configStore: store, yamlBase: yamlBase}, nil)
	if enabled(t.Context()) {
		t.Fatal("the check is on without the operator having switched it on")
	}
	sections.value = []byte(`{"daily_check":true}`)
	if !enabled(t.Context()) {
		t.Fatal("a switch saved after boot does not reach the check")
	}
}
