// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package ccudata loads the metadata archives extracted from the sources of
// the CCU's WebUI. They come with the versioned data module (see embed.go):
//
//   - translation_extract.json.gz — per-locale channel-type labels,
//     device-model descriptions, parameter labels + help, value
//     labels, plus a locale-independent device-icon map.
//
//   - easymode_extract.json.gz — channel metadata (sender-type
//     groupings, parameter order), option presets, conditional
//     visibility, and cross-validation rules.
//
//   - profiles/<RECEIVER>.json.gz — per-receiver link-profile
//     catalogue plus `_receiver_type_aliases.json` for name
//     resolution.
//
// The module also carries the device images, the device semantics and the
// feature catalog this package hands out.
//
// Operators can replace the translation and the easymode archive by
// pointing the daemon at a file path each; the embedded copy serves when
// none is configured.
//
// Licensing is split (see the module's own notice):
//
//   - openccu-loom's source (this package) is Apache-2.0.
//   - The extracted archives and the device images are derived from
//     OpenCCU-Base and keep eQ-3's Homematic Software License 2.0
//     (licenses/HMSL-2.0.txt), except the images of homebrew devices:
//     two are Apache-2.0, the others are the data module authors' own
//     drawings, under MIT.
//   - The curated `translation_custom/*.json` and the feature catalog
//     are the data module authors' own work, under MIT.
//
// See docs/adr/0003-embed-occu-extracts.md for the full rationale.
package ccudata
