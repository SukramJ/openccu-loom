// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package httpx

import (
	"net/http"
	"testing"
	"time"
)

// TestDirectClientUsesNoProxy pins the one difference to [NewClient].
func TestDirectClientUsesNoProxy(t *testing.T) {
	t.Parallel()
	direct, ok := NewDirectClient(time.Second).Transport.(*http.Transport)
	if !ok || direct.Proxy != nil {
		t.Errorf("direct client: transport %T with a proxy function", direct)
	}
	if usual := NewTransport(); usual.Proxy == nil {
		t.Error("NewTransport lost the proxy of the environment")
	}
}
