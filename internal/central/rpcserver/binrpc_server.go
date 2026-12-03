// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package rpcserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/binrpc"
	"sukramj.dev/go-hmrpc/callback"
	"sukramj.dev/go-hmrpc/value"
)

// BINRPCServer hosts the shared BIN-RPC TCP callback listener. The wire
// protocol is go-hmrpc's [binrpc.Server]; this type keeps what is Loom's:
// routing by the first argument of every call — the interface_id — to the
// [Handlers] of the central that registered it, the peer allowlist and
// the callback metrics.
type BINRPCServer struct {
	logger   *slog.Logger
	listener net.Listener
	srv      *binrpc.Server

	mu     sync.RWMutex
	routes map[string]*hmrpc.Mux // interface_id → the central's callback mux

	metrics CallbackObserver
}

// BINRPCConfig configures [NewBINRPCServer].
type BINRPCConfig struct {
	// Addr is the listen address ("host:port"). Required.
	Addr string
	// IOTimeout bounds every read and write on a connection. Zero means
	// 15 s.
	IOTimeout time.Duration
	// Logger receives listener diagnostics. Nil means slog.Default().
	Logger *slog.Logger

	// PortRange, when set, binds the first free port of the range instead
	// of Addr's port.
	PortRange *PortRange

	// PeerAllowlist is an optional source-IP filter, resolved per
	// connection. Nil accepts every peer.
	PeerAllowlist PeerAllowlist

	// MaxConnections caps the concurrent connections. Zero means no cap.
	MaxConnections int

	// Metrics observes every routed callback.
	Metrics CallbackObserver
}

// NewBINRPCServer binds the listener; Serve starts accepting.
func NewBINRPCServer(cfg BINRPCConfig) (*BINRPCServer, error) {
	if cfg.Addr == "" {
		return nil, errors.New("rpcserver: BINRPCConfig.Addr is required")
	}
	ln, err := bindAddr(cfg.Addr, cfg.PortRange)
	if err != nil {
		return nil, fmt.Errorf("rpcserver: binrpc listen %s: %w", cfg.Addr, err)
	}
	ln = limitListener(ln, cfg.MaxConnections)
	s := newBINRPCServerOn(ln, cfg.Logger, cfg.IOTimeout, cfg.PeerAllowlist)
	s.metrics = cfg.Metrics
	return s, nil
}

func newBINRPCServerOn(ln net.Listener, logger *slog.Logger, ioTimeout time.Duration, allow PeerAllowlist) *BINRPCServer {
	if logger == nil {
		logger = slog.Default()
	}
	if ioTimeout <= 0 {
		ioTimeout = 15 * time.Second
	}
	s := &BINRPCServer{
		logger:   logger,
		listener: ln,
		routes:   make(map[string]*hmrpc.Mux),
	}
	s.srv = binrpc.NewServer(
		s,
		binrpc.WithServerIOTimeout(ioTimeout),
		binrpc.WithLogger(logger),
		binrpc.WithPeerFilter(func(a net.Addr) bool { return peerAllowed(allow, a) }),
	)
	return s
}

// Addr returns the effective listen address, the bound port included.
func (s *BINRPCServer) Addr() net.Addr { return s.listener.Addr() }

// ActiveTasksCount reports the connections being served right now.
func (s *BINRPCServer) ActiveTasksCount() int64 { return s.srv.ActiveConnections() }

// Register routes the callbacks carrying interfaceID to h.
func (s *BINRPCServer) Register(interfaceID string, h Handlers) {
	mux := callback.NewMux(h)
	s.mu.Lock()
	s.routes[interfaceID] = mux
	s.mu.Unlock()
}

// Deregister removes the route of interfaceID.
func (s *BINRPCServer) Deregister(interfaceID string) {
	s.mu.Lock()
	delete(s.routes, interfaceID)
	s.mu.Unlock()
}

// Serve accepts connections until ctx ends or Close is called. It returns
// nil on a regular stop, after every connection has finished.
func (s *BINRPCServer) Serve(ctx context.Context) error {
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.srv.Close()
		case <-stop:
		}
	}()
	err := s.srv.Serve(s.listener)
	// A cancelled ctx is a regular stop even when the listener closed
	// before the server noticed the shutdown, so Accept reported the
	// closed listener instead of ErrServerClosed.
	if errors.Is(err, binrpc.ErrServerClosed) || ctx.Err() != nil {
		_ = s.srv.Close()
		return nil
	}
	if err != nil {
		_ = s.srv.Close()
		return fmt.Errorf("rpcserver: %w", err)
	}
	return nil
}

// Close stops the listener and waits for every connection to finish.
func (s *BINRPCServer) Close() error {
	err := s.srv.Close()
	_ = s.listener.Close()
	return err
}

// BINRPCSupportedMethods lists every callback method the BIN-RPC listener
// dispatches, sorted. It is what `system.listMethods` answers, and every
// entry is routable: the list is read off the same callback mux each
// route is served by. `TestBINRPCListedMethodsAreDispatchable` holds the
// two sides together.
func BINRPCSupportedMethods() []string {
	names := callback.NewMux(nil).Methods()
	slices.Sort(names)
	return names
}

// ServeRPC implements [hmrpc.Handler]: it is what the binrpc.Server
// dispatches every decoded request to.
func (s *BINRPCServer) ServeRPC(ctx context.Context, method string, params []value.Value) (value.Value, error) {
	if method == "system.multicall" {
		return s.dispatchMulticall(ctx, params)
	}
	return s.dispatch(ctx, method, params)
}

// dispatchMulticall unwraps a system.multicall envelope and routes each
// sub-call on its own, returning one result per sub-call.
//
// CUxD batches its callbacks this way: even a single event arrives as
// `system.multicall([{methodName: "event", params: [interface_id, address,
// parameter, value]}])`, never as a bare `event` call. The envelope cannot
// be handed to one route's mux, because the sub-calls of one batch carry
// their own interface ids.
//
// Per the XML-RPC multicall convention a successful sub-call contributes a
// one-element array holding its result, and a failed one contributes a fault
// struct, so that one broken sub-call cannot discard the whole batch.
func (s *BINRPCServer) dispatchMulticall(ctx context.Context, params []value.Value) (value.Value, error) {
	if len(params) != 1 {
		return nil, fmt.Errorf("binrpc system.multicall: expected 1 param, got %d", len(params))
	}
	calls, err := value.AsArray(params[0])
	if err != nil {
		return nil, fmt.Errorf("binrpc system.multicall: %w", err)
	}
	results := make(value.Array, 0, len(calls))
	for i, call := range calls {
		method, subParams, err := multicallEntry(call)
		if err != nil {
			return nil, fmt.Errorf("binrpc system.multicall call %d: %w", i, err)
		}
		res, err := s.dispatch(ctx, method, subParams)
		if err != nil {
			results = append(results, faultStruct(hmrpc.FaultFrom(err)))
			continue
		}
		if res == nil {
			res = value.Nil{}
		}
		results = append(results, value.Array{res})
	}
	return results, nil
}

// multicallEntry reads one {methodName, params} struct of a multicall.
func multicallEntry(call value.Value) (string, []value.Value, error) {
	st, err := value.AsStruct(call)
	if err != nil {
		return "", nil, err
	}
	var (
		method    string
		subParams []value.Value
		haveName  bool
	)
	for _, m := range st.Members {
		switch m.Name {
		case "methodName":
			name, err := value.AsString(m.Value)
			if err != nil {
				return "", nil, fmt.Errorf("methodName: %w", err)
			}
			method, haveName = name, true
		case "params":
			arr, err := value.AsArray(m.Value)
			if err != nil {
				return "", nil, fmt.Errorf("params: %w", err)
			}
			subParams = arr
		}
	}
	if !haveName {
		return "", nil, errors.New("missing methodName")
	}
	return method, subParams, nil
}

// faultStruct is the multicall form of a failed sub-call.
func faultStruct(f *hmrpc.Fault) value.Struct {
	return value.Struct{Members: []value.Member{
		{Name: "faultCode", Value: value.Int(f.Code)}, //nolint:gosec // fault codes are small constants
		{Name: "faultString", Value: value.String(f.Message)},
	}}
}

// dispatch routes one call and records it in the callback metrics.
func (s *BINRPCServer) dispatch(ctx context.Context, method string, params []value.Value) (value.Value, error) {
	mux, routeKey := s.route(method, params)
	finish := observeCallbackStart(s.metrics, routeKey)
	val, err := s.dispatchCall(ctx, mux, method, params)
	finish(err != nil)
	if err != nil {
		fault := hmrpc.FaultFrom(err)
		s.logger.Warn("binrpc callback: method returned fault",
			slog.String("method", method),
			slog.Int("code", int(fault.Code)),
			slog.String("message", fault.Message))
	}
	return val, err
}

// route finds the mux of the call's interface id. The route key is empty
// for system.listMethods and for an id no central registered.
func (s *BINRPCServer) route(method string, params []value.Value) (mux *hmrpc.Mux, id string) {
	if method == "system.listMethods" || len(params) == 0 {
		return nil, ""
	}
	id, err := value.AsString(params[0])
	if err != nil {
		return nil, ""
	}
	s.mu.RLock()
	mux = s.routes[id]
	s.mu.RUnlock()
	if mux == nil {
		return nil, ""
	}
	return mux, id
}

func (s *BINRPCServer) dispatchCall(ctx context.Context, mux *hmrpc.Mux, method string, params []value.Value) (value.Value, error) {
	if method == "system.listMethods" {
		names := BINRPCSupportedMethods()
		out := make(value.Array, 0, len(names))
		for _, n := range names {
			out = append(out, value.String(n))
		}
		return out, nil
	}
	if len(params) == 0 {
		return nil, fmt.Errorf("binrpc %s: missing interface_id param", method)
	}
	ifaceID, err := value.AsString(params[0])
	if err != nil {
		return nil, fmt.Errorf("binrpc %s: first arg must be interface_id: %w", method, err)
	}
	if mux == nil {
		return nil, fmt.Errorf("binrpc %s: %w: %s", method, ErrNoHandlers, ifaceID)
	}
	return mux.ServeRPC(ctx, method, params)
}
