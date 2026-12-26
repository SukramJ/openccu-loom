// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package connwatch

import (
	"sukramj.dev/go-hmrpc/ccu"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// ClientState maps an interface state of ccu.Connection onto the client
// state the daemon reports.
//
// The connection has no counterpart of "initialized", "disconnected" or
// "stopping": it registers in one step, an interface it loses goes
// straight into recovery, and Close ends in stopped.
func ClientState(s ccu.State) hmenum.ClientState {
	switch s {
	case ccu.StateIdle:
		return hmenum.ClientStateCreated
	case ccu.StateWaitingForCCU:
		return hmenum.ClientStateInitializing
	case ccu.StateRegistering:
		return hmenum.ClientStateConnecting
	case ccu.StateConnected:
		return hmenum.ClientStateConnected
	case ccu.StateReconnecting:
		return hmenum.ClientStateReconnecting
	case ccu.StateFailed:
		return hmenum.ClientStateFailed
	case ccu.StateStopped:
		return hmenum.ClientStateStopped
	default:
		return hmenum.ClientStateCreated
	}
}

// RecoveryStage maps a stage of a recovery attempt onto the daemon's
// stage vocabulary, which carries go-hmrpc's stages under the same names.
// A stage this mapping does not know reports as idle rather than as a
// stage the attempt never ran.
func RecoveryStage(s ccu.Stage) hmenum.RecoveryStage {
	switch s {
	case ccu.StageReadiness:
		return hmenum.RecoveryStageReadiness
	case ccu.StageProbe:
		return hmenum.RecoveryStageProbe
	case ccu.StageCooldown:
		return hmenum.RecoveryStageCooldown
	case ccu.StageRegister:
		return hmenum.RecoveryStageRegister
	case ccu.StageAfterReconnect:
		return hmenum.RecoveryStageAfterReconnect
	default:
		return hmenum.RecoveryStageIdle
	}
}

// FailureReason maps the cause of a transition, and the error behind it,
// onto the daemon's failure reason.
//
// The cause decides where it says everything: a requested reconnect is no
// failure, an exhausted recovery is "exhausted", and a missed PONG or a
// silent callback is the CCU not answering in time. Every other cause
// (failed registration or ping, an interface no longer listed, a closed
// openccu-lite stream, an interface reported down) is classified by its
// error. An error the classifier cannot place counts as "network": from
// the operator's side an interface that does not answer is the interface
// not being on the wire — the same fallback the boot-time bring-up uses.
func FailureReason(c ccu.Cause, err error) hmenum.FailureReason {
	switch c {
	case ccu.CauseNone, ccu.CauseReconnectRequested:
		return hmenum.FailureReasonNone
	case ccu.CauseRecoveryExhausted:
		return hmenum.FailureReasonExhausted
	case ccu.CausePongMissed, ccu.CauseCallbackSilence:
		return hmenum.FailureReasonTimeout
	default:
		return errorReason(err)
	}
}

// errorReason classifies err, falling back to "network".
func errorReason(err error) hmenum.FailureReason {
	switch r := hmerr.ExceptionToFailureReason(err); r {
	case hmenum.FailureReasonNone, hmenum.FailureReasonUnknown:
		return hmenum.FailureReasonNetwork
	default:
		return r
	}
}
