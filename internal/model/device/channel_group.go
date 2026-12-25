// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package device

// RebasedChannelGroupConfig holds the channel-group membership for one
// group of a multi-channel device after the group offset has been applied.
//
// GroupNumber is the group identifier (first channel number of the group,
// as assigned by AddChannelToGroup). ChannelNumbers is the sorted set of
// absolute channel numbers belonging to that group.
//
// It carries membership only; the profile-bound group configuration with its
// fields and roles is custom.RebasedChannelGroupConfig.
type RebasedChannelGroupConfig struct {
	GroupNumber    int
	ChannelNumbers []int
}
