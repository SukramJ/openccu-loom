// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package generic

import "context"

// CCUEventContext is the context a Matter notification or switch event
// carries when its cause is a CCU event. go-fabric's host callbacks take a
// context first (go-fabric v0.44.0, issue 811), so the host's values and a
// trace span reach every follow-on call; the model's event path
// ([DataPoint.OnWireValue], the confirmed-update and any-update callbacks)
// does not carry one yet, so there is none to pass and this returns
// [context.Background]. It is the one place that changes when the CCU
// ingress threads its context through the model.
func CCUEventContext() context.Context { return context.Background() }
