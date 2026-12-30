// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/north/rest/middleware"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
)

// alphaHoldsABC answers for a daemon with the centrals alpha and beta, of
// which only alpha holds the device ABC.
type alphaHoldsABC struct{}

func (alphaHoldsABC) HoldsDevice(central, address string) (known, holds bool) {
	return central == "alpha" || central == "beta", central == "alpha" && strings.HasPrefix(address, "ABC")
}

// scopeRecordingWriter records the central a write was bound to.
type scopeRecordingWriter struct {
	calls   int
	central string
}

func (w *scopeRecordingWriter) SetValue(ctx context.Context, _ string, _ hmenum.Parameter, _ any, _ hmenum.CommandPriority) error {
	w.calls++
	w.central, _ = hmreqctx.CentralScope(ctx)
	return nil
}

// TestWebhookInboundValue_Central pins that a central in the body decides
// which CCU the write goes to: one that is unknown or does not hold the
// device refuses it, because addresses are not unique across CCUs.
func TestWebhookInboundValue_Central(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		central string
		loc     middleware.DeviceCentralLocator
		want    int
	}{
		"absent":              {"", alphaHoldsABC{}, http.StatusAccepted},
		"holds the device":    {"alpha", alphaHoldsABC{}, http.StatusAccepted},
		"other central":       {"beta", alphaHoldsABC{}, http.StatusBadRequest},
		"unknown central":     {"gamma", alphaHoldsABC{}, http.StatusBadRequest},
		"no locator, named":   {"alpha", nil, http.StatusServiceUnavailable},
		"no locator, unnamed": {"", nil, http.StatusAccepted},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			writer := &scopeRecordingWriter{}
			body := `{"central":"` + tc.central + `","address":"ABC:1","parameter":"STATE","value":true}`
			w := httptest.NewRecorder()
			WebhookInboundValue(writer, tc.loc, nil).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if wrote := writer.calls == 1; wrote != (tc.want == http.StatusAccepted) {
				t.Errorf("%d writes on status %d", writer.calls, w.Code)
			}
			if writer.calls == 1 && writer.central != tc.central {
				t.Errorf("write bound to central %q, want %q", writer.central, tc.central)
			}
		})
	}
}
