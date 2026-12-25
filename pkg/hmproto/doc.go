// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package hmproto holds the on-the-wire shapes of CCU XML-RPC /
// JSON-RPC payloads — device descriptions, parameter descriptions,
// paramsets — plus helpers to normalise them into canonical form.
//
// Types here follow the CCU's field names; fields they do not model are
// kept in Extra where the type has one. Normalisation code lives
// alongside the types so that the wire shape and the deterministic
// representation used for hash-based change detection are never out of
// sync.
package hmproto
