// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package configstore is the higher-level facade over the
// SQLite-backed config tables. It marries the bootstrap-tier YAML
// ([config.BootstrapConfig]) with the DB-tier sections + centrals
// + secret env-overlay into one [config.Config] the daemon can
// consume.
//
// Responsibilities:
//
//   - Section JSON load/save with typed validation
//     ([ApplySectionToConfig], [MarshalSection]).
//   - Effective-config assembly: bootstrap defaults + DB-overrides +
//     env-resolution for secrets, producing one [config.Config]
//     struct compatible with the existing daemon wiring.
//   - Source-attribution map for the config schema endpoint:
//     reports each field's effective source (bootstrap / db / env /
//     default) so the SPA can render the source pill.
package configstore
