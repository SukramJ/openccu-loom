// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package coordinators

import "time"

// eventWaitTimeout is the package-wide ceiling for positive waits on
// asynchronous progress (event-bus delivery, spawned goroutines). It is
// deliberately generous: the channel selects return as soon as the awaited
// condition holds, so the ceiling costs nothing on the happy path — but a
// tight deadline turns scheduler starvation on a heavily loaded CI runner
// under -race instrumentation into a spurious failure. Never use it for
// negative assertions ("nothing happens within N ms"); those need short,
// explicit windows.
const eventWaitTimeout = 30 * time.Second
