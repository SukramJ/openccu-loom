// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package visibility decides which parameters the daemon publishes
// to the north-bound layers. Rules come from:
//
//   - the built-in lists: ignored and hidden parameters, per-model ignores
//     and un-ignores, and the MASTER parameters relevant per channel and model
//   - the parameters the device profiles require, loaded through
//     SetRequiredParameters
//   - per-central un-ignore overrides (the central's
//     `visibility.un_ignore` patterns and the visibility API), loaded
//     through LoadUnIgnore
package visibility
