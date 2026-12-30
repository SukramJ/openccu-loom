-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- +goose StatementBegin

-- callback_paths: the random path segment a central's CCU calls back on
-- (/RPC2/<segment>). It is stored because the CCU keeps a registration per
-- URL, so the segment has to be the same after a restart. It has a table of
-- its own, apart from centrals, so no export, API answer or report that reads
-- a central's configuration carries it. It is stored in clear: the CCU logs
-- the URL and the callbacks cross the network unencrypted, so sealing it here
-- would protect nothing, while a lost key would change the URL.
-- named_release_owed: the registration under /RPC2/<central_name>, which the
-- version before this one made, may still stand on the CCU.
CREATE TABLE callback_paths (
    central_name       TEXT PRIMARY KEY,
    segment            TEXT NOT NULL,
    named_release_owed INTEGER NOT NULL DEFAULT 1,
    created_at         TEXT NOT NULL
);

-- +goose StatementEnd

-- Loss on Down: the segments; the older version calls back on the central's
-- name.
-- +goose Down
-- +goose StatementBegin
DROP TABLE callback_paths;
-- +goose StatementEnd
