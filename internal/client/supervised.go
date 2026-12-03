// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package client

import (
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Supervision is the connection that supervises a client's interface: a
// go-hmrpc ccu.Connection registers the interface with the CCU, notices a
// lost registration with its own keep-alive, recovers it and runs every
// call through its own reliability layer (ADR 0094).
//
// A client configured with one ([Config.Supervision]) keeps no liveness
// verdict of its own. Its lifecycle state follows the connection through
// [InterfaceClient.FollowConnectionState]; the connectivity probe, the
// PONG bookkeeping and the callback freshness answer from that state, and
// the breaker and call counters are the connection's.
type Supervision interface {
	// CallStats returns the counters of the reliability layer the
	// interface's calls run through, and false when there are none.
	CallStats() (rpcrel.Stats, bool)
}

// Supervised reports whether a connection supervises the client's
// interface; see [Supervision].
func (c *InterfaceClient) Supervised() bool { return c.cfg.Supervision != nil }

// FollowConnectionState moves the client to the state its supervising
// connection reported, with the reason the connection gave for it. The
// connection has already decided the transition, so it is applied as
// reported rather than checked against the client's own transition table;
// a report of the state the client is in changes nothing.
//
// The client publishes nothing for it: the connection's watcher publishes
// the state change on the central's bus, after this call, so a subscriber
// reading [InterfaceClient.ClientState] sees the new state.
func (c *InterfaceClient) FollowConnectionState(s hmenum.ClientState, reason hmenum.FailureReason) {
	if c.sm.State() == s {
		return
	}
	_ = c.sm.TransitionTo(s, "connection", true, reason)
}
