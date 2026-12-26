// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package combined hosts data points that aggregate two or more
// wire-level parameters into a single logical value.
//
// Unlike calculated data points (which derive a new value from others),
// combined data points keep the parts: a read returns the joined state, and
// where the type has a write, it splits the payload back into the underlying
// parameters:
//
//  1. [HSColor]     — HUE + SATURATION pairs for colour-controlled
//     lights.
//  2. [Timer]       — value + unit pairs with automatic S/M/H
//     conversion.
//  3. [LevelCombined] — level + slats pair of a blind, read only.
//  4. [EnumSelect]  — a state parameter and the command parameter that
//     changes it, as one selectable mode.
//  5. [WeekProfile] — a thermostat's weekly schedule; the daemon builds
//     none, see [NewWeekProfile].
package combined
