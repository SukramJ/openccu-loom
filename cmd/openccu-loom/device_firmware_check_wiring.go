// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/scheduler"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/wiring"
)

// deviceFirmwareCheckTick is how often the job looks whether a check is due.
// The check itself asks eQ-3 at most once a day; the tick bounds how long a
// switch just turned on, or a central just started, waits.
const deviceFirmwareCheckTick = 10 * time.Minute

// wireDeviceFirmwareCheck builds the daily search for newer device firmware
// and puts its job on every central's scheduler, those adopted later
// included. The returned closer detaches the observer.
func wireDeviceFirmwareCheck(
	reg *central.Registry, db *sql.DB, enabled func(context.Context) bool, logger *slog.Logger,
) (check *adapter.FirmwareCheck, stop func()) {
	check = adapter.NewFirmwareCheck(reg, sqlitestore.NewDeviceFirmwareCheckStore(db), enabled)
	stop = reg.OnRegisterDeclared(wiring.Seam{
		Name:         "jobs.device_firmware_check",
		Collaborator: "*adapter.FirmwareCheck",
		Phase:        wiring.PhasePerCentral,
		Why:          "`device_firmware.daily_check` does nothing for the central: eQ-3 is never asked, and the operator who switched it on takes the missing warning for firmware that is up to date",
	}, func(u *central.Unit) func() {
		name := u.Name()
		if err := u.Scheduler.Add(scheduler.Job{
			Name:     "central.device_firmware_check",
			Interval: deviceFirmwareCheckTick,
			Run: func(ctx context.Context) error {
				// Without devices nothing can be newer, and a day's request
				// would be spent on it.
				if !u.IsDevicesCreated() {
					return nil
				}
				return check.Run(ctx, name)
			},
		}); err != nil {
			logger.Warn("device_firmware_check.register.failed",
				slog.String("central", name), slog.String("err", err.Error()))
		}
		return func() { check.Forget(name) }
	})
	return check, stop
}

// deviceFirmwareCheckResolver answers whether the daily search is on, from
// the effective configuration as it is now.
func deviceFirmwareCheckResolver(cfg *config.Config, ov *auditOverlay, logger *slog.Logger) func(context.Context) bool {
	return liveConfigFlag(cfg, ov, logger, "device_firmware.daily_check",
		func(c *config.Config) bool { return c.DeviceFirmware.DailyCheck })
}
