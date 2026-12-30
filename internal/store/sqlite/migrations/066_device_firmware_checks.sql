-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- device_firmware_checks keeps, per central, when the daemon last asked eQ-3
-- for newer device firmware and which releases it named for the central's
-- devices. The daily check asks at most once a day, also across restarts.
CREATE TABLE device_firmware_checks (
    central_name  TEXT    NOT NULL PRIMARY KEY,
    checked_at    INTEGER NOT NULL,
    releases_json TEXT    NOT NULL
);

-- Loss on Down: the daemon forgets the last check and asks again after the
-- next upgrade.
-- +goose Down
DROP TABLE IF EXISTS device_firmware_checks;
