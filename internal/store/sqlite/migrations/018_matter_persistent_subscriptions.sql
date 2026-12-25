-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- +goose StatementBegin

-- matter_persistent_subscriptions was meant to carry active subscriptions
-- across a restart. Nothing writes or reads it any more;
-- matter_server_subscriptions (migration 046) replaces it.
--
-- paths_json holds a JSON array of ConcreteAttributePath objects
-- (serialised with the same field names as the Go struct so the
-- store layer can decode without a custom mapper).
-- intervals_json holds {"min":N,"max":N} for the negotiated cadence.
CREATE TABLE matter_persistent_subscriptions (
    id                  INTEGER  PRIMARY KEY AUTOINCREMENT,
    fabric_index        INTEGER  NOT NULL,
    node_id             BLOB     NOT NULL,
    paths_json          TEXT     NOT NULL,
    intervals_json      TEXT     NOT NULL,
    created_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Index on fabric_index for a teardown by fabric.
CREATE INDEX matter_persistent_subscriptions_fabric
    ON matter_persistent_subscriptions(fabric_index);

-- +goose StatementEnd

-- Down is destructive: every row is deleted. Nothing reads them.
-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS matter_persistent_subscriptions_fabric;
DROP TABLE IF EXISTS matter_persistent_subscriptions;

-- +goose StatementEnd
