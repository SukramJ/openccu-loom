// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

// Package client orchestrates one reliable southbound channel per
// (central, interface) pair: it composes go-hmrpc's transport-level
// clients with the reliability primitives from
// internal/client/reliability.
//
// The orchestrator is deliberately small — it does not know about
// CCU method semantics. Backend-specific method wrappers live in
// internal/client/backends (post-0.1.0 scaffolding) and the
// coordinators.
package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/client/rega"
	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	"github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// Caller is the minimal contract we need from a concrete transport
// client to drive it through the reliability stack. Both xmlrpc.Client
// and binrpc.Client satisfy this shape via the single-method wrapper
// [CallerFunc].
type Caller interface {
	Call(ctx context.Context, method string, params []any) (any, error)
}

// CallerFunc adapts a plain function to the [Caller] interface.
type CallerFunc func(ctx context.Context, method string, params []any) (any, error)

// Call implements Caller.
func (f CallerFunc) Call(ctx context.Context, method string, params []any) (any, error) {
	return f(ctx, method, params)
}

// OrderedCaller is the optional contract a transport satisfies when it can
// return a reply as an order-preserving [orderedjson] value instead of a
// flattened map. Only the device-definition export needs it; the transport
// callers that decode struct member order (XML-RPC, BIN-RPC, JSON-RPC)
// implement it. When [Config.OrderedCaller] is nil, [InterfaceClient.CallOrdered]
// reports the capability as unsupported.
type OrderedCaller interface {
	CallOrdered(ctx context.Context, method string, params []any) (any, error)
}

// OrderedCallerFunc adapts a plain function to the [OrderedCaller] interface.
type OrderedCallerFunc func(ctx context.Context, method string, params []any) (any, error)

// CallOrdered implements OrderedCaller.
func (f OrderedCallerFunc) CallOrdered(ctx context.Context, method string, params []any) (any, error) {
	return f(ctx, method, params)
}

// Config configures an [InterfaceClient].
type Config struct {
	// CentralName identifies the owning central. Appears in every
	// log and error.
	CentralName string

	// Interface is the logical interface (HmIP-RF, CUxD, …).
	Interface hmenum.Interface

	// Enabled, when set to false explicitly, marks the interface as
	// administratively disabled. The client refuses to forward calls and
	// [InterfaceClient.Enabled] returns false. The zero value (false) would
	// disable all clients, so callers must set this to true or use
	// [Config.WithEnabled] to construct a live config. Internally [New] treats
	// an unset field as enabled to stay backwards-compatible — see the enabled
	// field on [InterfaceClient].
	Enabled bool

	// Caller is the underlying transport.
	Caller Caller

	// OrderedCaller is the optional order-preserving transport used by
	// [InterfaceClient.CallOrdered] (device-definition export). Left nil for
	// transports/tests that do not need it; CallOrdered then errors.
	OrderedCaller OrderedCaller

	// Supervision is the connection that supervises the interface; see
	// [Supervision]. Required: the connection registers the interface,
	// keeps it alive and recovers it, and its reliability layer sits under
	// Caller.
	Supervision Supervision

	Capabilities backends.Capabilities
	Logger       *slog.Logger

	// Version is the software version string returned by the backend during
	// detection (e.g. from the XML-RPC getVersion call). The coordinator
	// populates this after [backends.DetectBackend] completes. Empty string
	// means "not yet determined".
	Version string

	// BackendKind is the detected backend flavour. Coordinators set this
	// after [backends.DetectBackend] completes. Defaults to
	// [backends.KindCCU] when left zero. Used by [InterfaceClient.Model].
	// Mirrors the implicit backend.model delegation.
	// InterfaceClient.model property (client/interface_client.py:194).
	BackendKind backends.Kind

	// RegaRunner, when non-nil, enables [InterfaceClient.AcknowledgeMessage].
	// Only meaningful on CCU interfaces that expose a JSON-RPC / ReGa
	// endpoint (HmIP-RF, BidCos-RF, …); leave nil for CUxD / wired
	// interfaces that don't have one.
	RegaRunner *rega.Runner

	// SessionRecorderHook, when non-nil, is called once for every call
	// [InterfaceClient.Call] completes successfully, so the session
	// recorder behind the diagnostics RPC recording can capture the
	// CCU-communication trace — reads and writes alike, as far as they go
	// through Call. It fires after
	// the reliability stack has finished: once per logical call however many
	// attempts the retrier needed, never for a failed call, and never for a
	// read that joined an identical read in flight — that call never reached
	// the CCU. The last needs the connection's transports observed by
	// [WireMarkObserver]. [InterfaceClient.CallOrdered] does not report to
	// it. The hook is a plain function, not an interface, to keep
	// the client package free of a dependency on the coordinators or store
	// packages.
	//
	// rpcType is a transport label derived from [Config.BackendKind]:
	// "bin-rpc" for CUxD, "xml-rpc" otherwise. It is NOT a
	// session.RPCType value — those spell the same transports "bin" /
	// "xml" / "json" — because this package cannot import the store; the
	// wiring layer maps the label. method is the RPC method name, params
	// the arguments as handed to Call (before wire encoding), response the
	// decoded result.
	//
	// Nil = no recording (default; no overhead). The daemon wires this
	// from the CacheCoordinator.RecordSession passthrough.
	SessionRecorderHook func(rpcType, method string, params, response any)

	// RPCOutcomeHook, when non-nil, is called once per south-bound RPC
	// this client resolves, with how the reliability stack ended it.
	//
	// It is the only source the per-central RPC and service metrics have
	// for failures and rejections. Left unwired, the diagnostics dump
	// reports zero failures and zero rejections beside a non-zero request
	// count — which reads as a flawless link rather than an unmeasured
	// one, and reads the same however broken the link is.
	//
	// Typed as a plain function, like [Config.SessionRecorderHook], to
	// keep the client package free of a metrics dependency.
	RPCOutcomeHook func(method string, duration time.Duration, outcome RPCOutcome)
}

// RPCOutcome classifies how one south-bound RPC ended, as the
// reliability stack saw it.
type RPCOutcome uint8

const (
	// RPCOutcomeSuccess means the call was attempted and returned no error.
	RPCOutcomeSuccess RPCOutcome = iota
	// RPCOutcomeFailed means the call was attempted and failed.
	RPCOutcomeFailed
	// RPCOutcomeRejected means an open circuit breaker shed the call
	// before it reached the wire. Distinct from a failure — nothing was
	// measured about the CCU, only about this daemon's own back-pressure.
	RPCOutcomeRejected
	// RPCOutcomeIgnored means the call ended in an error that is not
	// evidence about the CCU link — the same classes [rpcrel.IsWireFailure]
	// excludes from tripping the circuit breaker: a
	// permanent semantic fault, the caller's own context going away, or
	// the daemon shedding its own load (throttle full/closed, superseded).
	// Counting these as failures would make a metric named after the
	// circuit breaker disagree with the breaker's own classification.
	RPCOutcomeIgnored
)

// classifyRPCOutcome maps a reliability-stack error onto an [RPCOutcome].
// ctx is the caller's context, forwarded unchanged to
// [rpcrel.IsWireFailure] so a cancelled caller is recognised the same
// way the circuit breaker recognises it.
func classifyRPCOutcome(ctx context.Context, err error) RPCOutcome {
	switch {
	case err == nil:
		return RPCOutcomeSuccess
	case errors.Is(err, hmerr.ErrCircuitBreakerOpen):
		return RPCOutcomeRejected
	case !rpcrel.IsWireFailure(ctx, err):
		return RPCOutcomeIgnored
	default:
		return RPCOutcomeFailed
	}
}

// InterfaceClient wraps a transport caller with the reliability stack.
// One instance per (central, interface) pair.
type InterfaceClient struct {
	cfg Config

	// ServiceRegistry implements the write-half of [payload.Source].
	// Service methods are registered in [New].
	payload.ServiceRegistry

	mu          sync.Mutex
	closed      bool
	enabled     bool            // mirrors Config.Enabled; runtime-mutable via Disable()
	stateWakers []chan struct{} // released on every state transition

	// sm is the single source of lifecycle-state truth. It is created in
	// [New]; its transition listener wakes the [WaitForState] waiters.
	// Callers that need the full state-machine API (TransitionTo, Reset,
	// FailureMessage, FailureReason, …) access it via [StateMachine].
	sm *ClientStateMachine

	// callbackMu protects the last-callback timestamp the central's
	// callback handler stamps on every inbound event.
	callbackMu     sync.Mutex
	lastCallbackAt time.Time

	// JSON-RPC session integration: the central wires
	// `clear_json_rpc_session` to a hub-coordinator hook that
	// re-issues Login on the next call. Stored as a function so the
	// wiring stays decoupled from the actual transport.
	clearJSONSessionFn func()

	// commandTracker is the last_value_send_tracker: tracks recently sent
	// command values for optimistic-update feedback. Constructed lazily on first
	// access via [CommandTracker()].
	commandTracker *reliability.CommandTracker

	// Atomic request counters mirroring
	// counters surfaced on the metrics aggregator. They are
	// incremented around every [Call] and read lock-free by the
	// metrics provider in interface_client_metrics.go.
	totalRequests   atomic.Int64
	pendingRequests atomic.Int64

	// failureMu guards lastFailureAt — written from the call hot
	// path on every error and read by the metrics provider.
	failureMu     sync.Mutex
	lastFailureAt time.Time

	// forcedAvailability stores the current forced-availability mode
	// requested by MarkAllDevicesForced. Coordinators query this to decide
	// what availability state to push to the device registry. Protected by mu.
	forcedAvailability ForcedAvailability

	// reconnectAttempts is incremented by the caller each time a reconnect
	// attempt fails and reset to zero on success. exposed via
	// ReconnectAttempts() / SetReconnectAttempts().
	reconnectAttempts int
}

// New constructs a client. Config.Supervision is required: every
// interface runs on the connection that supervises it.
func New(cfg Config) (*InterfaceClient, error) {
	if cfg.CentralName == "" {
		return nil, errors.New("client: Config.CentralName is required")
	}
	if cfg.Interface == "" {
		return nil, errors.New("client: Config.Interface is required")
	}
	if cfg.Caller == nil {
		return nil, errors.New("client: Config.Caller is required")
	}
	if cfg.Supervision == nil {
		return nil, errors.New("client: Config.Supervision is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if (cfg.Capabilities == backends.Capabilities{}) {
		cfg.Capabilities = backends.CapabilityFor(backends.KindFor(cfg.Interface))
	}
	// New always starts the client enabled. Callers that want a disabled
	// client call Disable() after construction. The Config.Enabled field
	// documents intent but the runtime kill-switch is the enabled field
	// on InterfaceClient.
	c := &InterfaceClient{
		cfg:     cfg,
		enabled: true,
		sm:      NewClientStateMachine(),
	}
	// The machine is the single source of state truth; its listener
	// wakes every WaitForState waiter on each successful transition.
	c.sm.AddOnStateChange(func(_, _ hmenum.ClientState) {
		c.wakeStateWaiters()
	})
	return c, nil
}

// wakeStateWaiters releases every goroutine blocked in [WaitForState].
// Called by the state machine's transition listener.
func (c *InterfaceClient) wakeStateWaiters() {
	c.mu.Lock()
	wakers := c.stateWakers
	c.stateWakers = nil
	c.mu.Unlock()
	for _, w := range wakers {
		close(w)
	}
}

// Capabilities returns the capability profile this client exposes.
func (c *InterfaceClient) Capabilities() backends.Capabilities {
	return c.cfg.Capabilities
}

// observeRPCOutcome reports one completed RPC to the configured hook.
// started is the instant the call entered the reliability stack; ctx is
// the caller's context, needed to tell a caller-cancelled call apart from
// a genuine wire failure — see [classifyRPCOutcome].
func (c *InterfaceClient) observeRPCOutcome(ctx context.Context, method string, started time.Time, err error) {
	hook := c.cfg.RPCOutcomeHook
	if hook == nil {
		return
	}
	hook(method, time.Since(started), classifyRPCOutcome(ctx, err))
}

// Call executes method/params through the reliability stack at priority.
//
// Every Call increments [TotalRequests] and [PendingRequests] (the latter
// is decremented when the stack returns). A read that joins an identical
// read already in flight is answered by that call and never reaches the
// transport; [MetricsExecutedRequests] subtracts those. Errors stamp
// [LastFailureTime] so the metrics aggregator can surface the most recent
// failure across a fleet of clients.
func (c *InterfaceClient) Call(
	ctx context.Context,
	method string,
	params []any,
	priority hmenum.CommandPriority,
) (any, error) {
	if err := c.admit(); err != nil {
		return nil, err
	}

	started := time.Now()
	c.totalRequests.Add(1)
	c.pendingRequests.Add(1)
	defer c.pendingRequests.Add(-1)

	callCtx, reached := withWireMark(withCallPriority(ctx, priority))
	out, err := c.cfg.Caller.Call(callCtx, method, params)
	switch {
	case err != nil:
		c.noteFailure()
	case reached.Load():
		// Once per logical call that reached the CCU, however many attempts
		// the retrier needed. A read that joined one in flight succeeded
		// too, but reported nothing of its own to the CCU.
		if hook := c.cfg.SessionRecorderHook; hook != nil {
			hook(rpcTypeLabel(c.cfg.BackendKind), method, params, out)
		}
	}
	c.observeRPCOutcome(ctx, method, started, err)
	return out, err
}

// admit refuses calls on a closed or disabled client.
func (c *InterfaceClient) admit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("client: closed")
	}
	if !c.enabled {
		return errors.New("client: disabled")
	}
	return nil
}

// noteFailure stamps the time of the most recent failed call.
func (c *InterfaceClient) noteFailure() {
	c.failureMu.Lock()
	c.lastFailureAt = time.Now()
	c.failureMu.Unlock()
}

// rpcTypeLabel names the transport the session-recorder hook is reporting
// on. CUxD is driven over BIN-RPC — the daemon runs its own BIN-RPC callback
// server for it, and its wiring records the trace under the BIN-RPC session
// type; every other backend flavour reaches the CCU over XML-RPC.
//
// The label is the hook's own spelling, not a session.RPCType value: this
// package does not import the store, so the wiring maps it.
func rpcTypeLabel(k backends.Kind) string {
	if k == backends.KindCUxD {
		return "bin-rpc"
	}
	return "xml-rpc"
}

// CallOrdered issues a read through the same reliability stack as [Call]
// but returns the reply as an order-preserving [orderedjson] value via the
// configured [OrderedCaller]. It exists for the device-definition export,
// which must reproduce the CCU's wire member order. Returns an error when
// no OrderedCaller is configured.
func (c *InterfaceClient) CallOrdered(
	ctx context.Context,
	method string,
	params []any,
	priority hmenum.CommandPriority,
) (any, error) {
	if err := c.admit(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	oc := c.cfg.OrderedCaller
	c.mu.Unlock()
	if oc == nil {
		return nil, fmt.Errorf("client: ordered calls unsupported on interface %s", c.cfg.Interface)
	}

	started := time.Now()
	c.totalRequests.Add(1)
	c.pendingRequests.Add(1)
	defer c.pendingRequests.Add(-1)

	result, err := oc.CallOrdered(withCallPriority(ctx, priority), method, params)
	if err != nil {
		c.noteFailure()
	}
	c.observeRPCOutcome(ctx, method, started, err)
	return result, err
}

// CircuitState reports the state of the circuit breaker guarding this
// client's calls; a connection without a reliability layer reports closed.
func (c *InterfaceClient) CircuitState() hmenum.CircuitState {
	st, ok := c.cfg.Supervision.CallStats()
	if !ok {
		return hmenum.CircuitStateClosed
	}
	return CircuitStateOf(st.Breaker.State)
}

// CallStats returns the counters of the reliability layer the
// interface's calls run through, and false when there are none.
func (c *InterfaceClient) CallStats() (rpcrel.Stats, bool) {
	return c.cfg.Supervision.CallStats()
}

// Close marks the client permanently stopped. Subsequent Call invocations
// return an error; the supervising connection owns the reliability layer
// and releases its waiting calls when it closes.
func (c *InterfaceClient) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	// Route the terminal transition through the state machine — the
	// single source of state truth; its listener wakes WaitForState
	// waiters. force: Close terminates the client from any state, and
	// the same-state no-op keeps a second Close silent.
	_ = c.sm.TransitionTo(hmenum.ClientStateStopping, "close", true, hmenum.FailureReasonNone)
	_ = c.sm.TransitionTo(hmenum.ClientStateStopped, "close", true, hmenum.FailureReasonNone)
}

// ClientState returns the current client state.
func (c *InterfaceClient) ClientState() hmenum.ClientState {
	return c.sm.State()
}

// SetState forces the client into state s, bypassing transition
// validation — a seam for tests and low-level orchestration. It
// delegates to the state machine (the single source of truth); the
// machine's listener unblocks every goroutine waiting in
// [WaitForState]. Prefer [TransitionTo] for coordinator-level
// transitions, which validates against the table.
func (c *InterfaceClient) SetState(s hmenum.ClientState) {
	_ = c.sm.TransitionTo(s, "set_state", true, hmenum.FailureReasonNone)
}

// WaitForState blocks until the client transitions to `target` or the context
// is cancelled. Returns nil on transition, ctx.Err() on timeout/cancel.
//
// Returns immediately when the state already matches.
func (c *InterfaceClient) WaitForState(ctx context.Context, target hmenum.ClientState) error {
	for {
		c.mu.Lock()
		w := make(chan struct{})
		c.stateWakers = append(c.stateWakers, w)
		c.mu.Unlock()
		// Check AFTER arming the waker: the state lives behind the
		// machine's own lock, so a check-then-arm order could miss a
		// transition firing in between (lost wakeup). A waker armed for
		// an already-reached target is released by the next transition.
		if c.sm.State() == target {
			return nil
		}
		select {
		case <-w:
			// loop back; state may have changed to target or to a
			// different non-target value (in which case we re-arm).
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Interface returns the wrapped interface tag.
func (c *InterfaceClient) Interface() hmenum.Interface { return c.cfg.Interface }

// CentralName returns the owning central's name.
func (c *InterfaceClient) CentralName() string { return c.cfg.CentralName }

// NotifyCallback stamps the last-callback timestamp. Called from the
// central's callback handler on every inbound event; the timestamp is
// reported as the state payload's last-callback time.
func (c *InterfaceClient) NotifyCallback() {
	c.callbackMu.Lock()
	c.lastCallbackAt = time.Now()
	c.callbackMu.Unlock()
}

// LastCallbackAt returns the timestamp of the most recent inbound
// event, or the zero time when no callback has been observed yet.
func (c *InterfaceClient) LastCallbackAt() time.Time {
	c.callbackMu.Lock()
	defer c.callbackMu.Unlock()
	return c.lastCallbackAt
}

// IsCallbackAlive reports whether the CCU still delivers callbacks to this
// interface. The supervising connection judges PONG and callback freshness
// itself and reports a silent interface as lost, which the client state
// then carries: FAILED and RECONNECTING answer false, every other state
// true.
func (c *InterfaceClient) IsCallbackAlive() bool {
	s := c.ClientState()
	return s != hmenum.ClientStateFailed && s != hmenum.ClientStateReconnecting
}

// SetClearJSONRPCSessionHook wires the function the central calls when
// the JSON-RPC session must be invalidated (e.g. after a 401 from the
// hub coordinator).
// Pass nil to remove the hook.
func (c *InterfaceClient) SetClearJSONRPCSessionHook(fn func()) {
	c.mu.Lock()
	c.clearJSONSessionFn = fn
	c.mu.Unlock()
}

// ClearJSONRPCSession invokes the registered hook (if any) so the
// hub coordinator can drop the cached session ID and re-login on the
// next request.
func (c *InterfaceClient) ClearJSONRPCSession() {
	c.mu.Lock()
	fn := c.clearJSONSessionFn
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// AllCircuitBreakersClosed reports whether every circuit breaker attached to
// this client is currently CLOSED (i.e. the circuit is healthy). Each
// InterfaceClient has exactly one breaker, so this is its state == CLOSED.
func (c *InterfaceClient) AllCircuitBreakersClosed() bool {
	return c.CircuitState() == hmenum.CircuitStateClosed
}

// IsInitialized reports whether the client has completed its initialization
// sequence (state ≥ INITIALIZED).
//
// A client is considered initialized once it has reached
// ClientStateInitialized or beyond (Connected, Reconnecting, …). CREATED and
// INITIALIZING states return false.
func (c *InterfaceClient) IsInitialized() bool {
	s := c.sm.State()
	switch s {
	case hmenum.ClientStateCreated, hmenum.ClientStateInitializing:
		return false
	default:
		return true
	}
}

// IsAvailable reports whether the current client state implies the interface
// can accept commands (CONNECTED or RECONNECTING).
func (c *InterfaceClient) IsAvailable() bool {
	s := c.sm.State()
	return s == hmenum.ClientStateConnected || s == hmenum.ClientStateReconnecting
}

// IsConnected reports whether the current client state is CONNECTED.
func (c *InterfaceClient) IsConnected() bool {
	s := c.sm.State()
	return s == hmenum.ClientStateConnected
}

// IsFailed reports whether the current client state is FAILED.
func (c *InterfaceClient) IsFailed() bool {
	s := c.sm.State()
	return s == hmenum.ClientStateFailed
}

// IsStopped reports whether the current client state is STOPPED.
func (c *InterfaceClient) IsStopped() bool {
	s := c.sm.State()
	return s == hmenum.ClientStateStopped
}

// CanReconnect reports whether the current state allows the recovery
// coordinator to initiate a reconnect cycle. Only DISCONNECTED and FAILED
// support reconnect.
func (c *InterfaceClient) CanReconnect() bool {
	s := c.sm.State()
	return s == hmenum.ClientStateDisconnected || s == hmenum.ClientStateFailed
}

// The virtual-remote ADDRESS datum (BidCoS-RF / BidCoS-Wir / HmIP-RCV-1) is
// deliberately NOT restated here. It has one home — internal/routingkey's
// virtualRemoteRoots, which feeds published unique ids and retained MQTT
// topics — and the MODEL axis (HM-RCV-50 / HMW-RCV-50 / HmIP-RCV-50) has
// another, in pkg/hmenum. A per-interface accessor used to live at this spot
// and disagreed with both: it returned the interface tag "HmIP-RF" where the
// firmware's HmIP virtual remote is addressed "HmIP-RCV-1", and it declared
// the wired interfaces to have no virtual remote although hs485d builds one.
// [TestHmCliClientHoldsNoVirtualRemoteAddressCopy] keeps it from returning.

// ---------------------------------------------------------------------------
// StateMachine — expose the validated state machine
// ---------------------------------------------------------------------------

// StateMachine returns the [ClientStateMachine] attached to this client. The
// state machine validates every transition against the canonical table and
// records failure metadata. North-bound adapters and the connection
// coordinator should drive state via [ClientStateMachine.TransitionTo]
// instead of the lower-level [SetState].
func (c *InterfaceClient) StateMachine() *ClientStateMachine {
	return c.sm
}

// ---------------------------------------------------------------------------
// FailureMessage / FailureReason delegates
// ---------------------------------------------------------------------------

// FailureMessage returns the human-readable failure description set by the
// last transition into the FAILED state, delegating to the embedded
// [ClientStateMachine]. Returns an empty string when no failure has occurred.
func (c *InterfaceClient) FailureMessage() string {
	return c.sm.FailureMessage()
}

// FailureReason returns the machine-readable failure category set by the last
// transition into the FAILED state, delegating to the embedded
// [ClientStateMachine]. Returns [hmenum.FailureReasonNone] when no failure
// has occurred.
func (c *InterfaceClient) FailureReason() hmenum.FailureReason {
	return c.sm.FailureReason()
}

// ---------------------------------------------------------------------------
// Enabled / Disable
// ---------------------------------------------------------------------------

// Enabled reports whether this client is administratively active. When false,
// [Call] returns an error immediately without reaching the transport. Default
// is true for all clients constructed via [New].
func (c *InterfaceClient) Enabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

// Disable marks the client as administratively disabled at runtime.
// Subsequent [Call] invocations return an error immediately. The client can
// be re-enabled by calling [Enable].
func (c *InterfaceClient) Disable() {
	c.mu.Lock()
	c.enabled = false
	c.mu.Unlock()
}

// Enable marks the client as administratively active again after a
// previous [Disable]. Safe to call concurrently. This is a openccu-loom
// addition.
func (c *InterfaceClient) Enable() {
	c.mu.Lock()
	c.enabled = true
	c.mu.Unlock()
}

// ---------------------------------------------------------------------------
// RPCServerTypeFor — computed RpcServerType from interface
// ---------------------------------------------------------------------------

// RPCServerType returns the callback server type required for this client's
// interface. CUxD uses BIN-RPC; all other CCU interfaces use XML-RPC.
// Interfaces without a callback server return [hmenum.RPCServerTypeNone].
func (c *InterfaceClient) RPCServerType() hmenum.RPCServerType {
	return RPCServerTypeForInterface(c.cfg.Interface)
}

// RPCServerTypeForInterface reports which callback server serves an
// interface's callbacks. It DERIVES the answer from pkg/hmenum rather than
// restating it: the datum lives there in two halves, and hmenum's own doc
// comment on [hmenum.InterfaceRPCServerType] instructs callers to combine
// them. The map answers [hmenum.RPCServerTypeNone] for CUxD because CUxD's
// callbacks are not served by the XML-RPC listener the map models; the flag
// that does model them is [hmenum.Interface.IsBINRPC], so it is consulted
// first. CUxD speaking BIN-RPC natively — with our own BIN-RPC callback
// server — is a deliberate divergence; see SPECIFICATION §8.5 and ADR 0002.
//
// Keeping this derived rather than switching over interface tags is what
// stops a second, silently drifting copy of the mapping from forming here.
// The guard for that is structural, not numeric:
// [TestW2CliRPCServerTypeKeepsNoLocalCopy] reads this function's AST and
// fails when it enumerates the interfaces itself.
// [TestHmCliRPCServerTypeForInterfaceDerivesFromHmenum] cannot see that — a
// local switch answers identically for every interface hmenum declares
// today, so it stays green with either implementation; what it pins is the
// value agreement with the two hmenum halves once they change.
//
// Nothing in the daemon calls this function or [InterfaceClient.RPCServerType]
// today (measured: the only non-test references are this file's own wrapper).
// The BIN-RPC/XML-RPC split the daemon actually executes runs through
// [hmenum.Interface.IsBINRPC] in internal/config/config.go, and the callback
// servers route by URL path and by interface_id in the envelope rather than
// by this type. Treat the function as the answer a future callback-server
// caller should reach for, not as evidence that one already does.
func RPCServerTypeForInterface(iface hmenum.Interface) hmenum.RPCServerType {
	if iface.IsBINRPC() {
		return hmenum.RPCServerTypeBINRPC
	}
	if t, ok := hmenum.InterfaceRPCServerType[iface]; ok {
		return t
	}
	return hmenum.RPCServerTypeNone
}

// ---------------------------------------------------------------------------
// TransitionTo / CanTransitionTo delegates on InterfaceClient
// ---------------------------------------------------------------------------

// TransitionTo delegates to the embedded [ClientStateMachine.TransitionTo].
// Keeps both the inline state field and the state machine in sync so callers
// that use [State] / [WaitForState] see the updated value. Prefer this over
// [SetState] for coordinator-level transitions — it validates the transition
// table and records failure metadata.
func (c *InterfaceClient) TransitionTo(
	target hmenum.ClientState,
	reason string,
	force bool,
	failureReason hmenum.FailureReason,
) error {
	return c.sm.TransitionTo(target, reason, force, failureReason)
}

// CanTransitionTo reports whether the state machine allows moving from its
// current state to target. Delegates to [ClientStateMachine.CanTransitionTo].
func (c *InterfaceClient) CanTransitionTo(target hmenum.ClientState) bool {
	return c.sm.CanTransitionTo(target)
}

// ---------------------------------------------------------------------------
// Version / Model properties on InterfaceClient
// ---------------------------------------------------------------------------

// GetVersion returns the software version string associated with this client.
// For XML-RPC interfaces this is the value returned by the getVersion call
// during backend detection. Empty string means the version has not been
// determined yet.
func (c *InterfaceClient) GetVersion() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.Version
}

// SetVersion updates the software version string. Coordinators call this
// after backend detection completes so that central-level aggregations
// (e.g. Unit collecting firmware versions across all clients) see
// the correct value.
//
// Mirrors the assignment to InterfaceClient._version that happens in
// Py:113-125).
func (c *InterfaceClient) SetVersion(v string) {
	c.mu.Lock()
	c.cfg.Version = v
	c.mu.Unlock()
}

// Model returns the backend model string for this client. This mirrors
// the Python reference implementation's InterfaceClient.model
// delegated property which reads backend.model (client/interface_client.py:194).
//
// The returned string matches the backend Kind string:
// - KindCCU → "ccu"
// - KindHomegear → "homegear"
// - KindCUxD → "cuxd"
func (c *InterfaceClient) Model() string {
	return c.cfg.BackendKind.String()
}

// ---------------------------------------------------------------------------
// ReconnectAttempts — counter owned by InterfaceClient
// ---------------------------------------------------------------------------

// ReconnectAttempts returns the number of failed reconnect attempts since
// the last successful reconnect (or since construction).
func (c *InterfaceClient) ReconnectAttempts() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reconnectAttempts
}

// SetReconnectAttempts updates the reconnect-attempt counter. The
// coordinator increments this on each failed attempt and resets it to 0
// on success.
func (c *InterfaceClient) SetReconnectAttempts(n int) {
	c.mu.Lock()
	c.reconnectAttempts = n
	c.mu.Unlock()
}

// IncrementReconnectAttempts atomically increments the reconnect-attempt
// counter and returns the new value. Convenience wrapper for the common
// error path in the reconnect loop.
func (c *InterfaceClient) IncrementReconnectAttempts() int {
	c.mu.Lock()
	c.reconnectAttempts++
	n := c.reconnectAttempts
	c.mu.Unlock()
	return n
}
