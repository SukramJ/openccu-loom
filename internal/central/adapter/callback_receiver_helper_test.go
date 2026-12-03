// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

import (
	"testing"

	"sukramj.dev/go-hmrpc/receiver"
)

// newTestReceiver binds and starts a callback receiver on loopback with
// OS-picked ports, the shape the daemon builds, and closes it at the end of
// the test. xml and bin select the listeners.
func newTestReceiver(t *testing.T, xml, bin bool) *receiver.Receiver {
	t.Helper()
	cfg := receiver.Config{AdvertisedHost: "127.0.0.1"}
	if xml {
		cfg.XMLRPC = &receiver.Listen{Host: "127.0.0.1"}
	}
	if bin {
		cfg.BINRPC = &receiver.Listen{Host: "127.0.0.1"}
	}
	r, err := receiver.New(cfg)
	if err != nil {
		t.Fatalf("receiver.New: %v", err)
	}
	if err := r.Start(t.Context()); err != nil {
		t.Fatalf("receiver.Start: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}
