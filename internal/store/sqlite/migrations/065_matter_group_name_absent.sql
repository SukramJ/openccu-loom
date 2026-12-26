-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- go-fabric's store schema v13 (go-fabric v0.46.0): a group a controller made
-- without a name reads as one without a name, no longer as one named "". The
-- entries written before keep the name they have.
ALTER TABLE matter_group_table ADD COLUMN group_name_absent INTEGER NOT NULL DEFAULT 0 CHECK(group_name_absent IN (0, 1));

-- Down: a group without a name reads as one named "" again. Nothing else is
-- lost.
-- +goose Down
ALTER TABLE matter_group_table DROP COLUMN group_name_absent;
