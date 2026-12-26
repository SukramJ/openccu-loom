// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ui

import "embed"

//go:embed templates/*.html
var templateFS embed.FS

//go:embed assets/*.css assets/logo/*.svg assets/logo/*.png assets/logo/*.webmanifest
var assetFS embed.FS
