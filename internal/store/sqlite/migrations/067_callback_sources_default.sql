-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- The callback listeners accept only the configured CCUs unless the operator
-- says otherwise. Until now the default was the other way round, and the first
-- start wrote it into the stored section, so a stored false does not tell a
-- choice from the old default. It is dropped, and the new default applies; a
-- false in the config file still counts.
UPDATE config_sections
   SET value_json = json_remove(value_json, '$.restrict_source_ips')
 WHERE section = 'callback'
   AND json_valid(value_json)
   AND json_extract(value_json, '$.restrict_source_ips') = 0;

-- Loss on Down: the older version reads the missing value as false, which is
-- what the row said.
-- +goose Down
SELECT 1;
