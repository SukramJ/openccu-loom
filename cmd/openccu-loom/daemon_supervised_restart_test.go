// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import "testing"

// TestSupervisorVariableDecidesTheRestart pins that the operator's variable
// decides whether a restart is offered, whatever else the host shows.
func TestSupervisorVariableDecidesTheRestart(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	for value, want := range map[string]bool{"1": true, "0": false, "": true} {
		t.Setenv("OPENCCU_LOOM_SUPERVISOR", value)
		if got := detectSupervisedRestart(); got != want {
			t.Errorf("OPENCCU_LOOM_SUPERVISOR=%q in Kubernetes: supervised = %v, want %v", value, got, want)
		}
	}

	t.Setenv("OPENCCU_LOOM_SUPERVISOR", "1")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if !detectSupervisedRestart() {
		t.Error("OPENCCU_LOOM_SUPERVISOR=1 alone does not offer the restart")
	}
}
