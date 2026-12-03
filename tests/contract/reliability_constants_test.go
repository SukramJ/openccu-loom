// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package contract

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmreliability"
)

// Pin the reliability invariants flagged as load-bearing by the
// algorithmic-pitfalls review. Each test states one behaviour; the
// underlying constant is verified indirectly so the internal tuning
// fields stay private.

func TestCircuitBreakerNeedsTwoSuccessesToClose(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Only the failure threshold and the open timeout are shortened; the
		// number of successes that close the breaker is the default the
		// daemon runs with.
		cb := rpcrel.NewBreaker(rpcrel.BreakerConfig{
			FailureThreshold: 1,
			OpenTimeout:      time.Millisecond,
		})
		ctx := context.Background()

		_ = cb.Do(ctx, rpcrel.PriorityLow, func(context.Context) error { return hmrpc.ErrNoConnection })
		if cb.State() != rpcrel.StateOpen {
			t.Fatalf("breaker did not open: %s", cb.State())
		}

		synctest.Sleep(2 * time.Millisecond)
		if err := cb.Do(ctx, rpcrel.PriorityLow, func(context.Context) error { return nil }); err != nil {
			t.Fatalf("first half-open success returned err=%v", err)
		}
		if got := cb.State(); got == rpcrel.StateClosed {
			t.Fatalf("breaker closed after only ONE success, want half-open; got %s", got)
		}

		if err := cb.Do(ctx, rpcrel.PriorityLow, func(context.Context) error { return nil }); err != nil {
			t.Fatalf("second success returned err=%v", err)
		}
		if got := cb.State(); got != rpcrel.StateClosed {
			t.Fatalf("breaker did not close after two successes: %s", got)
		}
	})
}

// TestXMLRPCFaultCodeValues pins the wire-level CCU fault codes the
// retry layer treats as retryable. Drift here breaks duty-cycle and
// transmission-pending handling silently.
func TestXMLRPCFaultCodeValues(t *testing.T) {
	t.Parallel()
	cases := map[hmerr.XMLRPCFaultCode]int{
		hmerr.XMLRPCFaultGeneral:              -1,
		hmerr.XMLRPCFaultUnknownDevice:        -2,
		hmerr.XMLRPCFaultUnknownParamset:      -3,
		hmerr.XMLRPCFaultAddressExpected:      -4,
		hmerr.XMLRPCFaultInvalidParameter:     -5,
		hmerr.XMLRPCFaultOperationUnsupported: -6,
		hmerr.XMLRPCFaultUpdateNotPossible:    -7,
		hmerr.XMLRPCFaultDutyCycle:            -8,
		hmerr.XMLRPCFaultDeviceOutOfRange:     -9,
		hmerr.XMLRPCFaultTransmissionPending:  -10,
	}
	for code, want := range cases {
		if int(code) != want {
			t.Errorf("%v = %d, want %d", code, int(code), want)
		}
	}
}

// TestXMLRPCFaultCodeRetryability pins the retry classifier in both
// directions: the four codes describing a condition that can pass are
// retryable, and every other catalogue code is not.
//
// The positive half alone was not enough. It listed exactly these four
// and stayed green while the implementation carried a fifth — -2, under
// a meaning nothing in the daemon produced — so a permanent failure was
// retried through the whole backoff with a contract test watching.
func TestXMLRPCFaultCodeRetryability(t *testing.T) {
	t.Parallel()
	retryable := []hmerr.XMLRPCFaultCode{
		hmerr.XMLRPCFaultGeneral,
		hmerr.XMLRPCFaultDutyCycle,
		hmerr.XMLRPCFaultDeviceOutOfRange,
		hmerr.XMLRPCFaultTransmissionPending,
	}
	for _, c := range retryable {
		if !hmerr.IsRetryableFaultCode(c) {
			t.Errorf("%v must be retryable", c)
		}
	}
	permanent := []hmerr.XMLRPCFaultCode{
		hmerr.XMLRPCFaultUnknownDevice,
		hmerr.XMLRPCFaultUnknownParamset,
		hmerr.XMLRPCFaultAddressExpected,
		hmerr.XMLRPCFaultInvalidParameter,
		hmerr.XMLRPCFaultOperationUnsupported,
		hmerr.XMLRPCFaultUpdateNotPossible,
	}
	for _, c := range permanent {
		if hmerr.IsRetryableFaultCode(c) {
			t.Errorf("%v (%d) must not be retryable — the condition it names cannot pass "+
				"between attempts, so every repeat spends duty cycle for nothing", c, int(c))
		}
	}
}

// TestConfigSchemaCommandRetryInitialDelayDefaultMatchesReliabilityStack
// pins the SPA-facing placeholder for `reliability.command_retry_initial_delay`
// against the constant it actually falls back to. The two drifted before: the
// schema advertised 250ms while the retrier's fallback for an unset value
// resolved to [hmreliability.RetryInitialBackoff], a production-hardened 2s
// (today go-hmrpc's default, kept by reliabilityPolicy in
// internal/central/adapter for a non-positive override) — so an
// operator who read the hint and typed "2s" believing they were making the
// retrier 8x gentler changed nothing at all.
func TestConfigSchemaCommandRetryInitialDelayDefaultMatchesReliabilityStack(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/schema", http.NoBody)
	w := httptest.NewRecorder()
	handlers.GetConfigSchema().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("schema endpoint returned %d", w.Code)
	}
	var resp struct {
		Fields []struct {
			Path    string `json:"path"`
			Default any    `json:"default"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("schema response is not JSON: %v", err)
	}

	want := float64(hmreliability.RetryInitialBackoff.Nanoseconds())
	for _, f := range resp.Fields {
		if f.Path != "reliability.command_retry_initial_delay" {
			continue
		}
		got, ok := f.Default.(float64)
		if !ok || got != want {
			t.Errorf("schema default for %s = %v, want %v ns (hmreliability.RetryInitialBackoff = %s)",
				f.Path, f.Default, want, hmreliability.RetryInitialBackoff)
		}
		return
	}
	t.Fatal("reliability.command_retry_initial_delay not found in schema")
}

func TestCircuitBreakerHalfOpenFailReopens(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cb := rpcrel.NewBreaker(rpcrel.BreakerConfig{
			FailureThreshold: 1,
			OpenTimeout:      time.Millisecond,
		})
		ctx := context.Background()
		_ = cb.Do(ctx, rpcrel.PriorityLow, func(context.Context) error { return hmrpc.ErrNoConnection })
		synctest.Sleep(2 * time.Millisecond)
		_ = cb.Do(ctx, rpcrel.PriorityLow, func(context.Context) error { return hmrpc.ErrNoConnection })
		if got := cb.State(); got != rpcrel.StateOpen {
			t.Fatalf("breaker must re-open after a half-open failure: %s", got)
		}
	})
}
