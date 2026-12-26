-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- The key anchor of a central (ADR 0096): the serial every hub, internal and
-- virtual-remote key is built from. Pinned once, from the first serial the
-- central resolves, and kept when the central moves to new hardware, so the
-- keys a client holds stay valid. The serial column stays the live serial
-- that discovery matches on.
ALTER TABLE centrals ADD COLUMN key_serial TEXT NOT NULL DEFAULT '';

-- Loss on Down: every pinned anchor is deleted. After a downgrade the keys
-- follow the live serial again, so a central that has moved to new hardware
-- re-keys its hub entities once.
-- +goose Down
ALTER TABLE centrals DROP COLUMN key_serial;
