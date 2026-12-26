// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// LivenessOutcome is the verdict of one poll of a central's liveness
// marker: the boot marker `GET /ise/checkrega.cgi` on a CCU, the health
// read on an openccu-lite box. The four values stay distinct because
// their evidence differs: only NotServing says the system is up and not
// serving, NoAnswer is evidence only when it repeats, and Unsupported says
// the question cannot be asked at all.
type LivenessOutcome string

// LivenessOutcome values.
const (
	// LivenessServing: the marker answered ready.
	LivenessServing LivenessOutcome = "serving"
	// LivenessNotServing: the system answered, and the answer is not
	// ready (a CCU still booting, a hung ReGa).
	LivenessNotServing LivenessOutcome = "not_serving"
	// LivenessNoAnswer: a transport error, a timeout or an unexpected
	// status.
	LivenessNoAnswer LivenessOutcome = "no_answer"
	// LivenessUnsupported: the system refused the question (401, 403,
	// 404); never evidence about its state.
	LivenessUnsupported LivenessOutcome = "unsupported"
)

// String returns the wire representation.
func (o LivenessOutcome) String() string { return string(o) }
