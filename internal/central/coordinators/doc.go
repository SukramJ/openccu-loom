// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package coordinators hosts the per-central coordinators. Each one owns
// one domain of its central: value cache, clients, configuration
// descriptions, events, devices, hub, links, and the reconciler that
// re-checks connectivity on a slow cadence. The cache coordinator consumes
// events from the internal bus; the others are called by the adapters and
// the scheduler, and publish to it. The exception is the
// ConfigurationCoordinator, which nothing in the daemon reads through.
//
// Coordinators are owned by [*central.Unit] — they have a 1:1
// relationship with their central. Instances are safe for concurrent
// use from multiple handlers.
package coordinators
