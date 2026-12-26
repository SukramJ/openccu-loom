// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package coordinators

import rpcrel "sukramj.dev/go-hmrpc/reliability"

// testSupervision stands in for the go-hmrpc connection every interface
// client runs on: it reports no call counters, so the client's breaker
// reads closed.
type testSupervision struct{}

// CallStats implements client.Supervision.
func (testSupervision) CallStats() (rpcrel.Stats, bool) { return rpcrel.Stats{}, false }
