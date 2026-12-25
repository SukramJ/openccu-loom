// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package datapoint hosts the shared parent layer for every data
// point family in the daemon: generic / parameter, custom, calculated,
// combined, week-profile, hub-level entities (sysvar / program), and
// any future DP family added to the model.
//
// It holds the common identity, visibility and publish-update surface every
// concrete data point shares regardless of its wire-level shape. It is
// intentionally minimal: it carries the few fields and methods all families
// agree on, and leaves transport, observation and value typing to each
// family's own package.
//
// The package provides the [BaseDataPoint] interface and the
// [BaseDataPointFields] embedding struct. The generic, combined, hub and
// week-profile data points and the event groups embed it directly; calculated
// and custom data points reach it through the generic data points they are
// built on.
package datapoint
