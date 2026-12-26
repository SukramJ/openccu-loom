// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"testing"

	"sukramj.dev/go-hmrpc/ccu"

	"github.com/SukramJ/openccu-loom/internal/central/connwatch"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestRecoveryContractStageEnumValuesAreStable pins every RecoveryStage
// value the daemon publishes. They travel over REST, WebSocket and MCP as
// strings, so a renamed value is a breaking API change (a major
// APIVersion bump). The vocabulary is go-hmrpc's recovery attempt
// (ADR 0094) plus idle between attempts.
func TestRecoveryContractStageEnumValuesAreStable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		stage hmenum.RecoveryStage
		want  string
	}{
		{hmenum.RecoveryStageIdle, "idle"},
		{hmenum.RecoveryStageReadiness, "readiness"},
		{hmenum.RecoveryStageProbe, "probe"},
		{hmenum.RecoveryStageCooldown, "cooldown"},
		{hmenum.RecoveryStageRegister, "register"},
		{hmenum.RecoveryStageAfterReconnect, "after_reconnect"},
	}
	for _, tc := range cases {
		if got := tc.stage.String(); got != tc.want {
			t.Errorf("RecoveryStage(%q).String() = %q, want %q", tc.stage, got, tc.want)
		}
	}
}

// TestRecoveryContractEveryConnectionStageHasItsOwnValue pins that each
// stage of go-hmrpc's recovery attempt reaches the API under its own
// value: a stage the mapping does not know reports as idle, which would
// hide a running attempt behind "between attempts".
func TestRecoveryContractEveryConnectionStageHasItsOwnValue(t *testing.T) {
	t.Parallel()
	want := map[ccu.Stage]hmenum.RecoveryStage{
		ccu.StageReadiness:      hmenum.RecoveryStageReadiness,
		ccu.StageProbe:          hmenum.RecoveryStageProbe,
		ccu.StageCooldown:       hmenum.RecoveryStageCooldown,
		ccu.StageRegister:       hmenum.RecoveryStageRegister,
		ccu.StageAfterReconnect: hmenum.RecoveryStageAfterReconnect,
	}
	for s, w := range want {
		if got := connwatch.RecoveryStage(s); got != w {
			t.Errorf("connwatch.RecoveryStage(%v) = %q, want %q", s, got, w)
		}
	}
}
