// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package i18n provides translation catalogues for the UI.
//
// The `de` and `en` catalogues are JSON files embedded via go:embed.
// [Catalogs.T] takes a locale and a message id and returns the translated
// string; a miss falls back to the default locale and then to the key
// itself. [Catalogs.TF] also substitutes named arguments, and
// [Catalogs.Prefixed] returns every message under a set of prefixes.
package i18n
