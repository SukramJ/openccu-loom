// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package metrics exposes a Prometheus-style metrics surface.
//
// It is stdlib-only — no prometheus/client_golang dependency. Collectors
// expose counters and gauges through a [Registry]. The REST handler
// (`/metrics`) renders the registry in the Prometheus text format 0.0.4.
package metrics
