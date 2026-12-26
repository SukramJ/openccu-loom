// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package harness brings up an openccu-loom daemon wired for Matter
// against an in-process godevccu simulator and exposes a thin
// chip-tool wrapper that the per-suite tests share.
//
// One daemon serves the suite: requireBridge in the parent package calls
// StartShared on first use, commissions a controller from
// NewControllerShared and leaves it on Bridge.SharedCtl, which every test
// reuses. A test that needs a fabric of its own takes a controller from
// NewController; one that needs a daemon of its own calls Start.
package harness
