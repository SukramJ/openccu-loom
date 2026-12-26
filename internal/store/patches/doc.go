// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package patches applies overrides to parameter descriptions the CCU serves
// incompletely or in the wrong form.
//
// The built-in patches are model-specific:
//   - the HM-ES-PMSw1 power meter switches: the unit of ENERGY_COUNTER when
//     the description carries none
//   - `HM-CC-VG-1`: SET_TEMPERATURE bounds sent as strings or without a range
//   - `HmIP-FWI`: a higher maximum for CODE_ID
//
// HmIP-RGBW has none: its descriptions are taken as the CCU serves them.
//
// The registry is extensible: domain code registers patches at
// startup, and the paramset normaliser applies matching entries when
// it canonicalises a descriptor.
package patches
