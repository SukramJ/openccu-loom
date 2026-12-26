// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// ConnectionStage tracks reconnection progress after a connection loss.
type ConnectionStage int

// ConnectionStage values.
const (
	ConnectionStageLost         ConnectionStage = 0
	ConnectionStageTCPAvailable ConnectionStage = 1
	ConnectionStageRPCAvailable ConnectionStage = 2
	ConnectionStageWarmup       ConnectionStage = 3
	ConnectionStageEstablished  ConnectionStage = 4
)

// DisplayName returns a human-friendly stage description.
func (s ConnectionStage) DisplayName() string {
	switch s {
	case ConnectionStageLost:
		return "Connection Lost"
	case ConnectionStageTCPAvailable:
		return "TCP Port Available"
	case ConnectionStageRPCAvailable:
		return "RPC Responding"
	case ConnectionStageWarmup:
		return "Warmup Period"
	case ConnectionStageEstablished:
		return "Connection Established"
	default:
		return "Unknown"
	}
}

// RecoveryStage names a step of a recovery attempt.
//
// Readiness, probe, cooldown, register and after_reconnect are the stages
// of go-hmrpc's ccu.Connection, in the order an attempt runs them (ADR
// 0094); idle is an interface between attempts.
type RecoveryStage string

// RecoveryStage values.
const (
	RecoveryStageIdle           RecoveryStage = "idle"
	RecoveryStageReadiness      RecoveryStage = "readiness"
	RecoveryStageProbe          RecoveryStage = "probe"
	RecoveryStageCooldown       RecoveryStage = "cooldown"
	RecoveryStageRegister       RecoveryStage = "register"
	RecoveryStageAfterReconnect RecoveryStage = "after_reconnect"
)

// String returns the wire representation.
func (s RecoveryStage) String() string { return string(s) }

// RecoveryResult summarises a completed recovery attempt.
type RecoveryResult string

// RecoveryResult values.
const (
	RecoveryResultSuccess    RecoveryResult = "success"
	RecoveryResultPartial    RecoveryResult = "partial"
	RecoveryResultFailed     RecoveryResult = "failed"
	RecoveryResultMaxRetries RecoveryResult = "max_retries"
	RecoveryResultCancelled  RecoveryResult = "cancelled"
)

// String returns the wire representation.
func (r RecoveryResult) String() string { return string(r) }

// UpdateDeviceHint encodes the type of change reported via the CCU's
// updateDevice callback.
type UpdateDeviceHint int

// UpdateDeviceHint values.
const (
	UpdateDeviceHintFirmware UpdateDeviceHint = 0
	UpdateDeviceHintLinks    UpdateDeviceHint = 1
)
