// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package engine implements the alarm-panel arm-state machine: one
// machine per alarm zone, driven by normalized sensor activations and
// countdown timers on the injected clock seam.
//
// The engine is domain core (notes/concepts/alarm-concept.md §14): it owns
// states, verbs (arm / disarm / silence / acknowledge), readiness,
// incidents, and the restart-restore semantics of
// notes/concepts/alarm-concept.md §10.2. It talks to the outside world through
// narrow ports only, declared in ports.go: persistence stores, an
// OutputPort (the output drivers), an EventSink (bus publishing), a
// Journal facade, and the optional ports for codes, sensor values, the
// motion reset and the timers. The
// hard safety invariants of notes/concepts/alarm-concept.md §2 shape the write
// ordering throughout: activation accounting is persisted before
// outputs fire (S1), a persisted silence is never lost or overwritten
// (S3), and every degradation is journaled instead of swallowed (S7).
package engine
