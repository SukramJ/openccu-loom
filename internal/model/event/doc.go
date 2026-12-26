// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package event models the transient "fire-and-forget" side of a
// Homematic device — button presses, impulse markers, and device
// error signals. These are not value-observable data points; every
// CCU emission produces one [Event].
//
// Three kinds are defined:
//   - [KindKeypress] — PRESS, PRESS_SHORT, PRESS_LONG, PRESS_LONG_START,
//     PRESS_LONG_RELEASE, PRESS_CONT, PRESS_LOCK, PRESS_UNLOCK.
//   - [KindImpulse] — SEQUENCE_OK.
//   - [KindDeviceError] — ERROR and SENSOR_ERROR, alone or followed by an
//     underscore and a suffix (ERROR_OVERHEAT). Value-gated: the first
//     report fires only when the fault is active, after that every change
//     fires, the clearing one included.
package event
