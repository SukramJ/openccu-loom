// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"testing"

	"github.com/SukramJ/openccu-loom/tests/contract"
)

// TestPin_CUxDWiring_InstallsSessionHook pins that ccu_connection.go sets the
// SessionRecorderHook field on the InterfaceClient Config. Without it CUxD
// BIN-RPC traffic is never forwarded to the session recorder, so a recorded
// replay would silently omit every CUxD call.
func TestPin_CUxDWiring_InstallsSessionHook(t *testing.T) {
	contract.MustFindStructLiteralField(
		t,
		"internal/central/adapter/ccu_connection.go",
		"Config", "SessionRecorderHook",
	)
}

// TestPin_CUxDWiring_RecordsAsBINRPC pins that the session hook of a CUxD
// interface records under session.RPCTypeBIN, not RPCTypeXML. CUxD speaks BIN-RPC; tagging its
// trace as XML would make a replay unable to tell the two transports apart
// (the divergence this distinct RPCType exists to prevent).
func TestPin_CUxDWiring_RecordsAsBINRPC(t *testing.T) {
	contract.MustFindCallerInFile(
		t,
		"internal/central/adapter/ccu_connection.go",
		"internal/store/session", "RPCTypeBIN",
	)
}

// TestPin_CUxDWiring_ForwardsToRecordSession pins that the hook actually calls
// the cache coordinator's RecordSession — the bridge from a CCU call to the
// recorder.
func TestPin_CUxDWiring_ForwardsToRecordSession(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/ccu_connection.go",
		"cache", "RecordSession",
	)
}
