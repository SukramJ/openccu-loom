-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- +goose StatementBegin

-- alarm_code_attempts: the wrong alarm codes per source ("mqtt", a keypad)
-- and the lockout they led to. It is stored because a restart can be asked
-- for over MQTT, by whoever is guessing codes there.
CREATE TABLE alarm_code_attempts (
    source          TEXT PRIMARY KEY,
    fails           INTEGER NOT NULL DEFAULT 0,
    lockouts        INTEGER NOT NULL DEFAULT 0,
    locked_until_ms INTEGER NOT NULL DEFAULT 0,
    last_failure_ms INTEGER NOT NULL
);

-- +goose StatementEnd

-- Loss on Down: the counts and running lockouts; the older version kept them
-- in memory only.
-- +goose Down
-- +goose StatementBegin
DROP TABLE alarm_code_attempts;
-- +goose StatementEnd
