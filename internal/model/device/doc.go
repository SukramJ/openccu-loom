// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package device is the Device/Channel runtime model. A [Device]
// aggregates channels, tracks firmware state, and derives an
// [AvailabilityInfo] snapshot from the UNREACH, LOW_BAT / LOWBAT,
// RSSI_DEVICE, RSSI_PEER and OPERATING_VOLTAGE_LEVEL observations.
//
// Wire access is injected: writers, refreshers and value loaders are
// interfaces declared here and installed by the device pipeline.
package device
