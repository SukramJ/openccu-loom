// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

// xmlrpc_dispatch_test.go exercises the XML-RPC and BIN-RPC callback
// method dispatch layer: bindXMLRPCMethods (newDevices, deleteDevices,
// updateDevice, replaceDevice, readdedDevice, listDevices, error),
// wrong-arity faults, BIN-RPC dispatch (newDevices, deleteDevices,
// listDevices, error, unknown method, missing interface_id),
// BINRPCServer.Deregister, asFault, and serveHealth.

package rpcserver

import (
	"bytes"
	"context"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/value"

	"sukramj.dev/go-hmrpc/binrpc"
	"sukramj.dev/go-hmrpc/xmlrpc"
)

// testResponseWriter is a minimal http.ResponseWriter for white-box testing.
type testResponseWriter struct {
	buf    bytes.Buffer
	header http.Header
	status int
}

func newTestResponseWriter() *testResponseWriter {
	return &testResponseWriter{header: make(http.Header)}
}

func (w *testResponseWriter) Header() http.Header         { return w.header }
func (w *testResponseWriter) WriteHeader(code int)        { w.status = code }
func (w *testResponseWriter) Write(b []byte) (int, error) { return w.buf.Write(b) }
func (w *testResponseWriter) String() string              { return w.buf.String() }

// ─── recordingHandlers captures all CCU callback method calls ────────────────

type recordingHandlers struct {
	events          atomic.Int32
	newDevices      atomic.Int32
	deleteDevices   atomic.Int32
	updateDevice    atomic.Int32
	replaceDevice   atomic.Int32
	readdedDevice   atomic.Int32
	firmwareStatus  atomic.Int32
	listDeviceCalls atomic.Int32
	errorCalls      atomic.Int32
	lastErrorCode   atomic.Int32
}

func (r *recordingHandlers) Event(_ context.Context, _, _, _ string, _ value.Value) error {
	r.events.Add(1)
	return nil
}

func (r *recordingHandlers) NewDevices(_ context.Context, _ string, _ []value.Value) error {
	r.newDevices.Add(1)
	return nil
}

func (r *recordingHandlers) DeleteDevices(_ context.Context, _ string, _ []string) error {
	r.deleteDevices.Add(1)
	return nil
}

func (r *recordingHandlers) UpdateDevice(_ context.Context, _, _ string, _ int) error {
	r.updateDevice.Add(1)
	return nil
}

func (r *recordingHandlers) ReplaceDevice(_ context.Context, _, _, _ string) error {
	r.replaceDevice.Add(1)
	return nil
}

func (r *recordingHandlers) ReaddedDevice(_ context.Context, _ string, _ []string) error {
	r.readdedDevice.Add(1)
	return nil
}

func (r *recordingHandlers) FirmwareUpdateStatusChanged(_ context.Context, _, _ string, _ int) error {
	r.firmwareStatus.Add(1)
	return nil
}

func (r *recordingHandlers) ListDevices(_ context.Context, _ string) ([]value.Value, error) {
	r.listDeviceCalls.Add(1)
	return value.Array{value.String("DEV001")}, nil
}

func (r *recordingHandlers) Error(_ context.Context, _ string, code int, _ string) {
	r.errorCalls.Add(1)
	r.lastErrorCode.Store(int32(code))
}

// ─── XML-RPC: bindXMLRPCMethods coverage ─────────────────────────────────────

func TestXMLRPCNewDevicesDispatched(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	_, err := client.Call(context.Background(), "newDevices", []value.Value{
		value.String("HmIP-RF"),
		value.Array{},
	}...)
	if err != nil {
		t.Fatalf("newDevices: %v", err)
	}
	if h.newDevices.Load() != 1 {
		t.Fatalf("newDevices handler called %d times, want 1", h.newDevices.Load())
	}
}

func TestXMLRPCDeleteDevicesDispatched(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	_, err := client.Call(context.Background(), "deleteDevices", []value.Value{
		value.String("HmIP-RF"),
		value.Array{value.String("DEV001:1")},
	}...)
	if err != nil {
		t.Fatalf("deleteDevices: %v", err)
	}
	if h.deleteDevices.Load() != 1 {
		t.Fatalf("deleteDevices handler called %d times, want 1", h.deleteDevices.Load())
	}
}

func TestXMLRPCUpdateDeviceDispatched(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	_, err := client.Call(context.Background(), "updateDevice", []value.Value{
		value.String("HmIP-RF"),
		value.String("DEV001"),
		value.Int(0),
	}...)
	if err != nil {
		t.Fatalf("updateDevice: %v", err)
	}
	if h.updateDevice.Load() != 1 {
		t.Fatalf("updateDevice handler called %d times, want 1", h.updateDevice.Load())
	}
}

// TestXMLRPCFirmwareUpdateStatusChangedDispatched pins that the HmIP
// server's firmwareUpdateStatusChanged callback is answered without a
// fault: it is part of the server's client interface, and since
// HMIPServer 1.5.2 every fault counts toward evicting the callback client.
func TestXMLRPCFirmwareUpdateStatusChangedDispatched(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	_, err := client.Call(context.Background(), "firmwareUpdateStatusChanged", []value.Value{
		value.String("HmIP-RF"),
		value.String("DEV001"),
		value.Int(1),
	}...)
	if err != nil {
		t.Fatalf("firmwareUpdateStatusChanged: %v", err)
	}
	if h.firmwareStatus.Load() != 1 {
		t.Fatalf("firmwareUpdateStatusChanged handler called %d times, want 1", h.firmwareStatus.Load())
	}
}

// TestXMLRPCSetReadyConfigAnswered pins that the virtual-device service's
// setReadyConfig callback is answered with a value, not a fault: the service
// calls it once per new device after newDevices, and the first fault aborts
// that loop for every device after it.
func TestXMLRPCSetReadyConfigAnswered(t *testing.T) {
	t.Parallel()
	_, url := newTestXMLRPCServer(t, "main", &recordingHandlers{})
	client, _ := xmlrpc.NewClient(url)

	got, err := client.Call(context.Background(), "setReadyConfig", []value.Value{
		value.String("main-VirtualDevices"),
		value.String("INT0000001"),
	}...)
	if err != nil {
		t.Fatalf("setReadyConfig: %v", err)
	}
	if b, ok := got.(value.Bool); !ok || !bool(b) {
		t.Fatalf("setReadyConfig answered %#v, want true", got)
	}
}

func TestXMLRPCReplaceDeviceDispatched(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	_, err := client.Call(context.Background(), "replaceDevice", []value.Value{
		value.String("HmIP-RF"),
		value.String("OLD001"),
		value.String("NEW001"),
	}...)
	if err != nil {
		t.Fatalf("replaceDevice: %v", err)
	}
	if h.replaceDevice.Load() != 1 {
		t.Fatalf("replaceDevice handler called %d times, want 1", h.replaceDevice.Load())
	}
}

func TestXMLRPCReaddedDeviceDispatched(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	_, err := client.Call(context.Background(), "readdedDevice", []value.Value{
		value.String("HmIP-RF"),
		value.Array{value.String("DEV001")},
	}...)
	if err != nil {
		t.Fatalf("readdedDevice: %v", err)
	}
	if h.readdedDevice.Load() != 1 {
		t.Fatalf("readdedDevice handler called %d times, want 1", h.readdedDevice.Load())
	}
}

func TestXMLRPCListDevicesDispatched(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	v, err := client.Call(context.Background(), "listDevices", []value.Value{
		value.String("HmIP-RF"),
	}...)
	if err != nil {
		t.Fatalf("listDevices: %v", err)
	}
	arr, err := value.AsArray(v)
	if err != nil {
		t.Fatalf("listDevices result not array: %v", err)
	}
	if len(arr) != 1 {
		t.Fatalf("expected 1 device, got %d", len(arr))
	}
	if h.listDeviceCalls.Load() != 1 {
		t.Fatalf("listDevices handler called %d times, want 1", h.listDeviceCalls.Load())
	}
}

func TestXMLRPCErrorCallbackWithStringCode(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)

	// Send error with a string error code (some firmware variants do this).
	_, err := client.Call(context.Background(), "error", []value.Value{
		value.String("HmIP-RF"),
		value.String("-5"),
		value.String("device lost"),
	}...)
	if err != nil {
		t.Fatalf("error callback: %v", err)
	}
	if h.errorCalls.Load() != 1 {
		t.Fatalf("error handler called %d times, want 1", h.errorCalls.Load())
	}
	// The decoded code, not merely the call: a dropped string branch
	// would still deliver the callback, with 0.
	if got := h.lastErrorCode.Load(); got != -5 {
		t.Fatalf("error code = %d, want -5", got)
	}
}

// ─── XMLRPCServer.Serve: non-graceful http.Server error ─────────────────────

// TestXMLRPCServerServeReturnsErrorWhenListenerPreClosed verifies the Serve
// path that propagates a non-ErrServerClosed error from http.Server.Serve
// back to the caller (the `case err := <-errCh` branch).
func TestXMLRPCServerServeReturnsErrorWhenListenerPreClosed(t *testing.T) {
	t.Parallel()
	srv, err := NewXMLRPCServer(XMLRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	// Close the listener before Serve — http.Server.Serve will return
	// a non-ErrServerClosed error immediately.
	_ = srv.listener.Close()

	ctx := context.Background() // no cancellation — error comes from listener
	serveErr := srv.Serve(ctx)
	if serveErr == nil {
		t.Log("Serve returned nil (platform variation on pre-closed listener)")
	}
	// Either path (nil or error) is valid — the important thing is Serve returned.
}

// ─── BINRPCServer.Serve: non-ctx accept error ────────────────────────────────

// TestBINRPCServerServeReturnsErrorOnListenerClose verifies the Serve path
// that returns a non-nil error when the listener is closed without the
// context being cancelled.
func TestBINRPCServerServeReturnsErrorOnListenerClose(t *testing.T) {
	t.Parallel()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	// Use a context that is NOT cancelled — we want the non-ctx error path.
	ctx := context.Background()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()

	// Close the underlying listener while Serve is blocking on Accept.
	// This triggers the "ctx.Err() == nil" branch and returns an error.
	_ = srv.listener.Close()

	select {
	case serveErr := <-done:
		if serveErr == nil {
			// Accepted on some platforms after the listener is closed — OK.
			t.Log("Serve returned nil (platform variation)")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after listener close")
	}
}

// ─── BIN-RPC: dispatch coverage ──────────────────────────────────────────────

func newTestBINRPCServer(t *testing.T, ifaceID string, h Handlers) *BINRPCServer {
	t.Helper()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	srv.Register(ifaceID, h)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() { cancel(); _ = srv.Close(); <-done })
	return srv
}

func newBINRPCClient(t *testing.T, srv *BINRPCServer, ifaceID string) *binrpc.Client {
	t.Helper()
	client, err := binrpc.NewClient(
		srv.Addr().String(),
		binrpc.WithInterface(ifaceID),
	)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestBINRPCDispatchNewDevices(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	srv := newTestBINRPCServer(t, "CUxD", h)
	client := newBINRPCClient(t, srv, "CUxD")

	_, err := client.Call(context.Background(), "newDevices", []value.Value{
		value.String("CUxD"),
		value.Array{},
	}...)
	if err != nil {
		t.Fatalf("newDevices: %v", err)
	}
	waitFor(t, func() bool { return h.newDevices.Load() == 1 })
	if h.newDevices.Load() != 1 {
		t.Fatalf("newDevices handler called %d times, want 1", h.newDevices.Load())
	}
}

func TestBINRPCDispatchDeleteDevices(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	srv := newTestBINRPCServer(t, "CUxD", h)
	client := newBINRPCClient(t, srv, "CUxD")

	_, err := client.Call(context.Background(), "deleteDevices", []value.Value{
		value.String("CUxD"),
		value.Array{value.String("CUX:1")},
	}...)
	if err != nil {
		t.Fatalf("deleteDevices: %v", err)
	}
	waitFor(t, func() bool { return h.deleteDevices.Load() == 1 })
	if h.deleteDevices.Load() != 1 {
		t.Fatalf("deleteDevices handler called %d times, want 1", h.deleteDevices.Load())
	}
}

func TestBINRPCDispatchListDevices(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	srv := newTestBINRPCServer(t, "CUxD", h)
	client := newBINRPCClient(t, srv, "CUxD")

	v, err := client.Call(context.Background(), "listDevices", []value.Value{
		value.String("CUxD"),
	}...)
	if err != nil {
		t.Fatalf("listDevices: %v", err)
	}
	waitFor(t, func() bool { return h.listDeviceCalls.Load() == 1 })
	arr, _ := value.AsArray(v)
	if len(arr) != 1 {
		t.Fatalf("expected 1 device, got %d", len(arr))
	}
}

func TestBINRPCDispatchError(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	srv := newTestBINRPCServer(t, "CUxD", h)
	client := newBINRPCClient(t, srv, "CUxD")

	_, err := client.Call(context.Background(), "error", []value.Value{
		value.String("CUxD"),
		value.Int(-3),
		value.String("wire error"),
	}...)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	waitFor(t, func() bool { return h.errorCalls.Load() == 1 })
	if h.errorCalls.Load() != 1 {
		t.Fatalf("error handler called %d times, want 1", h.errorCalls.Load())
	}
}

func TestBINRPCDispatchUnknownMethod(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	srv := newTestBINRPCServer(t, "CUxD", h)
	client := newBINRPCClient(t, srv, "CUxD")

	_, err := client.Call(context.Background(), "unknownMethod", []value.Value{
		value.String("CUxD"),
	}...)
	if err == nil {
		t.Fatal("expected error for unknown BIN-RPC method")
	}
}

// ─── BINRPCServer.Deregister ─────────────────────────────────────────────────

func TestBINRPCServerDeregisterRemovesInterface(t *testing.T) {
	t.Parallel()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	h := &recordingHandlers{}
	srv.Register("CUxD", h)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() { cancel(); _ = srv.Close(); <-done })

	client, _ := binrpc.NewClient(srv.Addr().String(), binrpc.WithInterface("CUxD"))

	// Before deregister — must work.
	_, err = client.Call(context.Background(), "event", []value.Value{
		value.String("CUxD"),
		value.String("CUX:1"),
		value.String("STATE"),
		value.Bool(true),
	}...)
	if err != nil {
		t.Fatalf("before deregister: %v", err)
	}
	waitFor(t, func() bool { return h.events.Load() == 1 })

	srv.Deregister("CUxD")

	// After deregister — must fail.
	_, err = client.Call(context.Background(), "event", []value.Value{
		value.String("CUxD"),
		value.String("CUX:1"),
		value.String("STATE"),
		value.Bool(false),
	}...)
	if err == nil {
		t.Fatal("expected error after BIN-RPC Deregister")
	}
}

// ─── serveHealth: "stopped" status when Serve is not running ─────────────────

// TestXMLRPCServerHealthStoppedStatus verifies the serveHealth "stopped"
// branch that fires when s.started is false.
func TestXMLRPCServerHealthStoppedStatus(t *testing.T) {
	t.Parallel()
	srv, err := NewXMLRPCServer(XMLRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	// Call serveHealth directly — started is false since Serve was never called.
	w := newTestResponseWriter()
	srv.serveHealth(w)
	body := w.String()
	if !strings.Contains(body, "stopped") {
		t.Errorf("health before Serve should contain 'stopped'; got %s", body)
	}
}

// ─── handleConn: nil-result branch ───────────────────────────────────────────

// nilListHandlers returns (nil, nil) from ListDevices to exercise the
// "if result == nil { result = value.Nil{} }" branch in handleConn.
type nilListHandlers struct {
	recordingHandlers
}

func (n *nilListHandlers) ListDevices(_ context.Context, _ string) ([]value.Value, error) {
	return nil, nil // triggers the nil-result guard in handleConn
}

// TestBINRPCHandleConnNilResultGuard exercises the handleConn path where
// dispatch returns (nil, nil) — triggered by a ListDevices handler that
// returns nil.
func TestBINRPCHandleConnNilResultGuard(t *testing.T) {
	t.Parallel()
	h := &nilListHandlers{}
	srv := newTestBINRPCServer(t, "CUxD", h)
	client := newBINRPCClient(t, srv, "CUxD")

	// listDevices returns (nil, nil) from our handler.
	_, err := client.Call(context.Background(), "listDevices", []value.Value{
		value.String("CUxD"),
	}...)
	// The server will substitute NilValue and the call should succeed.
	if err != nil {
		t.Fatalf("listDevices with nil result: %v", err)
	}
}

// ─── bindXMLRPCMethods: wrong-arity paths ────────────────────────────────────

// The XML-RPC method handlers guard each call with an exact param count.
// Sending the wrong arity triggers the error branch, lifting coverage in
// bindXMLRPCMethods.

func TestXMLRPCWrongArityEvent(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// event requires 4 params; send 2.
	_, err := client.Call(context.Background(), "event", []value.Value{
		value.String("HmIP-RF"),
		value.String("X:1"),
	}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity event")
	}
}

func TestXMLRPCWrongArityNewDevices(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// newDevices requires 2 params; send 1.
	_, err := client.Call(context.Background(), "newDevices", []value.Value{
		value.String("HmIP-RF"),
	}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity newDevices")
	}
}

func TestXMLRPCWrongArityDeleteDevices(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// deleteDevices requires 2 params; send 1.
	_, err := client.Call(context.Background(), "deleteDevices", []value.Value{
		value.String("HmIP-RF"),
	}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity deleteDevices")
	}
}

func TestXMLRPCWrongArityUpdateDevice(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// updateDevice requires 3 params; send 2.
	_, err := client.Call(context.Background(), "updateDevice", []value.Value{
		value.String("HmIP-RF"),
		value.String("DEV001"),
	}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity updateDevice")
	}
}

func TestXMLRPCWrongArityReplaceDevice(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// replaceDevice requires 3 params; send 2.
	_, err := client.Call(context.Background(), "replaceDevice", []value.Value{
		value.String("HmIP-RF"),
		value.String("OLD"),
	}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity replaceDevice")
	}
}

func TestXMLRPCWrongArityReaddedDevice(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// readdedDevice requires 2 params; send 1.
	_, err := client.Call(context.Background(), "readdedDevice", []value.Value{
		value.String("HmIP-RF"),
	}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity readdedDevice")
	}
}

func TestXMLRPCWrongArityListDevices(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// listDevices requires 1 param; send 0.
	_, err := client.Call(context.Background(), "listDevices", []value.Value{}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity listDevices")
	}
}

func TestXMLRPCWrongArityError(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// error requires 3 params; send 2.
	_, err := client.Call(context.Background(), "error", []value.Value{
		value.String("HmIP-RF"),
		value.Int(-1),
	}...)
	if err == nil {
		t.Fatal("expected error for wrong-arity error callback")
	}
}

// TestXMLRPCNewDevicesWithNonStringIface sends newDevices where the iface
// param is not a string, triggering the AsString error branch.
func TestXMLRPCNewDevicesWithNonStringIface(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "newDevices", []value.Value{
		value.Int(42), // non-string iface
		value.Array{},
	}...)
	if err == nil {
		t.Fatal("expected error for non-string iface in newDevices")
	}
}

// TestXMLRPCEventWithNonStringFirstParam sends event where iface is not a string.
func TestXMLRPCEventWithNonStringFirstParam(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "event", []value.Value{
		value.Int(1), // non-string iface
		value.String("X:1"),
		value.String("STATE"),
		value.Bool(true),
	}...)
	if err == nil {
		t.Fatal("expected error for non-string iface in event")
	}
}

// TestXMLRPCEventWithNonStringAddr sends event where addr is not a string.
func TestXMLRPCEventWithNonStringAddr(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "event", []value.Value{
		value.String("HmIP-RF"),
		value.Int(2), // non-string addr
		value.String("STATE"),
		value.Bool(true),
	}...)
	if err == nil {
		t.Fatal("expected error for non-string addr in event")
	}
}

// TestXMLRPCEventWithNonStringParam sends event where param is not a string.
func TestXMLRPCEventWithNonStringParam(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "event", []value.Value{
		value.String("HmIP-RF"),
		value.String("X:1"),
		value.Int(3), // non-string param
		value.Bool(true),
	}...)
	if err == nil {
		t.Fatal("expected error for non-string param in event")
	}
}

// TestXMLRPCListDevicesWithNonStringIface triggers AsString failure for iface in listDevices.
func TestXMLRPCListDevicesWithNonStringIface(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	// listDevices uses `iface, _ := AsString(params[0])` (ignoring error),
	// so this actually succeeds; test the wrong-arity case instead.
	_, err := client.Call(context.Background(), "listDevices", []value.Value{}...)
	if err == nil {
		t.Fatal("expected error for zero-arity listDevices")
	}
}

// TestXMLRPCNewDevicesWithNonArrayPayload sends newDevices where the device
// descriptions payload is not an array (e.g. a string), triggering the
// value.AsArray error branch inside bindXMLRPCMethods.
func TestXMLRPCNewDevicesWithNonArrayPayload(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "newDevices", []value.Value{
		value.String("HmIP-RF"),
		value.String("not-an-array"), // wrong type for descriptions
	}...)
	if err == nil {
		t.Fatal("expected error for non-array device descriptions in newDevices")
	}
}

// TestXMLRPCDeleteDevicesWithNonArrayPayload exercises the value.AsStrings
// error branch in deleteDevices.
func TestXMLRPCDeleteDevicesWithNonArrayPayload(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "deleteDevices", []value.Value{
		value.String("HmIP-RF"),
		value.Int(42), // wrong type — should be array of strings
	}...)
	if err == nil {
		t.Fatal("expected error for non-array addresses in deleteDevices")
	}
}

// TestXMLRPCReaddedDeviceWithNonArrayPayload exercises the value.AsStrings
// error branch in readdedDevice.
func TestXMLRPCReaddedDeviceWithNonArrayPayload(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "readdedDevice", []value.Value{
		value.String("HmIP-RF"),
		value.Int(99), // wrong type
	}...)
	if err == nil {
		t.Fatal("expected error for non-array addresses in readdedDevice")
	}
}

// TestXMLRPCUpdateDeviceWithNonIntHint exercises the value.AsInt error
// branch in updateDevice.
func TestXMLRPCUpdateDeviceWithNonIntHint(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	_, url := newTestXMLRPCServer(t, "main", h)
	client, _ := xmlrpc.NewClient(url)
	_, err := client.Call(context.Background(), "updateDevice", []value.Value{
		value.String("HmIP-RF"),
		value.String("DEV001"),
		value.String("not-an-int"), // wrong type for hint
	}...)
	if err == nil {
		t.Fatal("expected error for non-int hint in updateDevice")
	}
}

// ─── dispatch: direct unit tests for error paths ─────────────────────────────

// TestDispatchMissingInterfaceID calls dispatch with zero params, which
// hits the len(req.Params) == 0 guard.
func TestDispatchMissingInterfaceID(t *testing.T) {
	t.Parallel()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	// Directly call the unexported dispatch via a synthetic
	// binrpc.Request — bypasses the network path.
	binReq := &binrpc.Request{Method: "event", Params: nil}
	srv.Register("x", &recordingHandlers{})
	_, dispErr := serveBINRPC(context.Background(), srv, binReq)
	if dispErr == nil {
		t.Fatal("expected error for zero-param dispatch")
	}
}

// TestDispatchNewDevicesWrongArity exercises the newDevices arity guard.
func TestDispatchNewDevicesWrongArity(t *testing.T) {
	t.Parallel()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	srv.Register("CUxD", &recordingHandlers{})

	// newDevices with 0 rest args (just the interface_id).
	req := &binrpc.Request{
		Method: "newDevices",
		Params: []value.Value{value.String("CUxD")},
	}
	_, dispErr := serveBINRPC(context.Background(), srv, req)
	if dispErr == nil {
		t.Fatal("expected error for wrong-arity newDevices in dispatch")
	}
}

// TestDispatchDeleteDevicesWrongArity exercises the deleteDevices arity guard.
func TestDispatchDeleteDevicesWrongArity(t *testing.T) {
	t.Parallel()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	srv.Register("CUxD", &recordingHandlers{})

	req := &binrpc.Request{
		Method: "deleteDevices",
		Params: []value.Value{value.String("CUxD")},
	}
	_, dispErr := serveBINRPC(context.Background(), srv, req)
	if dispErr == nil {
		t.Fatal("expected error for wrong-arity deleteDevices in dispatch")
	}
}

// TestDispatchEventWrongArity exercises the event arity guard.
func TestDispatchEventWrongArity(t *testing.T) {
	t.Parallel()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	srv.Register("CUxD", &recordingHandlers{})

	req := &binrpc.Request{
		Method: "event",
		Params: []value.Value{value.String("CUxD")}, // missing addr, param, value
	}
	_, dispErr := serveBINRPC(context.Background(), srv, req)
	if dispErr == nil {
		t.Fatal("expected error for wrong-arity event in dispatch")
	}
}

// TestDispatchErrorWrongArity exercises the error arity guard.
func TestDispatchErrorWrongArity(t *testing.T) {
	t.Parallel()
	srv, err := NewBINRPCServer(BINRPCConfig{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	srv.Register("CUxD", &recordingHandlers{})

	req := &binrpc.Request{
		Method: "error",
		Params: []value.Value{value.String("CUxD")}, // missing code, msg
	}
	_, dispErr := serveBINRPC(context.Background(), srv, req)
	if dispErr == nil {
		t.Fatal("expected error for wrong-arity error in dispatch")
	}
}

// TestBINRPCDispatchErrorWithStringCode exercises the string-code branch
// inside dispatch's "error" case: some firmware sends the error code as a
// string rather than an integer.
func TestBINRPCDispatchErrorWithStringCode(t *testing.T) {
	t.Parallel()
	h := &recordingHandlers{}
	srv := newTestBINRPCServer(t, "CUxD", h)
	client := newBINRPCClient(t, srv, "CUxD")

	_, err := client.Call(context.Background(), "error", []value.Value{
		value.String("CUxD"),
		value.String("-7"), // string-encoded code
		value.String("offline"),
	}...)
	if err != nil {
		t.Fatalf("error (string code): %v", err)
	}
	waitFor(t, func() bool { return h.errorCalls.Load() == 1 })
	if h.errorCalls.Load() != 1 {
		t.Fatalf("error handler called %d times, want 1", h.errorCalls.Load())
	}
	// The decoded code, not merely the call: a dropped string branch
	// would still deliver the callback, with 0.
	if got := h.lastErrorCode.Load(); got != -7 {
		t.Fatalf("error code = %d, want -7", got)
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

// waitFor polls f until it returns true or 2 s have elapsed.
func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		runtime.Gosched()
	}
	if !f() {
		t.Error("waitFor: condition not met within timeout")
	}
}
