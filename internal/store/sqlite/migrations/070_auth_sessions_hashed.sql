-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 The openccu-loom Authors.
-- +goose Up
-- Sessions are stored under the hash of the cookie value from here on. The
-- rows before that hold the cookie value itself and cannot be told apart, so
-- everybody signs in once more.
DELETE FROM auth_sessions;

-- +goose Down
DELETE FROM auth_sessions;
