// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub

import "context"

// ProgramDpButton wraps a [*Program] and exposes it as a press-only
// button: a press executes the program.
//
// All Program methods remain reachable through the embedded pointer.
type ProgramDpButton struct {
	*Program
}

// Available reports whether the button is ready for interaction: true
// only when the program's active flag has been observed and is set.
func (b *ProgramDpButton) Available() bool {
	active, ok := b.Active()
	return ok && active
}

// Press executes the wrapped program. It is a thin alias for
// [Program.Execute].
func (b *ProgramDpButton) Press(ctx context.Context) error {
	return b.Execute(ctx)
}

// ProgramDpSwitch wraps a [*Program] and exposes it as an enable/disable
// switch. [ProgramDpSwitch.Value] reports the current active flag;
// [ProgramDpSwitch.TurnOn] and [ProgramDpSwitch.TurnOff] call
// [Program.SetEnabled].
//
// All Program methods remain reachable through the embedded pointer.
type ProgramDpSwitch struct {
	*Program
}

// Value returns the current active state of the program. Returns false when
// the state has not yet been observed.
func (sw *ProgramDpSwitch) Value() bool {
	active, _ := sw.Active()
	return active
}

// TurnOn enables the program via [Program.SetEnabled].
func (sw *ProgramDpSwitch) TurnOn(ctx context.Context) error {
	return sw.SetEnabled(ctx, true)
}

// TurnOff disables the program via [Program.SetEnabled].
func (sw *ProgramDpSwitch) TurnOff(ctx context.Context) error {
	return sw.SetEnabled(ctx, false)
}
