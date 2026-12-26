// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"
	"errors"
	"sync"
	"testing"

	"sukramj.dev/go-hmrpc"
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

type writeLog struct {
	mu    sync.Mutex
	calls []WriteCall
	ctxs  []context.Context
}

func (l *writeLog) hook(ctx context.Context, w WriteCall) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, w)
	l.ctxs = append(l.ctxs, ctx)
}

type ctxProbeKey struct{}

// TestWriteHookSeesEveryWriteOnce pins the write hook's contract: one call
// per setValue or putParamset with the wire parameters, the error and the
// caller's context; nothing for a read.
func TestWriteHookSeesEveryWriteOnce(t *testing.T) {
	fault := &hmrpc.Fault{Code: -2, Message: "Unknown instance"}
	caller, rel := guardedCaller(func(_ context.Context, method string, _ []any) (any, error) {
		if method == "putParamset" {
			return nil, fault
		}
		return "", nil
	}, rpcrel.WithPolicy(fastPolicy()))
	var log writeLog
	c, err := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceBidCosRF,
		Caller:      caller,
		Supervision: stackSupervision{rel},
		WriteHook:   log.hook,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), ctxProbeKey{}, "probe")
	if _, err := c.Call(ctx, "getValue", []any{"ABC:1", "STATE"}, hmenum.CommandPriorityHigh); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(ctx, "setValue", []any{"ABC:1", "STATE", true}, hmenum.CommandPriorityHigh); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(ctx, "putParamset", []any{"ABC:1", "MASTER", map[string]any{"X": 1}}, hmenum.CommandPriorityHigh); err == nil {
		t.Fatal("putParamset: want the fault")
	}

	if len(log.calls) != 2 {
		t.Fatalf("hook calls = %d, want 2 (setValue, putParamset; no read)", len(log.calls))
	}
	if got := log.calls[0]; got.Method != "setValue" || got.Err != nil || len(got.Params) != 3 || got.Params[0] != "ABC:1" {
		t.Errorf("setValue call = %+v", got)
	}
	var f *hmrpc.Fault
	if got := log.calls[1]; got.Method != "putParamset" || !errors.As(got.Err, &f) || f.Code != -2 {
		t.Errorf("putParamset call = %+v, want fault -2", got)
	}
	for i, hctx := range log.ctxs {
		if hctx.Value(ctxProbeKey{}) != "probe" {
			t.Errorf("call %d: hook did not get the caller's context", i)
		}
	}
}

// TestWriteHookSeesAWriteRefusedBeforeTheWire pins that a write the client
// refuses (disabled) still reaches the hook, with the refusal as its error.
func TestWriteHookSeesAWriteRefusedBeforeTheWire(t *testing.T) {
	caller, rel := guardedCaller(func(context.Context, string, []any) (any, error) {
		return "", nil
	}, rpcrel.WithPolicy(fastPolicy()))
	var log writeLog
	c, err := New(Config{
		CentralName: "main",
		Interface:   hmenum.InterfaceBidCosRF,
		Caller:      caller,
		Supervision: stackSupervision{rel},
		WriteHook:   log.hook,
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Disable()
	if _, err := c.Call(context.Background(), "setValue", []any{"ABC:1", "STATE", true}, hmenum.CommandPriorityHigh); err == nil {
		t.Fatal("want the refusal")
	}
	if len(log.calls) != 1 || log.calls[0].Err == nil {
		t.Fatalf("hook calls = %+v, want one with the refusal", log.calls)
	}
}
