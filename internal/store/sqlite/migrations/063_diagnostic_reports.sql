-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- diagnostic_reports keeps the CCU diagnostic reports (ADR 0098): one row
-- per report, the full variant as JSON in body. The public variant is
-- rendered from it on read, with the salt the body carries.
--
-- scope is the report's interface id, '' for a central-scoped report.
-- Retention keeps the newest N per (central_name, kind, scope); a pinned
-- report, the one behind an open diagnosis, survives it. No diagnosis is
-- open at boot, so the daemon unpins every row when it starts.
CREATE TABLE diagnostic_reports (
    id           TEXT    NOT NULL PRIMARY KEY,
    central_name TEXT    NOT NULL,
    kind         TEXT    NOT NULL,
    scope        TEXT    NOT NULL,
    code         TEXT    NOT NULL,
    trigger_name TEXT    NOT NULL,
    outcome      TEXT    NOT NULL,
    start_at     INTEGER NOT NULL,
    end_at       INTEGER NOT NULL,
    pinned       INTEGER NOT NULL,
    compact      INTEGER NOT NULL,
    body         BLOB    NOT NULL
);
CREATE INDEX diagnostic_reports_scope ON diagnostic_reports (central_name, kind, scope, end_at);

-- Loss on Down: every kept report is deleted.
-- +goose Down
DROP TABLE IF EXISTS diagnostic_reports;
