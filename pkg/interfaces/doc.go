// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package interfaces holds the cross-cutting DI contracts that are
// consumed by more than one bounded context.
//
// Standard Go convention places an interface in its consumer package.
// The types in this package are the deliberate exceptions: contracts on
// the boundary between {central, client, north-bound adapters}, declared
// here so that both sides can name them. Many of them have several
// consumers; some of the service ports in rest_ports.go have the REST
// handlers as their only one.
//
// The Matter port contracts are the one group that has left again:
// they live in [thingfabric.dev/go-fabric/contract] so the
// bridge can depend on them without inheriting this package's REST
// contracts and their pkg/hmapi types. `matter.go` here holds aliases
// onto that package and the daemon's own Matter device-source types.
//
// See SPECIFICATION.md §3.2 and CLAUDE.md §Critical Rules for the rule.
package interfaces
