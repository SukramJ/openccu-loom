// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client_test

import rpcrel "sukramj.dev/go-hmrpc/reliability"

// testSupervision stands in for the go-hmrpc connection every interface
// client runs on: it reports no call counters, so the client's breaker
// reads closed.
type testSupervision struct{}

// CallStats implements client.Supervision.
func (testSupervision) CallStats() (rpcrel.Stats, bool) { return rpcrel.Stats{}, false }

// stackSupervision reports the counters of a go-hmrpc reliability stack a
// test puts under the client's Caller, the way the connection reports the
// counters of the stack it runs every call through.
type stackSupervision struct{ rel *rpcrel.Caller }

// CallStats implements client.Supervision.
func (s stackSupervision) CallStats() (rpcrel.Stats, bool) { return s.rel.Stats(), true }
