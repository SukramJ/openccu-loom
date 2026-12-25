-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- The incident journal becomes a timeline of diagnoses (ADR 0098): a row
-- an opening or clearing diagnosis writes carries the diagnosis code and
-- the id of the report that proves it. Rows written before stay without
-- either.
ALTER TABLE incidents ADD COLUMN code TEXT;
ALTER TABLE incidents ADD COLUMN report_id TEXT;

-- Down is destructive: it drops the code and report id of every timeline
-- row. The rows stay, but which diagnosis each one recorded and which
-- report proves it has no other source and does not come back.
-- +goose Down
ALTER TABLE incidents DROP COLUMN report_id;
ALTER TABLE incidents DROP COLUMN code;
