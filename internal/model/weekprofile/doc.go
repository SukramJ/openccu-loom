// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package weekprofile wraps a device's weekly schedule. Concrete
// profile types compose a domain-specific schedule model from
// [internal/model/schedule] with a [ProfileDataPoint] that reads and
// writes the CCU paramset.
//
// The package also holds the translation between the CCU's flat MASTER
// paramset and the schedule models in both directions (rawconvert.go), the
// bit each target channel has in the CCU's masks ([TargetBitOrder]), and the
// per-channel schedule switches ([ChannelSwitch]).
package weekprofile
