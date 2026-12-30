// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package webhook

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestARedirectIsNoDelivery pins that a redirect counts as a failed delivery.
// The page behind it would be asked without the event and answer 200.
func TestARedirectIsNoDelivery(t *testing.T) {
	t.Parallel()
	for _, status := range []int{301, 302, 303, 307, 308} {
		elsewhere := 0
		mux := http.NewServeMux()
		mux.Handle("/hook", http.RedirectHandler("/page", status))
		mux.HandleFunc("/page", func(http.ResponseWriter, *http.Request) { elsewhere++ })
		srv := httptest.NewServer(mux)
		o := NewOutbound(makeRegistry(t), config.NorthWebhook{Enabled: true, URL: srv.URL + "/hook"}, slog.New(slog.DiscardHandler))
		if err := o.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		o.deliver(delivery{event: "alarm.triggered", body: []byte("{}")})
		_ = o.Stop(t.Context())
		srv.Close()
		if o.Failed() != 1 || elsewhere != 0 {
			t.Errorf("%d: Failed() = %d, %d requests at the new address, want 1 and 0", status, o.Failed(), elsewhere)
		}
	}
}
