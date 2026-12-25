// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package hmapi holds the DTOs the REST and WebSocket surfaces share, and
// [HomematicAPI], a small facade over a set of centrals.
//
// The facade registers [CentralHandle] values by name, connects and
// disconnects them together, and routes reads, writes and update
// subscriptions to the ones that implement the matching optional interface
// ([ValueReader], [ValueWriter], [UpdateSubscriber]).
//
// # Design notes
//
// The package sits in pkg/ and does not import internal/, so the facade sees
// a central only through these interfaces. No type in this repository outside
// the tests implements [CentralHandle], and the daemon does not use the
// facade; it is an entry point for a program that brings its own handles.
package hmapi

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// ErrNotConnected is returned by the value operations while the API is not
// connected.
var ErrNotConnected = errors.New("hmapi: not connected — call Connect first")

// ErrAlreadyConnected is returned when Connect is called on an API
// instance that has already been started.
var ErrAlreadyConnected = errors.New("hmapi: already connected")

// ErrNotSupported is returned by [HomematicAPI.ReadValue],
// [HomematicAPI.WriteValue] and similar methods when the target
// [CentralHandle] does not implement the corresponding optional interface.
var ErrNotSupported = errors.New("hmapi: operation not supported by this central")

// CentralHandle is the minimal interface that the facade requires of
// each central. Using an interface here keeps pkg/hmapi free of
// the internal/central import path.
type CentralHandle interface {
	// Name returns the operator-assigned identifier of the central.
	Name() string
	// Connect establishes the south-bound connection to the CCU and
	// starts all coordinators. Idempotent: calling Connect on an
	// already-running central is a no-op.
	Connect(ctx context.Context) error
	// Disconnect tears down the south-bound connection and stops all
	// coordinators. Idempotent.
	Disconnect(ctx context.Context) error
}

// ValueReader is an optional interface implemented by [CentralHandle]
// types that support reading a data-point value from the CCU.
//
// ReadValue retrieves the current value for the given channel address
// and parameter name. The concrete return type is one of bool, int,
// float64, or string matching the data-point's ParameterType.
type ValueReader interface {
	ReadValue(ctx context.Context, channelAddress, parameterName string) (any, error)
}

// ValueWriter is an optional interface implemented by [CentralHandle]
// types that support writing a data-point value to the CCU.
//
// WriteValue sets the CCU parameter identified by channelAddress
// parameterName to value. The value must be compatible with the
// data-point's ParameterType.
type ValueWriter interface {
	WriteValue(ctx context.Context, channelAddress, parameterName string, value any) error
}

// UpdateSubscriber is an optional interface implemented by
// [CentralHandle] types that support event-based update subscriptions.
//
// SubscribeToDataPointUpdates installs handler as a callback that is
// invoked for every data-point value change. The returned unsubscribe
// function removes the handler and must tolerate being called more than
// once.
type UpdateSubscriber interface {
	SubscribeToDataPointUpdates(
		handler func(centralName, channelAddress, parameterName string, value any),
	) (unsubscribe func())
}

// HomematicAPI is the facade over a set of centrals. Callers
// create one API instance, register their centrals via
// [HomematicAPI.Register], and then call [HomematicAPI.Connect].
type HomematicAPI struct {
	mu        sync.RWMutex
	centrals  map[string]CentralHandle
	connected bool
}

// New returns an empty, disconnected HomematicAPI.
func New() *HomematicAPI {
	return &HomematicAPI{
		centrals: make(map[string]CentralHandle),
	}
}

// Register adds a central to the API. Returns an error when a
// central with the same name has already been registered.
func (a *HomematicAPI) Register(c CentralHandle) error {
	if c == nil || c.Name() == "" {
		return errors.New("hmapi: cannot register nil or unnamed central")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.centrals[c.Name()]; ok {
		return errors.New("hmapi: central already registered: " + c.Name())
	}
	a.centrals[c.Name()] = c
	return nil
}

// Central returns the handle for the named central, or false.
func (a *HomematicAPI) Central(name string) (CentralHandle, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	c, ok := a.centrals[name]
	return c, ok
}

// Centrals returns every registered CentralHandle in an unspecified
// order.
func (a *HomematicAPI) Centrals() []CentralHandle {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]CentralHandle, 0, len(a.centrals))
	for _, c := range a.centrals {
		out = append(out, c)
	}
	return out
}

// Connect starts all registered centrals concurrently. Any error from
// a Connect() call is collected and returned as a multi-error;
// successful centrals remain running even when others fail. Calling
// Connect a second time returns [ErrAlreadyConnected].
func (a *HomematicAPI) Connect(ctx context.Context) error {
	a.mu.Lock()
	if a.connected {
		a.mu.Unlock()
		return ErrAlreadyConnected
	}
	snapshot := make([]CentralHandle, 0, len(a.centrals))
	for _, c := range a.centrals {
		snapshot = append(snapshot, c)
	}
	a.connected = true
	a.mu.Unlock()

	if len(snapshot) == 0 {
		return nil
	}

	type result struct {
		name string
		err  error
	}
	ch := make(chan result, len(snapshot))
	for _, c := range snapshot {
		go func() {
			err := c.Connect(ctx)
			ch <- result{name: c.Name(), err: err}
		}()
	}
	var errs []error
	for range snapshot {
		r := <-ch
		if r.err != nil {
			errs = append(errs, r.err)
		}
	}
	if len(errs) == 1 {
		return errs[0]
	}
	if len(errs) > 1 {
		return &multiError{errs: errs}
	}
	return nil
}

// Disconnect stops all registered centrals concurrently. Errors are
// collected and returned as a multi-error. After Disconnect the API
// may be reused: call [HomematicAPI.Connect] again to restart.
func (a *HomematicAPI) Disconnect(ctx context.Context) error {
	a.mu.Lock()
	snapshot := make([]CentralHandle, 0, len(a.centrals))
	for _, c := range a.centrals {
		snapshot = append(snapshot, c)
	}
	a.connected = false
	a.mu.Unlock()

	type result struct {
		err error
	}
	ch := make(chan result, len(snapshot))
	for _, c := range snapshot {
		go func() {
			ch <- result{err: c.Disconnect(ctx)}
		}()
	}
	var errs []error
	for range snapshot {
		r := <-ch
		if r.err != nil {
			errs = append(errs, r.err)
		}
	}
	if len(errs) == 1 {
		return errs[0]
	}
	if len(errs) > 1 {
		return &multiError{errs: errs}
	}
	return nil
}

// IsConnected reports whether [HomematicAPI.Connect] has been called and
// [HomematicAPI.Disconnect] has not. It says nothing about the centrals: it
// is true even when some or all of them failed to connect.
func (a *HomematicAPI) IsConnected() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.connected
}

// ReadValue reads the current value of a data-point from the named
// central. Returns [ErrNotConnected] when the API is not connected, an
// unnamed error when no central has that name, and [ErrNotSupported] when
// the central does not implement [ValueReader].
func (a *HomematicAPI) ReadValue(ctx context.Context, centralName, channelAddress, parameterName string) (any, error) {
	c, err := a.requireCentral(centralName)
	if err != nil {
		return nil, err
	}
	reader, ok := c.(ValueReader)
	if !ok {
		return nil, ErrNotSupported
	}
	return reader.ReadValue(ctx, channelAddress, parameterName)
}

// WriteValue writes a data-point value to the named central. Returns
// [ErrNotConnected] when the API is not connected, an unnamed error when no
// central has that name, and [ErrNotSupported] when the central does not
// implement [ValueWriter].
func (a *HomematicAPI) WriteValue(ctx context.Context, centralName, channelAddress, parameterName string, value any) error {
	c, err := a.requireCentral(centralName)
	if err != nil {
		return err
	}
	writer, ok := c.(ValueWriter)
	if !ok {
		return ErrNotSupported
	}
	return writer.WriteValue(ctx, channelAddress, parameterName, value)
}

// SubscribeToUpdates installs handler as a callback that is invoked
// for every data-point value change on any registered central that
// implements [UpdateSubscriber]. Returns a combined unsubscribe
// function that removes the handler from every subscribed central.
func (a *HomematicAPI) SubscribeToUpdates(
	handler func(centralName, channelAddress, parameterName string, value any),
) (unsubscribe func()) {
	a.mu.RLock()
	snapshot := make([]CentralHandle, 0, len(a.centrals))
	for _, c := range a.centrals {
		snapshot = append(snapshot, c)
	}
	a.mu.RUnlock()

	var fns []func()
	for _, c := range snapshot {
		if sub, ok := c.(UpdateSubscriber); ok {
			unsub := sub.SubscribeToDataPointUpdates(handler)
			fns = append(fns, unsub)
		}
	}
	return func() {
		for _, f := range fns {
			f()
		}
	}
}

// requireCentral returns the handle for the named central, or an error
// when not found or the API is not connected.
func (a *HomematicAPI) requireCentral(name string) (CentralHandle, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.connected {
		return nil, ErrNotConnected
	}
	c, ok := a.centrals[name]
	if !ok {
		return nil, errors.New("hmapi: unknown central: " + name)
	}
	return c, nil
}

// --------------------------------------------------------------------------
// internal helpers
// --------------------------------------------------------------------------

type multiError struct{ errs []error }

func (m *multiError) Error() string {
	var s strings.Builder
	for i, e := range m.errs {
		if i > 0 {
			s.WriteString("; ")
		}
		s.WriteString(e.Error())
	}
	return s.String()
}

func (m *multiError) Unwrap() []error { return m.errs }

// EntityNameCatalogue is the body of `GET /api/v1/i18n/entities`: the
// daemon's own entity-naming vocabulary, resolved for one locale.
//
// It exists because the daemon is the single naming authority (ADR
// 0046) but its entity names only ever reached the MQTT discovery
// plane, where they were resolved at publish time and never left. Every
// other consumer kept a second copy of the same words, which drifts the
// moment either side is edited alone.
type EntityNameCatalogue struct {
	// Locale is the locale that actually answered — the requested one
	// when a catalogue exists for it, the daemon's default otherwise.
	// Echoed so a consumer can tell a translation from a fallback.
	Locale string `json:"locale"`
	// Entries maps catalogue key to name, as authored. A value may
	// carry a placeholder (`Connectivity {iface}`) that only the caller
	// can fill: the daemon does not know which interface, channel or
	// profile the consumer is naming.
	Entries map[string]string `json:"entries"`
}
