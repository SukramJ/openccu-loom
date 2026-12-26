-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- sysvar_values keeps the last value of every system variable together with
-- the time the daemon saw it change and the time it last saw it at all. The
-- CCU cannot supply the change time: ReGa stamps every variable with its own
-- start time when it loads them, so after a ReGa or CCU restart its timestamp
-- says nothing about the last change. The daemon keeps its own.
--
-- One row per central and variable. sysvar_key is the variable's key
-- segment: its ReGa id, else its Logic key, else its name's slug. The table
-- is rewritten for a central after every completed scan, so a variable the
-- CCU no longer reports leaves with that scan.
CREATE TABLE sysvar_values (
    central_name    TEXT    NOT NULL,
    sysvar_key      TEXT    NOT NULL,
    value_kind      TEXT    NOT NULL,
    value_json      TEXT    NOT NULL,
    last_seen_at    INTEGER NOT NULL,
    last_changed_at INTEGER NOT NULL,
    PRIMARY KEY (central_name, sysvar_key)
);

-- Loss on Down: every stored change time is deleted. After a downgrade the
-- daemon no longer reports one.
-- +goose Down
DROP TABLE IF EXISTS sysvar_values;
