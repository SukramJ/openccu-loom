// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package payload partitions a struct's fields into three
// categorical maps — info, config, state — driven by struct tags.
//
// Tag syntax:
//
//	type Foo struct {
//	    Model   string `payload:"info"`
//	    Icon    string `payload:"config"`
//	    Level   int    `payload:"state"`
//	    Unit    string `payload:"config,alt=unit_of_measurement"`
//	    Secret  string `payload:"-"`             // explicitly skipped
//	    Rooms   []string
//	}
//
// Default behaviour:
//   - untagged fields are ignored (opt-in)
//   - `alt=NAME` overrides the map key when the call site asks for
//     `UseAltNames`
//   - values that are zero, nil-pointer, nil-slice, or nil-map are
//     omitted by default
//
// The consumer is the MQTT HA-Discovery builder, which reads [KindInfo]
// for the HA device descriptor.
package payload
