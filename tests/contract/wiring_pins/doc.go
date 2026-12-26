// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package wiring_pins contains pin tests that assert the wiring of critical
// production callers. They come in two kinds. An AST-based pin fails when a
// method, constructor, or struct-literal field is no longer referenced from
// the expected file. An effect pin builds the collaboration through the real
// constructor and asserts what arrives at the other end; it is the stronger
// kind and the one to prefer.
//
// When you add a new exported method, builder, or subscriber that is wired
// through an indirect path (factory, closure, reflection), add a pin test
// here.  See CONTRIBUTING.md, section "Pin tests for new wiring".
package wiring_pins
