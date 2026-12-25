// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package configui

import (
	"maps"
	"reflect"
	"sync"

	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// undoEntry stores one change for the undo/redo stacks.
type undoEntry struct {
	Parameter string
	OldValue  any
	NewValue  any
}

// ParameterChange describes one diff between the session's initial
// and current value. Returned by [Session.ChangedParameters] for the
// detailed change list a UI may render alongside the save button.
type ParameterChange struct {
	Parameter string
	From      any
	To        any
}

// Session tracks the in-progress edits a user makes against a channel's
// paramset.
//
// Concurrency: the session is safe to call from multiple goroutines. In
// practice the WebSocket layer serialises all calls per connection anyway,
// but the lock prevents accidental races when the session is shared between a
// save handler and an auxiliary diff endpoint.
type Session struct {
	mu            sync.Mutex
	initialValues map[string]any
	currentValues map[string]any
	undoStack     []undoEntry
	redoStack     []undoEntry
}

// NewSession constructs a session over a snapshot of current CCU values. The
// map is copied — the caller may continue to mutate the original freely. The
// paramset descriptions are not read: a session does not check values.
func NewSession(_ map[string]hmproto.ParameterData, initialValues map[string]any) *Session {
	curCopy := make(map[string]any, len(initialValues))
	initCopy := make(map[string]any, len(initialValues))
	for k, v := range initialValues {
		curCopy[k] = v
		initCopy[k] = v
	}
	return &Session{
		initialValues: initCopy,
		currentValues: curCopy,
	}
}

// CanUndo reports whether [Undo] would change anything.
func (s *Session) CanUndo() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.undoStack) > 0
}

// CanRedo reports whether [Redo] would change anything.
func (s *Session) CanRedo() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.redoStack) > 0
}

// valuesEqual compares two paramset values without assuming they are
// comparable. CCU paramsets only ever carry scalars, but the value of a
// staged change reaches the session verbatim from a WebSocket client, so a
// JSON array or object arrives as an uncomparable []any / map[string]any.
// Go's == panics on two of those, which used to kill the connection
// mid-frame; deep equality is the only safe answer for them.
func valuesEqual(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if !ta.Comparable() {
		return reflect.DeepEqual(a, b)
	}
	return a == b
}

// IsDirty reports whether the current values differ from the initial
// snapshot.
func (s *Session) IsDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirtyLocked()
}

func (s *Session) dirtyLocked() bool {
	if len(s.currentValues) != len(s.initialValues) {
		return true
	}
	for k, v := range s.currentValues {
		if iv, ok := s.initialValues[k]; !ok || !valuesEqual(iv, v) {
			return true
		}
	}
	return false
}

// CurrentValue returns the latest value the session holds for
// parameter, or nil when the parameter is not part of the session.
func (s *Session) CurrentValue(parameter string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.currentValues[parameter]
}

// Set records a parameter change and pushes it onto the undo stack.
// Calling Set with the value already present is a no-op (mirrors the
// Python reference). Setting a value diverges from any pending redo
// chain — the redo stack is cleared.
func (s *Session) Set(parameter string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.currentValues[parameter]
	if ok && valuesEqual(old, value) {
		return
	}
	s.undoStack = append(s.undoStack, undoEntry{Parameter: parameter, OldValue: old, NewValue: value})
	s.redoStack = nil
	s.currentValues[parameter] = value
}

// Undo reverts the most recent [Set] and reports whether an undo was
// performed. The reverted change moves to the redo stack.
func (s *Session) Undo() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.undoStack) == 0 {
		return false
	}
	entry := s.undoStack[len(s.undoStack)-1]
	s.undoStack = s.undoStack[:len(s.undoStack)-1]
	s.redoStack = append(s.redoStack, entry)
	s.currentValues[entry.Parameter] = entry.OldValue
	return true
}

// Redo re-applies the most recent [Undo] and reports whether a redo
// was performed.
func (s *Session) Redo() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.redoStack) == 0 {
		return false
	}
	entry := s.redoStack[len(s.redoStack)-1]
	s.redoStack = s.redoStack[:len(s.redoStack)-1]
	s.undoStack = append(s.undoStack, entry)
	s.currentValues[entry.Parameter] = entry.NewValue
	return true
}

// Discard reverts the entire session to its initial state and clears
// both stacks. Used when the user cancels editing.
func (s *Session) Discard() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.currentValues = make(map[string]any, len(s.initialValues))
	maps.Copy(s.currentValues, s.initialValues)
	s.undoStack = nil
	s.redoStack = nil
}

// InitialValues returns a shallow copy of the paramset values the session
// was opened with. Used by the save path to record before/after diffs.
func (s *Session) InitialValues() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any, len(s.initialValues))
	maps.Copy(out, s.initialValues)
	return out
}

// Changes returns the parameters that differ from their initial
// values, in the wire shape suitable for `Interface.putParamset`.
// Unchanged parameters are excluded so the CCU only sees the
// minimal patch.
func (s *Session) Changes() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any)
	for k, v := range s.currentValues {
		if iv, ok := s.initialValues[k]; !ok || !valuesEqual(iv, v) {
			out[k] = v
		}
	}
	return out
}

// ChangedParameters returns the detailed before/after diff. Used by
// the UI to render the "you are about to change …" preview.
func (s *Session) ChangedParameters() []ParameterChange {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ParameterChange, 0)
	for k, cur := range s.currentValues {
		init, ok := s.initialValues[k]
		if !ok || !valuesEqual(init, cur) {
			out = append(out, ParameterChange{Parameter: k, From: init, To: cur})
		}
	}
	return out
}
