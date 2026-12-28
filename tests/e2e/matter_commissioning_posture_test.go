// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"testing"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestE2EMatterWindowWhileUnpairedFollowsTheSetting drives
// north.matter.commissioning.window_while_unpaired through the built daemon,
// both values, the way the Web UI sets it — a north.matter section save:
//
//   - off (the default): the unpaired bridge has no window open at start,
//     and the pairing page's open makes it commissionable;
//   - the save of true is kept for the next start (restart-required, not
//     applied live), and after the restart the unpaired bridge opens its own
//     commissioning window.
func TestE2EMatterWindowWhileUnpairedFollowsTheSetting(t *testing.T) {
	h := harness.Start(t, harness.Options{EnableMatter: true, StartCCUNotReady: true, AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	h.CCU().V().SetReady(true)
	awaitCentralReady(t, h, harness.CentralName)

	if st := h.NodeStatus(t); st.WindowOpen {
		t.Fatalf("window_while_unpaired off: the unpaired bridge opened a window by itself at start (kind %q)", st.WindowKind)
	}

	// The pairing page refuses a window while the node exposes no endpoint
	// (a controller would cache an empty parts list).
	if n := h.EnableAllExposures(t); n == 0 {
		t.Fatal("the node offers no source to expose")
	}
	h.OpenPairingWindow(t, 180)
	if st := h.NodeStatus(t); !st.WindowOpen {
		t.Fatal("window_while_unpaired off: no window is open after the pairing page's open")
	}

	applied, restart := h.SaveMatterSection(t, func(s map[string]any) {
		cm, _ := s["commissioning"].(map[string]any)
		if cm == nil {
			t.Fatal("the effective north.matter section carries no commissioning block")
		}
		cm["window_while_unpaired"] = true
	})
	if applied || !restart {
		t.Fatalf("north.matter save with window_while_unpaired true = applied %v, restart_required %v; want saved for the next start (applied false, restart_required true)", applied, restart)
	}

	h.Restart(t)
	if st := h.NodeStatus(t); !st.WindowOpen {
		t.Fatalf("window_while_unpaired on: the unpaired bridge has no window open after the restart (kind %q)", st.WindowKind)
	}
}
