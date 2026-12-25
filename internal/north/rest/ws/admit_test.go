// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// TestConnectionOutlivesACredentialItReplaced ends the credential a
// connection was opened with, once while the connection still relies on it
// and once after an in-band reauth has given it another.
func TestConnectionOutlivesACredentialItReplaced(t *testing.T) {
	t.Parallel()
	for name, replaced := range map[string]bool{"relies on it": false, "replaced it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server, peer := net.Pipe()
			t.Cleanup(func() { _ = server.Close(); _ = peer.Close() })
			hub := NewHub()
			c := newClient(server, bufio.NewReader(server), bufio.NewWriter(server), hub, slog.New(slog.DiscardHandler))
			c.SetIdentity(auth.Identity{Subject: "markus", Scheme: auth.SchemeSession, Role: auth.RoleAdmin})
			ctx, end := context.WithCancel(t.Context())
			leave := hub.admit(ctx, c)
			defer leave()
			if replaced {
				c.SetIdentity(auth.Identity{Subject: "markus", Scheme: auth.SchemeBearer, Role: auth.RoleAdmin, TokenID: "fp"})
			}
			end()
			select {
			case <-c.closed:
				if replaced {
					t.Error("closed for a credential it no longer relies on")
				}
			case <-time.After(300 * time.Millisecond):
				if !replaced {
					t.Error("stays open without its credential")
				}
			}
		})
	}
}
