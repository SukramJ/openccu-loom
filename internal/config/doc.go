// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package config loads the daemon's effective configuration.
//
// A single YAML file is the base layer; OPENCCU_LOOM_* environment variables
// override a fixed set of fields. A parsed [Config] is immutable and passed
// down the dependency graph.
package config
